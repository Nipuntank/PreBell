package auth

// Runs the session rules against the real Postgres store. Skipped unless
// PREBELL_PG_TEST=<database url> (e.g. postgresql://postgres:postgres@127.0.0.1:54322/postgres).
// It creates and revokes user_session rows for dev-tester3@example.com only.

import (
	"context"
	"errors"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPGStoreSessionRules(t *testing.T) {
	url := os.Getenv("PREBELL_PG_TEST")
	if url == "" {
		t.Skip("set PREBELL_PG_TEST to run against Postgres")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	st := NewPGStore(pool)
	a, err := st.UserByEmail(ctx, "dev-tester3@example.com")
	if err != nil {
		t.Fatalf("dev-tester3 must exist in app_user: %v", err)
	}
	clk := &clock{t: time.Now()}
	svc, err := New(st, Options{Secret: testSecret, JWEKey: testJWE, Cookie: CookieConfig{SameSite: http.SameSiteLaxMode}, Now: clk.now})
	if err != nil {
		t.Fatal(err)
	}
	tok, sid := signIn(t, svc, a.ID)
	defer st.RevokeSession(ctx, sid) //nolint:errcheck

	if rec, _ := call(svc, tok); rec.Code != 200 {
		t.Fatalf("fresh: %d", rec.Code)
	}
	for i := 0; i < 3; i++ { // stay active up to 9h
		clk.t = clk.t.Add(3 * time.Hour)
		if rec, _ := call(svc, tok); rec.Code != 200 {
			t.Fatalf("step %d: %d", i, rec.Code)
		}
	}
	clk.t = clk.t.Add(3*time.Hour + time.Minute) // 12h01m: token expired, session live
	rec, _ := call(svc, tok)
	c := newCookie(rec)
	if rec.Code != 200 || c == nil {
		t.Fatalf("renewal against PG: %d", rec.Code)
	}
	if rec, _ := call(svc, tok); rec.Code != 401 {
		t.Fatalf("old copy after renewal against PG: want 401, got %d", rec.Code)
	}
	clk.t = clk.t.Add(4*time.Hour + time.Minute)
	if rec, _ := call(svc, c.Value); rec.Code != 401 {
		t.Fatalf("idle > 4h against PG: want 401, got %d", rec.Code)
	}
	if _, err := st.SessionForReissue(ctx, sid, time.Now()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("idle session must be revoked in PG, got %v", err)
	}
}
