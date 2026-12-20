package impact

// Live end-to-end check against the real sources and the local database. Skipped unless P4_LIVE=1:
//
//	cd api && P4_LIVE=1 DATABASE_URL=postgresql://postgres:postgres@127.0.0.1:54322/postgres \
//	  go test -run TestLive -v -count=1 ./internal/impact/
//
// It runs the same steps as the news_fetch / news_google / news_impact cron jobs once and prints
// per-source counts. Without ANTHROPIC_API_KEY the impact step is code-only (no news_impact rows).

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"prebell/api/internal/news"
)

type allDays struct{}

func (allDays) IsTradingDay(_ context.Context, t time.Time) (bool, error) {
	wd := t.Weekday()
	return wd != time.Saturday && wd != time.Sunday, nil
}

func TestLive(t *testing.T) {
	if os.Getenv("P4_LIVE") != "1" {
		t.Skip("set P4_LIVE=1 to run against real sources + local DB")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	pool, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	loc, _ := time.LoadLocation("Asia/Kolkata")
	// Scope: only news items this run inserts are processed, and the fixture user dev-p4@example.com is the
	// only watcher, so no other user gets alerts or brief items and no older news is marked processed.
	var uid uuid.UUID
	if err := pool.QueryRow(ctx, `select id from app_user where email = 'dev-p4@example.com'`).Scan(&uid); err != nil {
		t.Skip("dev-p4@example.com missing")
	}
	var maxBefore int64
	if err := pool.QueryRow(ctx, `select coalesce(max(id), 0) from news_item`).Scan(&maxBefore); err != nil {
		t.Fatal(err)
	}
	p := news.NewPipeline(&news.Store{Pool: pool}, loc)
	out := map[string]any{}
	feeds, err := p.RunFeeds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range feeds {
		out[k] = v
	}
	if out["nse_announcements"], err = p.RunNSE(ctx); err != nil {
		t.Fatal(err)
	}
	if out["bse_announcements"], err = p.RunBSE(ctx); err != nil {
		t.Fatal(err)
	}
	if out["google_news"], err = p.RunGoogleNews(ctx, 8, 45*time.Minute); err != nil {
		t.Fatal(err)
	}
	b, _ := json.MarshalIndent(out, "", "  ")
	t.Logf("fetch:\n%s", b)

	var fetched []int64
	rows, err := pool.Query(ctx, `select id from news_item where id > $1`, maxBefore)
	if err != nil {
		t.Fatal(err)
	}
	if fetched, err = pgx.CollectRows(rows, pgx.RowTo[int64]); err != nil {
		t.Fatal(err)
	}
	if len(fetched) == 0 {
		t.Log("no new news items this run; nothing to process")
		return
	}
	pr := &Processor{Pool: pool, Cal: allDays{}, Loc: loc, StaleAge: 3 * time.Hour, OnlyNews: fetched, OnlyUsers: []uuid.UUID{uid}}
	if a, err := NewAIAnalyst(pool); err == nil {
		pr.Analyst = a
	}
	st, err := pr.Run(ctx, 2000)
	if err != nil {
		t.Fatal(err)
	}
	b, _ = json.MarshalIndent(st, "", "  ")
	t.Logf("impact (ai=%v):\n%s", pr.Analyst != nil, b)
}
