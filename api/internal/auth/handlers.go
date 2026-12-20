package auth

// handlers.go — the /auth endpoints (Login,
// Authenticate, LogOut), plus invite-only sign-up and password reset by emailed code.
// None of them ever puts the token in a response body.

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

const (
	msgBadLogin     = "Invalid email or password."
	msgBadCode      = "Invalid or expired code."
	msgTooMany      = "Too many attempts. Try again in a few minutes."
	msgSignupSent   = "If this email is invited, a sign-up code is on its way."
	msgResetSent    = "If an account exists for this email, a reset code is on its way."
	msgResetDone    = "Password updated. Sign in with your new password."
	rateWindow      = 15 * time.Minute
	loginPerWindow  = 10
	sendPerWindow   = 5
	verifyPerWindow = 10
)

// Mount registers /auth/* on r (outside the /api auth group).
func (s *Service) Mount(r chi.Router) {
	r.Route("/auth", func(r chi.Router) {
		r.Use(s.OriginGuard)
		r.Post("/login", s.handleLogin)
		r.Post("/signup/request-code", s.handleSignupRequestCode)
		r.Post("/signup/complete", s.handleSignupComplete)
		r.Post("/password/forgot", s.handleForgot)
		r.Post("/password/reset", s.handleReset)
		r.Get("/authenticate", s.handleAuthenticate)
		r.Post("/refresh", s.handleAuthenticate) // alias; same as authenticate
		r.Post("/logout", s.handleLogout)
	})
}

// OriginGuard refuses a state-changing request whose Origin header names a site that is not in
// CORS_ORIGINS. The cookie is SameSite=None in prod, so this is the CSRF guard for form posts that
// skip the CORS preflight. Requests without Origin (curl, server-to-server) pass.
func (s *Service) OriginGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if o := r.Header.Get("Origin"); o != "" && !slices.Contains(s.origins, o) {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "origin not allowed"})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

type userJSON struct {
	ID          uuid.UUID `json:"id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"displayName"`
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 64<<10))
	return dec.Decode(v)
}

func bad(w http.ResponseWriter, msg string) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
}

func unavailable(w http.ResponseWriter) {
	writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": SessionUnavailable})
}

func (s *Service) allow(w http.ResponseWriter, r *http.Request, action, email string, limit int) bool {
	if s.limiter.allow(action+"|"+clientIP(r)+"|"+email, limit, rateWindow) {
		return true
	}
	writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": msgTooMany})
	return false
}

// signIn starts a session for a verified account: row, cookie, last_login_at, login_log.
func (s *Service) signIn(w http.ResponseWriter, r *http.Request, a Account) bool {
	ctx := r.Context()
	tok, _, err := s.startSession(ctx, a.ID, r)
	if err != nil {
		s.log.Error("auth: start session", "err", err)
		unavailable(w)
		return false
	}
	if err := s.store.TouchLastLogin(ctx, a.ID, s.now()); err != nil {
		s.log.Error("auth: last_login_at", "err", err)
	}
	s.logLogin(r, a.Email, &a.ID, true, "ok")
	s.SetSessionCookie(w, tok)
	return true
}

func (s *Service) logLogin(r *http.Request, email string, uid *uuid.UUID, ok bool, reason string) {
	if err := s.store.LogLogin(r.Context(), LoginLog{Email: email, UserID: uid, Success: ok, Reason: reason,
		IP: clientIP(r), UserAgent: truncate(r.UserAgent(), 400)}); err != nil {
		s.log.Error("auth: login_log", "err", err)
	}
}

