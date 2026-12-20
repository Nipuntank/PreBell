package httpapi

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"prebell/api/internal/auth"
	"prebell/api/internal/config"
	"prebell/api/internal/modules"
)

// Module routes sit behind the /api auth middleware: no session cookie → 401 (no database needed).
func TestRoutesNeedAuth(t *testing.T) {
	cookie, _ := auth.CookieConfigFor("local", "")
	svc, err := auth.New(nil, auth.Options{Secret: bytes.Repeat([]byte("s"), 32), JWEKey: bytes.Repeat([]byte("k"), 32), Cookie: cookie,
		AllowedOrigins: []string{"http://localhost:4200"}})
	if err != nil {
		t.Fatal(err)
	}
	loc, _ := time.LoadLocation("Asia/Kolkata")
	h := (&Server{Deps: &modules.Deps{Cfg: &config.Config{Location: loc, CORSOrigins: []string{"http://localhost:4200"}}, Auth: svc}}).Routes()
	for _, path := range []string{"/api/premarket/today", "/api/news/picks", "/api/notifications/ai-prefs", "/api/configuration"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s without a session: %d %s", path, rec.Code, rec.Body.String())
		}
	}
}
