package auth

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// ---- fake store ----

type fakeSession struct {
	SessionRecord
	revoked, deleted bool
}

type fakeStore struct {
	Store    // unimplemented methods panic (nil interface) — tests only use what they need
	mu       sync.Mutex
	users    map[uuid.UUID]Account
	sessions map[int64]*fakeSession
	codes    map[int64]*CodeRecord
	nextID   int64
	failAll  error // every call returns this when set (database down)
	touches  int
}

func newFakeStore() *fakeStore {
	return &fakeStore{users: map[uuid.UUID]Account{}, sessions: map[int64]*fakeSession{}, codes: map[int64]*CodeRecord{}}
}

func (f *fakeStore) CreateSession(_ context.Context, uid uuid.UUID, now, exp time.Time, _, _ string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failAll != nil {
		return 0, f.failAll
	}
	f.nextID++
	f.sessions[f.nextID] = &fakeSession{SessionRecord: SessionRecord{ID: f.nextID, UserID: uid, ExpiresAt: exp, MinAccessIAT: now, LastInvokedAt: now}}
	return f.nextID, nil
}

func (f *fakeStore) live(id int64, now time.Time) (*fakeSession, bool) {
	s, ok := f.sessions[id]
	return s, ok && !s.revoked && !s.deleted && s.ExpiresAt.After(now)
}

func (f *fakeStore) SessionForReissue(_ context.Context, id int64, now time.Time) (SessionRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failAll != nil {
		return SessionRecord{}, f.failAll
	}
	s, ok := f.live(id, now)
	if !ok {
		return SessionRecord{}, ErrNotFound
	}
	r := s.SessionRecord
	r.UserActive = f.users[s.UserID].IsActive
	return r, nil
}

func (f *fakeStore) MarkReissued(_ context.Context, id int64, now time.Time) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failAll != nil {
		return false, f.failAll
	}
	s, ok := f.sessions[id]
	if !ok || s.revoked || s.deleted {
		return false, nil
	}
	s.MinAccessIAT, s.LastInvokedAt = now, now
	return true, nil
}

func (f *fakeStore) ValidateSession(_ context.Context, uid uuid.UUID, sid int64, now time.Time) (ValidSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failAll != nil {
		return ValidSession{}, f.failAll
	}
	s, ok := f.live(sid, now)
	u, uok := f.users[uid]
	if !ok || !uok || s.UserID != uid || !u.IsActive {
		return ValidSession{}, ErrNotFound
	}
	return ValidSession{UserID: uid, Email: u.Email, SessionID: sid, LastInvokedAt: s.LastInvokedAt}, nil
}

func (f *fakeStore) RevokeSession(_ context.Context, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failAll != nil {
		return f.failAll
	}
	f.sessions[id].revoked = true
	return nil
}

func (f *fakeStore) TouchSession(_ context.Context, id int64, now time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failAll != nil {
		return f.failAll
	}
	f.touches++
	f.sessions[id].LastInvokedAt = now
	return nil
}

func (f *fakeStore) LatestCode(_ context.Context, _, _ string, now time.Time) (CodeRecord, error) {
	for id := f.nextID; id > 0; id-- {
		if c, ok := f.codes[id]; ok && c.ExpiresAt.After(now) {
			return *c, nil
		}
	}
	return CodeRecord{}, ErrNotFound
}

func (f *fakeStore) SpendCodeAttempt(_ context.Context, id int64, max int) (bool, error) {
	c := f.codes[id]
	if c == nil || c.Attempts >= max {
		return false, nil
	}
	c.Attempts++
	return true, nil
}

func (f *fakeStore) ConsumeCode(_ context.Context, id int64) (bool, error) {
	if _, ok := f.codes[id]; !ok {
		return false, nil
	}
	delete(f.codes, id)
	return true, nil
}

// ---- harness ----

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

var testSecret = []byte(strings.Repeat("s", 32))
var testJWE = []byte(strings.Repeat("k", 32))

