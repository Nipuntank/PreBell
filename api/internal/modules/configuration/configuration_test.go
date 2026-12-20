package configuration

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"prebell/api/internal/auth"
	"prebell/api/internal/config"
	"prebell/api/internal/modules"
)

func put(t *testing.T, cfg *config.Config, email, body string) *httptest.ResponseRecorder {
	t.Helper()
	s := &handlers{&modules.Deps{Cfg: cfg}}
	req := httptest.NewRequest(http.MethodPut, "/api/configuration/ai-provider", strings.NewReader(body))
	req = req.WithContext(auth.WithUser(req.Context(), &auth.User{ID: uuid.New(), Email: email}))
	rec := httptest.NewRecorder()
	s.putProvider(rec, req)
	return rec
}

// The switch refuses before touching the database: unknown provider, a provider without its key, or a
// user who is not in CONFIG_ADMIN_EMAILS.
func TestPutProviderGuards(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("GEMINI_API_KEY", "gk")
	open := &config.Config{}
	if rec := put(t, open, "a@x.com", `{"provider":"bogus"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("bogus: %d", rec.Code)
	}
	rec := put(t, open, "a@x.com", `{"provider":"claude"}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "ANTHROPIC_API_KEY") {
		t.Errorf("claude without key: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "gk") {
		t.Error("response leaks a key value")
	}
	locked := &config.Config{ConfigAdmins: []string{"owner@x.com"}}
	if rec := put(t, locked, "a@x.com", `{"provider":"gemini"}`); rec.Code != http.StatusForbidden {
		t.Errorf("non-admin: %d", rec.Code)
	}
	if !locked.CanConfigure(" Owner@X.com ") || locked.CanConfigure("a@x.com") || !open.CanConfigure("anyone@x.com") {
		t.Error("CanConfigure")
	}
}

func TestPurposeLabel(t *testing.T) {
	if purposeLabel("news_match") != "Headline matching" || purposeLabel("new_thing") != "New thing" {
		t.Error(purposeLabel("new_thing"))
	}
}