// POST /auth/login {email, password}
func (s *Service) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct{ Email, Password string }
	if err := decode(r, &req); err != nil {
		bad(w, "Invalid input")
		return
	}
	email := normalizeEmail(req.Email)
	if email == "" || req.Password == "" || len(req.Password) > MaxPasswordLen {
		bad(w, msgBadLogin)
		return
	}
	if !s.allow(w, r, "login", email, loginPerWindow) {
		return
	}
	a, err := s.store.UserByEmail(r.Context(), email)
	if err != nil && !errors.Is(err, ErrNotFound) {
		s.log.Error("auth: login lookup", "err", err)
		unavailable(w)
		return
	}
	if err != nil || a.PasswordHash == "" {
		VerifyPassword(req.Password, dummyHash) // same cost as a real check
		reason := "no account"
		var uid *uuid.UUID
		if err == nil {
			reason, uid = "no password set", &a.ID
		}
		s.logLogin(r, email, uid, false, reason)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": msgBadLogin})
		return
	}
	if !VerifyPassword(req.Password, a.PasswordHash) {
		s.logLogin(r, email, &a.ID, false, "wrong password")
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": msgBadLogin})
		return
	}
	if !a.IsActive {
		s.logLogin(r, email, &a.ID, false, "inactive")
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": msgBadLogin})
		return
	}
	if s.signIn(w, r, a) {
		writeJSON(w, http.StatusOK, map[string]any{"user": userJSON{a.ID, a.Email, a.DisplayName}})
	}
}