func newTestService(t *testing.T) (*Service, *fakeStore, *clock, uuid.UUID) {
	t.Helper()
	st := newFakeStore()
	clk := &clock{t: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	svc, err := New(st, Options{Secret: testSecret, JWEKey: testJWE, Cookie: CookieConfig{SameSite: http.SameSiteLaxMode}, Now: clk.now})
	if err != nil {
		t.Fatal(err)
	}
	uid := uuid.New()
	st.users[uid] = Account{ID: uid, Email: "dev-tester@example.com", IsActive: true}
	return svc, st, clk, uid
}

// signIn creates a session row and returns its first cookie value.
func signIn(t *testing.T, svc *Service, uid uuid.UUID) (string, int64) {
	t.Helper()
	tok, sid, err := svc.startSession(context.Background(), uid, httptest.NewRequest("POST", "/auth/login", nil))
	if err != nil {
		t.Fatal(err)
	}
	return tok, sid
}

// call runs one /api request through the middleware with the given cookie.
func call(svc *Service, cookie string) (*httptest.ResponseRecorder, *User) {
	var got *User
	h := svc.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = FromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest("GET", "/api/me", nil)
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: AccessCookieName, Value: cookie})
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec, got
}

func newCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == AccessCookieName {
			return c
		}
	}
	return nil
}

// ---- tests ----

func TestJWERoundTrip(t *testing.T) {
	svc, _, _, uid := newTestService(t)
	tok, sid := signIn(t, svc, uid)
	if strings.Count(tok, ".") != 4 {
		t.Fatalf("want compact JWE (5 parts), got %q", tok)
	}
	p, err := svc.parse(tok)
	if err != nil {
		t.Fatal(err)
	}
	if p.userID != uid || p.sessionID != sid || p.expired {
		t.Fatalf("round trip lost claims: %+v", p)
	}
	rec, u := call(svc, tok)
	if rec.Code != 200 || u == nil || u.ID != uid {
		t.Fatalf("valid cookie refused: %d", rec.Code)
	}
}

func TestTamperedAndOtherKeyRefused(t *testing.T) {
	svc, _, _, uid := newTestService(t)
	tok, _ := signIn(t, svc, uid)

	// flip one character of the ciphertext
	parts := strings.Split(tok, ".")
	b := []byte(parts[3])
	if b[0] == 'A' {
		b[0] = 'B'
	} else {
		b[0] = 'A'
	}
	parts[3] = string(b)
	if rec, _ := call(svc, strings.Join(parts, ".")); rec.Code != 401 {
		t.Fatalf("tampered JWE: want 401, got %d", rec.Code)
	}

	// same claims, other JWE key
	other, _ := New(svc.store, Options{Secret: testSecret, JWEKey: []byte(strings.Repeat("x", 32)), Now: svc.now})
	tok2, _ := signIn(t, other, uid)
	if rec, _ := call(svc, tok2); rec.Code != 401 {
		t.Fatalf("other JWE key: want 401, got %d", rec.Code)
	}

	// right JWE key, other signing secret
	other2, _ := New(svc.store, Options{Secret: []byte(strings.Repeat("z", 32)), JWEKey: testJWE, Now: svc.now})
	tok3, _ := signIn(t, other2, uid)
	if rec, _ := call(svc, tok3); rec.Code != 401 {
		t.Fatalf("other HS256 secret: want 401, got %d", rec.Code)
	}

	if rec, _ := call(svc, ""); rec.Code != 401 {
		t.Fatalf("no cookie: want 401, got %d", rec.Code)
	}
}

// wrap encrypts an arbitrary inner JWT with the service's JWE key.
func wrap(t *testing.T, inner string) string {
	t.Helper()
	enc, err := jose.NewEncrypter(jose.A256GCM, jose.Recipient{Algorithm: jose.DIRECT, Key: testJWE}, nil)
	if err != nil {
		t.Fatal(err)
	}
	obj, err := enc.Encrypt([]byte(inner))
	if err != nil {
		t.Fatal(err)
	}
	s, _ := obj.CompactSerialize()
	return s
}

