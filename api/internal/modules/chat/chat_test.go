package chat

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"prebell/api/internal/auth"
	"prebell/api/internal/config"
	"prebell/api/internal/modules"
)

// SSE wire format of POST /api/chat without an API key: session → delta(notice) → done.
// Uses the local database (skips without it); the throwaway user is deleted afterwards (cascade).
func TestChatSSENotConfigured(t *testing.T) {
	if os.Getenv("ANTHROPIC_API_KEY") != "" {
		t.Skip("ANTHROPIC_API_KEY set: this test covers the not-configured path")
	}
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		url = "postgresql://postgres:postgres@127.0.0.1:54322/postgres"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, url)
	if err == nil {
		err = pool.Ping(ctx)
	}
	if err != nil {
		t.Skip("no local database: ", err)
	}
	defer pool.Close()
	uid := uuid.New()
	if _, err := pool.Exec(context.Background(), `insert into app_user (id, email) values ($1, $2)`, uid, "p5-sse-"+uid.String()[:8]+"@example.com"); err != nil {
		t.Skip("cannot create test user: ", err)
	}
	defer pool.Exec(context.Background(), `delete from app_user where id = $1`, uid) //nolint:errcheck

	loc, _ := time.LoadLocation("Asia/Kolkata")
	s := &handlers{&modules.Deps{Cfg: &config.Config{Location: loc}, Pool: pool}}
	req := httptest.NewRequest(http.MethodPost, "/api/chat", strings.NewReader(`{"message":"Why is my portfolio down today?"}`))
	req.Header.Set("Accept", "text/event-stream")
	req = req.WithContext(auth.WithUser(req.Context(), &auth.User{ID: uid}))
	rec := httptest.NewRecorder()
	s.chat(rec, req)

	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content-type = %q (body %s)", ct, rec.Body.String())
	}
	var names []string
	sc := bufio.NewScanner(strings.NewReader(rec.Body.String()))
	for sc.Scan() {
		if n, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
			names = append(names, n)
		}
	}
	if strings.Join(names, ",") != "session,delta,done" || !strings.Contains(rec.Body.String(), "AI not configured yet") {
		t.Fatalf("events %v body:\n%s", names, rec.Body.String())
	}

	// JSON mode + session ownership (another user's session id → 404)
	other := uuid.New()
	req2 := httptest.NewRequest(http.MethodPost, "/api/chat", strings.NewReader(`{"message":"hi","sessionId":999999999}`))
	req2.Header.Set("Accept", "text/event-stream")
	req2 = req2.WithContext(auth.WithUser(req2.Context(), &auth.User{ID: other}))
	rec2 := httptest.NewRecorder()
	s.chat(rec2, req2)
	if rec2.Code != http.StatusNotFound {
		t.Fatalf("foreign session: %d %s", rec2.Code, rec2.Body.String())
	}
}