// POST /auth/signup/request-code {email}
func (s *Service) handleSignupRequestCode(w http.ResponseWriter, r *http.Request) {
	var req struct{ Email string }
	if err := decode(r, &req); err != nil {
		bad(w, "Invalid input")
		return
	}
	email := normalizeEmail(req.Email)
	if !validEmail(email) {
		bad(w, "Enter a valid email address.")
		return
	}
	if !s.allow(w, r, "send", email, sendPerWindow) {
		return
	}
	ctx := r.Context()
	invited, err := s.store.IsInvited(ctx, email)
	if err != nil {
		s.log.Error("auth: invite lookup", "err", err)
		unavailable(w)
		return
	}
	if invited {
		a, err := s.store.UserByEmail(ctx, email)
		switch {
		case err != nil && !errors.Is(err, ErrNotFound):
			s.log.Error("auth: signup lookup", "err", err)
			unavailable(w)
			return
		case err == nil && a.PasswordHash != "":
			// Already set up: nothing to send (they use "Forgot password").
		default:
			if err := s.issueCode(ctx, email, purposeSignup); err != nil {
				s.log.Error("auth: issue signup code", "err", err)
				unavailable(w)
				return
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msgSignupSent})
}

// POST /auth/signup/complete {email, code, password, name}
func (s *Service) handleSignupComplete(w http.ResponseWriter, r *http.Request) {
	var req struct{ Email, Code, Password, Name string }
	if err := decode(r, &req); err != nil {
		bad(w, "Invalid input")
		return
	}
	email, name := normalizeEmail(req.Email), strings.TrimSpace(req.Name)
	if name == "" || len(name) > 100 {
		bad(w, "Enter your name (up to 100 characters).")
		return
	}
	if err := validPassword(req.Password); err != nil {
		bad(w, err.Error())
		return
	}
	if !s.allow(w, r, "verify", email, verifyPerWindow) {
		return
	}
	ctx := r.Context()
	ok, err := s.verifyCode(ctx, email, purposeSignup, strings.TrimSpace(req.Code))
	if err != nil {
		s.log.Error("auth: verify signup code", "err", err)
		unavailable(w)
		return
	}
	if !ok {
		bad(w, msgBadCode)
		return
	}
	// The invite may have been withdrawn since the code went out.
	if invited, err := s.store.IsInvited(ctx, email); err != nil {
		unavailable(w)
		return
	} else if !invited {
		bad(w, msgBadCode)
		return
	}
	hash, err := HashPassword(req.Password)
	if err != nil {
		unavailable(w)
		return
	}
	a, err := s.store.ClaimOrCreateUser(ctx, email, hash, name)
	if errors.Is(err, ErrNotFound) {
		bad(w, msgBadCode) // already has a password
		return
	}
	if err != nil {
		s.log.Error("auth: create user", "err", err)
		unavailable(w)
		return
	}
	if s.signIn(w, r, a) {
		writeJSON(w, http.StatusOK, map[string]any{"user": userJSON{a.ID, a.Email, a.DisplayName}})
	}
}

// POST /auth/password/forgot {email}
func (s *Service) handleForgot(w http.ResponseWriter, r *http.Request) {
	var req struct{ Email string }
	if err := decode(r, &req); err != nil {
		bad(w, "Invalid input")
		return
	}
	email := normalizeEmail(req.Email)
	if !validEmail(email) {
		bad(w, "Enter a valid email address.")
		return
	}
	if !s.allow(w, r, "send", email, sendPerWindow) {
		return
	}
	ctx := r.Context()
	a, err := s.store.UserByEmail(ctx, email)
	if err != nil && !errors.Is(err, ErrNotFound) {
		s.log.Error("auth: forgot lookup", "err", err)
		unavailable(w)
		return
	}
	if err == nil && a.IsActive {
		if err := s.issueCode(ctx, email, purposeReset); err != nil {
			s.log.Error("auth: issue reset code", "err", err)
			unavailable(w)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msgResetSent})
}

// POST /auth/password/reset {email, code, password} — revokes every session of the user.
func (s *Service) handleReset(w http.ResponseWriter, r *http.Request) {
	var req struct{ Email, Code, Password string }
	if err := decode(r, &req); err != nil {
		bad(w, "Invalid input")
		return
	}
	email := normalizeEmail(req.Email)
	if err := validPassword(req.Password); err != nil {
		bad(w, err.Error())
		return
	}
	if !s.allow(w, r, "verify", email, verifyPerWindow) {
		return
	}
	ctx := r.Context()
	a, err := s.store.UserByEmail(ctx, email)
	if errors.Is(err, ErrNotFound) {
		bad(w, msgBadCode)
		return
	}
	if err != nil {
		unavailable(w)
		return
	}
	ok, err := s.verifyCode(ctx, email, purposeReset, strings.TrimSpace(req.Code))
	if err != nil {
		s.log.Error("auth: verify reset code", "err", err)
		unavailable(w)
		return
	}
	if !ok || !a.IsActive {
		bad(w, msgBadCode)
		return
	}
	hash, err := HashPassword(req.Password)
	if err != nil {
		unavailable(w)
		return
	}
	if err := s.store.SetPassword(ctx, a.ID, hash); err != nil {
		unavailable(w)
		return
	}
	if err := s.store.RevokeUserSessions(ctx, a.ID); err != nil {
		s.log.Error("auth: revoke sessions after reset", "err", err)
		unavailable(w)
		return
	}
	s.ClearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msgResetDone})
}

// GET /auth/authenticate (and POST /auth/refresh) — the app's boot check: the same validation and
// renewal as the middleware; answers the user and their profile.
func (s *Service) handleAuthenticate(w http.ResponseWriter, r *http.Request) {
	u, status, msg := s.Authenticate(w, r)
	if u == nil {
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	var profile any
	p, err := s.store.Profile(r.Context(), u.ID)
	switch {
	case err == nil:
		profile = p
	case errors.Is(err, ErrNotFound):
	default:
		s.log.Error("auth: profile", "err", err)
		unavailable(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": userJSON{u.ID, u.Email, u.DisplayName}, "profile": profile})
}

// POST /auth/logout — soft-deletes the session row (is_deleted) and clears the cookie. An expired
// token still identifies its row, so it is accepted here; the answer is always 200.
func (s *Service) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(AccessCookieName); err == nil && c.Value != "" {
		if t, err := s.parse(c.Value); err == nil {
			if err := s.store.DeleteSession(r.Context(), t.sessionID, t.userID); err != nil {
				s.log.Error("auth: logout", "err", err)
			}
		}
	}
	s.ClearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
