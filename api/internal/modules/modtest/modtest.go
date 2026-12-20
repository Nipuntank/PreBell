// Package modtest has helpers for module tests that need the local database.
package modtest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"prebell/api/internal/auth"
)

// Pool opens the local test database (PREBELL_PG_TEST, else DATABASE_URL, else local Supabase) and
// skips the test when it is not reachable or the pre-market migration is missing. Tests that write must
// do so inside a transaction they roll back, or only on rows they created.
func Pool(t *testing.T) *pgxpool.Pool {
	url := os.Getenv("PREBELL_PG_TEST")
	if url == "" {
		url = os.Getenv("DATABASE_URL")
	}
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
	var ok bool
	if err := pool.QueryRow(ctx, `select to_regclass('public.market_outlook') is not null`).Scan(&ok); err != nil || !ok {
		pool.Close()
		t.Skip("migration 20261203007000 not applied")
	}
	return pool
}

// GetJSON calls handler h as user uid with GET path and decodes the JSON answer into out (when not nil).
func GetJSON(t *testing.T, h http.HandlerFunc, path string, uid uuid.UUID, out any) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req = req.WithContext(auth.WithUser(req.Context(), &auth.User{ID: uid}))
	rec := httptest.NewRecorder()
	h(rec, req)
	if out != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatalf("%s: %v %s", path, err, rec.Body.String())
		}
	}
	return rec.Code
}