func TestNotYetValidNoneAndRS256Refused(t *testing.T) {
	svc, st, clk, uid := newTestService(t)
	sid, _ := st.CreateSession(context.Background(), uid, clk.t, clk.t.Add(SessionTTL), "", "")

	// nbf/iat in the future
	future := newAccessClaims(uid, sid, clk.t.Add(time.Hour), AccessTokenTTL)
	s, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, future).SignedString(testSecret)
	if rec, _ := call(svc, wrap(t, s)); rec.Code != 401 {
		t.Fatalf("not-yet-valid: want 401, got %d", rec.Code)
	}

	// alg=none
	none, _ := jwt.NewWithClaims(jwt.SigningMethodNone, newAccessClaims(uid, sid, clk.t, AccessTokenTTL)).SignedString(jwt.UnsafeAllowNoneSignatureType)
	if rec, _ := call(svc, wrap(t, none)); rec.Code != 401 {
		t.Fatalf("alg=none: want 401, got %d", rec.Code)
	}

	// RS256 header with an HMAC-looking signature (classic alg confusion): refused by alg list
	hdr := `{"alg":"RS256","typ":"JWT"}`
	hs, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, newAccessClaims(uid, sid, clk.t, AccessTokenTTL)).SignedString(testSecret)
	p := strings.Split(hs, ".")
	p[0] = base64.RawURLEncoding.EncodeToString([]byte(hdr))
	if rec, _ := call(svc, wrap(t, strings.Join(p, "."))); rec.Code != 401 {
		t.Fatalf("RS256: want 401, got %d", rec.Code)
	}

	// wrong token_type
	c := newAccessClaims(uid, sid, clk.t, AccessTokenTTL)
	c.TokenType = "refresh"
	r, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString(testSecret)
	if rec, _ := call(svc, wrap(t, r)); rec.Code != 401 {
		t.Fatalf("token_type=refresh: want 401, got %d", rec.Code)
	}

	// sanity: the same construction with HS256 + now is accepted
	ok, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, newAccessClaims(uid, sid, clk.t, AccessTokenTTL)).SignedString(testSecret)
	if rec, _ := call(svc, wrap(t, ok)); rec.Code != 200 {
		t.Fatalf("control HS256 token: want 200, got %d", rec.Code)
	}
}

func TestExpiredTokenRenewedOnceAndOlderCopyRefused(t *testing.T) {
	svc, st, clk, uid := newTestService(t)
	tok, sid := signIn(t, svc, uid)

	// keep the session active so only the token's age matters
	clk.t = clk.t.Add(3 * time.Hour)
	if rec, _ := call(svc, tok); rec.Code != 200 {
		t.Fatalf("3h: %d", rec.Code)
	}
	clk.t = clk.t.Add(3 * time.Hour)
	call(svc, tok)
	clk.t = clk.t.Add(3 * time.Hour)
	call(svc, tok)
	clk.t = clk.t.Add(3*time.Hour + time.Minute) // 12h01m: token expired, session live and recently used

	rec, u := call(svc, tok)
	if rec.Code != 200 || u == nil {
		t.Fatalf("expired token with live session: want 200 (renewed), got %d", rec.Code)
	}
	c := newCookie(rec)
	if c == nil || c.Value == "" || c.MaxAge != CookieMaxAge || !c.HttpOnly || c.Path != "/" {
		t.Fatalf("renewal must re-set the cookie (Max-Age %d, HttpOnly, Path=/): %+v", CookieMaxAge, c)
	}
	if got := st.sessions[sid].MinAccessIAT; !got.Equal(clk.t) {
		t.Fatalf("min_access_iat not moved to now: %v", got)
	}
	if p, _ := svc.parse(c.Value); p == nil || p.sessionID != sid || p.expired {
		t.Fatal("renewed token must be a fresh token for the SAME session")
	}

	// the old expired copy is now single-use: refused
	if rec, _ := call(svc, tok); rec.Code != 401 {
		t.Fatalf("older expired copy after renewal: want 401, got %d", rec.Code)
	}
	// the new one works without renewal
	rec2, _ := call(svc, c.Value)
	if rec2.Code != 200 || newCookie(rec2) != nil {
		t.Fatalf("new token: want 200 and no new cookie, got %d", rec2.Code)
	}
}

func TestExpiredTokenNotRenewedPastSessionLife(t *testing.T) {
	svc, _, clk, uid := newTestService(t)
	tok, _ := signIn(t, svc, uid)
	for i := 0; i < 8; i++ { // stay active every 3h for 24h
		clk.t = clk.t.Add(3 * time.Hour)
		rec, _ := call(svc, tok)
		if c := newCookie(rec); c != nil {
			tok = c.Value
		}
	}
	clk.t = clk.t.Add(time.Minute) // past the 24h hard life
	if rec, _ := call(svc, tok); rec.Code != 401 {
		t.Fatalf("past 24h session life: want 401, got %d", rec.Code)
	}
}

