package settings

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"prebell/api/internal/auth"
	"prebell/api/internal/config"
	"prebell/api/internal/db"
	"prebell/api/internal/modules"
	"prebell/api/internal/modules/modtest"
)

// AI delivery preferences default on and are per user. Runs inside a transaction that is rolled back;
// the two users are created by the test.
func TestAIPrefsPerUser(t *testing.T) {
	pool := modtest.Pool(t)
	defer pool.Close()
	ctx := context.Background()
	loc, _ := time.LoadLocation("Asia/Kolkata")
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	a, b := uuid.New(), uuid.New()
	for _, u := range []uuid.UUID{a, b} {
		if _, err := tx.Exec(ctx, `insert into app_user (id, email) values ($1, $2)`, u, "dev-prefs-"+u.String()[:8]+"@example.com"); err != nil {
			t.Fatal(err)
		}
	}
	s := &handlers{&modules.Deps{Cfg: &config.Config{Location: loc}, Pool: pool, Q: db.New(tx)}}

	// preferences default on, per user
	var prefs map[string]bool
	modtest.GetJSON(t, s.getPrefs, "/api/notifications/ai-prefs", a, &prefs)
	if !prefs["premarket"] || !prefs["newsPicks"] {
		t.Fatalf("defaults %v", prefs)
	}
	req := httptest.NewRequest(http.MethodPut, "/api/notifications/ai-prefs", strings.NewReader(`{"newsPicks": false}`))
	req = req.WithContext(auth.WithUser(req.Context(), &auth.User{ID: a}))
	rec := httptest.NewRecorder()
	s.putPrefs(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"newsPicks":false`) || !strings.Contains(rec.Body.String(), `"premarket":true`) {
		t.Fatalf("put %d %s", rec.Code, rec.Body.String())
	}
	modtest.GetJSON(t, s.getPrefs, "/api/notifications/ai-prefs", b, &prefs)
	if !prefs["newsPicks"] {
		t.Fatal("B's preference changed by A")
	}
}
