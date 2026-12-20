package analysis

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"prebell/api/internal/analysis/store"
	"prebell/api/internal/db"
)

// Runs the job functions once against a real database, for the fixture user dev-p6@example.com only
// (store.Only), so no other user's snapshots, screens, notices or weekly reports are touched.
// Skipped unless P6_LIVE_DB is set:
//
//	P6_LIVE_DB=postgresql://postgres:postgres@127.0.0.1:54322/postgres go test ./internal/modules/analysis -run TestAnalysisJobsLive -v
func TestAnalysisJobsLive(t *testing.T) {
	url := os.Getenv("P6_LIVE_DB")
	if url == "" {
		t.Skip("set P6_LIVE_DB to run the jobs against a real database")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var uid uuid.UUID
	if err := pool.QueryRow(ctx, `select id from app_user where email = 'dev-p6@example.com'`).Scan(&uid); err != nil {
		t.Skip("dev-p6@example.com missing")
	}
	loc, _ := time.LoadLocation("Asia/Kolkata")
	st := store.New(pool, db.New(pool), loc)
	st.Only = []uuid.UUID{uid}
	for name, fn := range map[string]func(context.Context, *store.Store) (int, any, error){
		"p6_snapshots": snapshotsJob, "p6_screens_notices": screensNoticesJob,
	} {
		n, detail, err := fn(ctx, st)
		b, _ := json.Marshal(detail)
		t.Logf("%s: rows=%d detail=%s err=%v", name, n, b, err)
		if err != nil {
			t.Fatal(err)
		}
	}
}