func TestInactivityRevokes(t *testing.T) {
	svc, st, clk, uid := newTestService(t)
	tok, sid := signIn(t, svc, uid)
	clk.t = clk.t.Add(4*time.Hour + time.Minute)
	rec, _ := call(svc, tok)
	if rec.Code != 401 {
		t.Fatalf("idle > 4h: want 401, got %d", rec.Code)
	}
	if !st.sessions[sid].revoked {
		t.Fatal("idle session must be revoked")
	}
	// and an expired token of an idle session is not renewed either
	svc2, st2, clk2, uid2 := newTestService(t)
	tok2, sid2 := signIn(t, svc2, uid2)
	clk2.t = clk2.t.Add(13 * time.Hour)
	if rec, _ := call(svc2, tok2); rec.Code != 401 || !st2.sessions[sid2].revoked {
		t.Fatalf("expired + idle: want 401 and revoked, got %d", rec.Code)
	}
}

func TestTouchAtMostOncePerMinute(t *testing.T) {
	svc, st, clk, uid := newTestService(t)
	tok, _ := signIn(t, svc, uid)
	for i := 0; i < 5; i++ {
		clk.t = clk.t.Add(10 * time.Second)
		call(svc, tok)
	}
	if st.touches != 0 {
		t.Fatalf("touched %d times within the first minute", st.touches)
	}
	clk.t = clk.t.Add(15 * time.Second) // 65s since sign-in
	call(svc, tok)
	call(svc, tok)
	if st.touches != 1 {
		t.Fatalf("want exactly 1 touch after a minute, got %d", st.touches)
	}
}

func TestDBErrorIs503NotLogout(t *testing.T) {
	svc, st, _, uid := newTestService(t)
	tok, _ := signIn(t, svc, uid)
	st.failAll = errors.New(`pq: too many connections for role "postgres" on table app_user`)
	rec, _ := call(svc, tok)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("db down: want 503, got %d", rec.Code)
	}
	if body := rec.Body.String(); strings.Contains(body, "pq:") || strings.Contains(body, "app_user") {
		t.Fatalf("503 body leaks DB error: %s", body)
	}
	if c := newCookie(rec); c != nil {
		t.Fatal("503 must not touch the cookie")
	}
}

func TestDBErrorDuringRenewalIs503(t *testing.T) {
	svc, st, clk, uid := newTestService(t)
	tok, _ := signIn(t, svc, uid)
	clk.t = clk.t.Add(3 * time.Hour)
	call(svc, tok)
	clk.t = clk.t.Add(9*time.Hour + time.Minute)
	st.failAll = errors.New("connection refused")
	if rec, _ := call(svc, tok); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("db down during renewal: want 503, got %d", rec.Code)
	}
}

func TestLoggedOutOrInactiveUserIs401(t *testing.T) {
	svc, st, _, uid := newTestService(t)
	tok, sid := signIn(t, svc, uid)
	st.sessions[sid].deleted = true
	if rec, _ := call(svc, tok); rec.Code != 401 {
		t.Fatalf("logged-out session: want 401, got %d", rec.Code)
	}
	tok2, _ := signIn(t, svc, uid)
	u := st.users[uid]
	u.IsActive = false
	st.users[uid] = u
	if rec, _ := call(svc, tok2); rec.Code != 401 {
		t.Fatalf("inactive user: want 401, got %d", rec.Code)
	}
}

func TestArgon2(t *testing.T) {
	h, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=65536,t=2,p=1$") {
		t.Fatalf("unexpected PHC string %q", h)
	}
	if !VerifyPassword("correct horse battery", h) {
		t.Fatal("right password refused")
	}
	if VerifyPassword("correct horse batterY", h) {
		t.Fatal("wrong password accepted")
	}
	if VerifyPassword("x", "$2a$10$notargon") || VerifyPassword("x", "") {
		t.Fatal("malformed hash accepted")
	}
	h2, _ := HashPassword("correct horse battery")
	if h == h2 {
		t.Fatal("salt not random")
	}
}

