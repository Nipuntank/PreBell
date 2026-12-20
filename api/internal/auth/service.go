// Package auth is PreBell's own authentication. In short:
//
//   - the browser holds ONE HttpOnly cookie, access_token = JWE(dir, A256GCM)[ JWT(HS256){user, session_id} ];
//   - every sign-in is a user_session row (24 h hard life, never extended);
//   - the token lives 12 h; a token whose only fault is exp is renewed inline (TryReissueToken) when
//     its row is live and its iat is not older than the row's min_access_iat, which makes every
//     expired copy single-use;
//   - every request then runs ONE query joining app_user + user_session; 4 h without a request
//     revokes the row; the row is touched at most once a minute;
//   - 401 only when that query ran and matched nothing; a database error is 503 and never a logout.
//
// See docs/auth.md.
package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"prebell/api/internal/mailer"
)

// The clocks (docs/auth.md).
const (
	AccessTokenTTL     = 12 * time.Hour   // JWT exp
	SessionTTL         = 24 * time.Hour   // user_session.expires_at, from sign-in, never extended
	CookieMaxAge       = 24 * 60 * 60     // seconds; re-set on every renewal
	InactivityLimit    = 4 * time.Hour    // last_invoked_at older than this revokes the session
	TouchInterval      = time.Minute      // last_invoked_at is written at most this often
	CodeTTL            = 15 * time.Minute // email codes
	CodeMaxAttempts    = 5
	MinPasswordLen     = 10
	MaxPasswordLen     = 256
	AccessCookieName   = "access_token"
	msgInvalidToken    = "Invalid or expired token"
	msgNoCookie        = "Access token cookie is required"
	SessionUnavailable = "Session could not be verified. Please try again."
)

// User is the authenticated caller. Every per-user query MUST use u.ID.
type User struct {
	ID          uuid.UUID `json:"id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"displayName"`
	SessionID   int64     `json:"-"`
}

type ctxKey struct{}

// FromContext returns the authenticated user (nil outside the /api group).
func FromContext(ctx context.Context) *User {
	u, _ := ctx.Value(ctxKey{}).(*User)
	return u
}

// WithUser puts u on ctx (the middleware does this; exported for handler tests).
func WithUser(ctx context.Context, u *User) context.Context {
	return context.WithValue(ctx, ctxKey{}, u)
}

// CookieConfig is how access_token is written.
type CookieConfig struct {
	Secure   bool
	SameSite http.SameSite
	Domain   string // "" = host-only
}

// CookieConfigFor: local (http://localhost, web :4200 and api :8080 are same-site) gets
// Secure=false + SameSite=Lax; everything else gets Secure + SameSite=None and, in prod, a
// required COOKIE_DOMAIN (refuse to boot without one).
func CookieConfigFor(appEnv, cookieDomain string) (CookieConfig, error) {
	switch strings.ToLower(appEnv) {
	case "local", "dev", "test":
		return CookieConfig{Secure: false, SameSite: http.SameSiteLaxMode, Domain: cookieDomain}, nil
	case "prod", "production":
		if cookieDomain == "" {
			return CookieConfig{}, errors.New("COOKIE_DOMAIN must be set when APP_ENV is prod")
		}
	}
	return CookieConfig{Secure: true, SameSite: http.SameSiteNoneMode, Domain: cookieDomain}, nil
}

type Options struct {
	Secret []byte // SECRET_KEY, >= 32 bytes
	JWEKey []byte // decoded JWE_KEY, 32 bytes
	Cookie CookieConfig
	Mailer mailer.Sender
	// AllowedOrigins (CORS_ORIGINS): a state-changing request with any other Origin is refused.
	AllowedOrigins []string
	Now            func() time.Time
	Log            *slog.Logger
}

// Service holds the keys and the store. Build it once at startup with New.
type Service struct {
	store   Store
	secret  []byte
	jweKey  []byte
	cookie  CookieConfig
	mail    mailer.Sender
	now     func() time.Time
	log     *slog.Logger
	limiter *rateLimiter
	origins []string
}

func New(store Store, o Options) (*Service, error) {
	if len(o.Secret) < 32 {
		return nil, errors.New("SECRET_KEY must be at least 32 bytes (generate one: openssl rand -hex 32)")
	}
	if len(o.JWEKey) != 32 {
		return nil, errors.New("JWE key must be 32 bytes")
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	return &Service{store: store, secret: o.Secret, jweKey: o.JWEKey, cookie: o.Cookie, mail: o.Mailer,
		now: o.Now, log: o.Log, limiter: newRateLimiter(o.Now), origins: o.AllowedOrigins}, nil
}

// ---- cookies ----

func (s *Service) setCookie(w http.ResponseWriter, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: AccessCookieName, Value: token, Path: "/", MaxAge: maxAge, Domain: s.cookie.Domain,
		HttpOnly: true, Secure: s.cookie.Secure, SameSite: s.cookie.SameSite,
	})
}

// SetSessionCookie writes a fresh token (sign-in and every renewal).
func (s *Service) SetSessionCookie(w http.ResponseWriter, token string) {
	s.setCookie(w, token, CookieMaxAge)
}

// ClearSessionCookie expires the cookie (Max-Age=-1 → "Max-Age=0" on the wire).
func (s *Service) ClearSessionCookie(w http.ResponseWriter) { s.setCookie(w, "", -1) }

// ---- the request check ----

// startSession inserts the user_session row and mints its first token.
func (s *Service) startSession(ctx context.Context, userID uuid.UUID, r *http.Request) (string, int64, error) {
	now := s.now()
	id, err := s.store.CreateSession(ctx, userID, now, now.Add(SessionTTL), clientIP(r), truncate(r.UserAgent(), 400))
	if err != nil {
		return "", 0, err
	}
	tok, err := s.mint(userID, id, now)
	return tok, id, err
}

// tryReissue: an expired token is renewed for the SAME session when
// the row is live, belongs to the token's user, the user is active, the token was issued no
// earlier than min_access_iat (to the minute) and the session has not been idle past the limit.
// Renewal moves min_access_iat to now, so the expired copy that was just renewed is refused next
// time. status is 200, 401 or 503.
func (s *Service) tryReissue(ctx context.Context, t *parsedToken) (string, int) {
	now := s.now()
	row, err := s.store.SessionForReissue(ctx, t.sessionID, now)
	if errors.Is(err, ErrNotFound) {
		return "", http.StatusUnauthorized
	}
	if err != nil {
		s.log.Error("auth: reissue lookup", "err", err)
		return "", http.StatusServiceUnavailable
	}
	if row.UserID != t.userID || !row.UserActive {
		return "", http.StatusUnauthorized
	}
	if t.issuedAt.Truncate(time.Minute).Before(row.MinAccessIAT.Truncate(time.Minute)) {
		return "", http.StatusUnauthorized // an older copy of an already-renewed token
	}
	// Note: renewal stamps last_invoked_at, so without this check an idle session whose
	// token happened to expire would dodge the inactivity rule.
	if now.Sub(row.LastInvokedAt) > InactivityLimit {
		if err := s.store.RevokeSession(ctx, row.ID); err != nil {
			s.log.Error("auth: revoke idle session", "err", err)
			return "", http.StatusServiceUnavailable
		}
		return "", http.StatusUnauthorized
	}
	tok, err := s.mint(row.UserID, row.ID, now)
	if err != nil {
		s.log.Error("auth: mint", "err", err)
		return "", http.StatusServiceUnavailable
	}
	ok, err := s.store.MarkReissued(ctx, row.ID, now)
	if err != nil {
		s.log.Error("auth: mark reissued", "err", err)
		return "", http.StatusServiceUnavailable
	}
	if !ok {
		return "", http.StatusUnauthorized // revoked or logged out meanwhile
	}
	return tok, http.StatusOK
}

// Authenticate is the whole per-request check: cookie → JWE →
// HS256 → renew if merely expired (new cookie on w) → one query for user + session → inactivity →
// touch. On failure the user is nil and status/msg are the response (401 or 503).
func (s *Service) Authenticate(w http.ResponseWriter, r *http.Request) (*User, int, string) {
	ctx := r.Context()
	c, err := r.Cookie(AccessCookieName)
	if err != nil || c.Value == "" {
		return nil, http.StatusUnauthorized, msgNoCookie
	}
	t, err := s.parse(c.Value)
	if err != nil {
		return nil, http.StatusUnauthorized, msgInvalidToken
	}
	if t.expired {
		tok, status := s.tryReissue(ctx, t)
		if status != http.StatusOK {
			return nil, status, statusMsg(status)
		}
		s.SetSessionCookie(w, tok)
	}

	now := s.now()
	row, err := s.store.ValidateSession(ctx, t.userID, t.sessionID, now)
	if errors.Is(err, ErrNotFound) {
		// The query ran and matched nothing: revoked, logged out, past 24 h, or user inactive.
		return nil, http.StatusUnauthorized, msgInvalidToken
	}
	if err != nil {
		// A FAILED QUERY IS NOT A FAILED SESSION: 503, the client keeps its session and retries.
		s.log.Error("auth: session could not be verified", "err", err)
		return nil, http.StatusServiceUnavailable, SessionUnavailable
	}
	if now.Sub(row.LastInvokedAt) > InactivityLimit {
		if err := s.store.RevokeSession(ctx, row.SessionID); err != nil {
			s.log.Error("auth: revoke idle session", "err", err)
			return nil, http.StatusServiceUnavailable, SessionUnavailable
		}
		return nil, http.StatusUnauthorized, msgInvalidToken
	}
	if now.Sub(row.LastInvokedAt) >= TouchInterval {
		if err := s.store.TouchSession(ctx, row.SessionID, now); err != nil {
			s.log.Error("auth: touch session", "err", err)
			return nil, http.StatusServiceUnavailable, SessionUnavailable
		}
	}
	return &User{ID: row.UserID, Email: row.Email, DisplayName: row.DisplayName, SessionID: row.SessionID}, http.StatusOK, ""
}

func statusMsg(status int) string {
	if status == http.StatusServiceUnavailable {
		return SessionUnavailable
	}
	return msgInvalidToken
}

// Middleware guards the /api group: the user goes on the context, or the request is answered 401/503.
func (s *Service) Middleware(next http.Handler) http.Handler {
	return s.OriginGuard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, status, msg := s.Authenticate(w, r)
		if u == nil {
			writeJSON(w, status, map[string]string{"error": msg})
			return
		}
		next.ServeHTTP(w, r.WithContext(WithUser(r.Context(), u)))
	}))
}

// ---- small helpers ----

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func normalizeEmail(e string) string { return strings.ToLower(strings.TrimSpace(e)) }

func validEmail(e string) bool {
	at := strings.LastIndexByte(e, '@')
	return len(e) <= 254 && at > 0 && at < len(e)-1 && !strings.ContainsAny(e, " \t\r\n<>,;")
}

func validPassword(p string) error {
	if n := len([]rune(p)); n < MinPasswordLen {
		return fmt.Errorf("Password must be at least %d characters.", MinPasswordLen)
	} else if len(p) > MaxPasswordLen {
		return fmt.Errorf("Password must be at most %d characters.", MaxPasswordLen)
	}
	return nil
}