func TestCodeAttemptsLimit(t *testing.T) {
	svc, st, clk, _ := newTestService(t)
	ctx := context.Background()
	email := "dev-tester@example.com"
	st.nextID++
	st.codes[st.nextID] = &CodeRecord{ID: st.nextID, Hash: svc.codeHash(purposeSignup, email, "123456"), ExpiresAt: clk.t.Add(CodeTTL)}

	for i := 0; i < CodeMaxAttempts; i++ {
		if ok, err := svc.verifyCode(ctx, email, purposeSignup, "000000"); ok || err != nil {
			t.Fatalf("attempt %d: wrong code accepted (%v)", i+1, err)
		}
	}
	// the right code after 5 wrong attempts is refused
	if ok, _ := svc.verifyCode(ctx, email, purposeSignup, "123456"); ok {
		t.Fatal("6th attempt must be refused even with the right code")
	}

	// a fresh code: right on the first try works once, then it is consumed
	st.nextID++
	st.codes[st.nextID] = &CodeRecord{ID: st.nextID, Hash: svc.codeHash(purposeSignup, email, "654321"), ExpiresAt: clk.t.Add(CodeTTL)}
	if ok, _ := svc.verifyCode(ctx, email, purposeSignup, "654321"); !ok {
		t.Fatal("right code refused")
	}
	if ok, _ := svc.verifyCode(ctx, email, purposeSignup, "654321"); ok {
		t.Fatal("code reused")
	}
	// a code for one purpose does not work for the other
	st.nextID++
	st.codes[st.nextID] = &CodeRecord{ID: st.nextID, Hash: svc.codeHash(purposeSignup, email, "111111"), ExpiresAt: clk.t.Add(CodeTTL)}
	if ok, _ := svc.verifyCode(ctx, email, purposeReset, "111111"); ok {
		t.Fatal("signup code accepted for reset")
	}
	// expiry
	clk.t = clk.t.Add(CodeTTL + time.Second)
	if ok, _ := svc.verifyCode(ctx, email, purposeSignup, "111111"); ok {
		t.Fatal("expired code accepted")
	}
}

func TestKeysAndCookieConfig(t *testing.T) {
	if _, err := ParseJWEKey(""); err == nil {
		t.Fatal("empty JWE_KEY accepted")
	}
	if _, err := ParseJWEKey(strings.Repeat("ab", 16)); err == nil {
		t.Fatal("16-byte JWE_KEY accepted")
	}
	if _, err := ParseJWEKey(strings.Repeat("zz", 32)); err == nil {
		t.Fatal("non-hex JWE_KEY accepted")
	}
	if k, err := ParseJWEKey(strings.Repeat("ab", 32)); err != nil || len(k) != 32 {
		t.Fatal("valid JWE_KEY refused")
	}
	if _, err := New(newFakeStore(), Options{Secret: []byte("short"), JWEKey: testJWE}); err == nil {
		t.Fatal("short SECRET_KEY accepted")
	}
	if _, err := CookieConfigFor("prod", ""); err == nil {
		t.Fatal("prod without COOKIE_DOMAIN accepted")
	}
	c, _ := CookieConfigFor("prod", ".example.com")
	if !c.Secure || c.SameSite != http.SameSiteNoneMode || c.Domain != ".example.com" {
		t.Fatalf("prod cookie: %+v", c)
	}
	l, _ := CookieConfigFor("local", "")
	if l.Secure || l.SameSite != http.SameSiteLaxMode || l.Domain != "" {
		t.Fatalf("local cookie: %+v", l)
	}
}

func TestOriginGuard(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	svc.origins = []string{"http://localhost:4200"}
	h := svc.OriginGuard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	for _, tc := range []struct {
		method, origin string
		want           int
	}{{"POST", "https://evil.example", 403}, {"POST", "http://localhost:4200", 204}, {"POST", "", 204}, {"GET", "https://evil.example", 204}} {
		req := httptest.NewRequest(tc.method, "/api/x", nil)
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s from %q: want %d, got %d", tc.method, tc.origin, tc.want, rec.Code)
		}
	}
}

func TestRateLimiter(t *testing.T) {
	clk := &clock{t: time.Now()}
	l := newRateLimiter(clk.now)
	for i := 0; i < 3; i++ {
		if !l.allow("k", 3, time.Minute) {
			t.Fatal("under limit refused")
		}
	}
	if l.allow("k", 3, time.Minute) {
		t.Fatal("over limit allowed")
	}
	clk.t = clk.t.Add(61 * time.Second)
	if !l.allow("k", 3, time.Minute) {
		t.Fatal("window did not slide")
	}
}
