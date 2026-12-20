package news

// Runs the news jobs through the real dispatcher + job_run logging. Skipped unless PREBELL_PG_TEST is
// set. Without an AI key both must record status 'skipped' with the reason. testOnlyNews = {-1} keeps
// the runs off real data: no news item or filing is loaded, marked or fanned out to any user.

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"prebell/api/internal/config"
	"prebell/api/internal/cron"
	"prebell/api/internal/db"
	"prebell/api/internal/llm"
	"prebell/api/internal/market"
	"prebell/api/internal/modules"
)

// jobsPG returns a dispatcher with only the named news jobs, scoped to no real rows.
func jobsPG(t *testing.T, names ...string) (context.Context, *pgxpool.Pool, *market.Calendar, *cron.Dispatcher) {
	t.Helper()
	dsn := os.Getenv("PREBELL_PG_TEST")
	if dsn == "" {
		t.Skip("set PREBELL_PG_TEST")
	}
	if llm.Configured() {
		t.Skip("an AI key is set: the jobs run AI instead of skipping")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	testOnlyNews, testOnlyUsers = []int64{-1}, []uuid.UUID{uuid.New()}
	t.Cleanup(func() { testOnlyNews, testOnlyUsers = nil, nil })
	loc, _ := time.LoadLocation("Asia/Kolkata")
	q := db.New(pool)
	cal := market.NewCalendar(q, loc)
	d := cron.NewDispatcher(q, cal, loc)
	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
	}
	for _, j := range Jobs(&modules.Deps{Cfg: &config.Config{Location: loc}, Q: q, Pool: pool, Cal: cal}) {
		if want[j.Name] {
			d.Register(j)
		}
	}
	return ctx, pool, cal, d
}

func lastRun(t *testing.T, ctx context.Context, pool *pgxpool.Pool, job string) (status, errText string) {
	t.Helper()
	if err := pool.QueryRow(ctx, `select status, coalesce(error,'') from job_run where job_name = $1 order by id desc limit 1`, job).
		Scan(&status, &errText); err != nil {
		t.Fatal(err)
	}
	return status, errText
}

func TestNewsImpactJobSkipsWithoutKey(t *testing.T) {
	ctx, pool, _, d := jobsPG(t, "news_fetch", "news_google", "news_impact", "news_brief_events")
	// 10:12 IST: only news_impact is due (fetch runs at :00/:15/.., Google News at :05–:10, events at 07:30).
	res := d.Tick(ctx, time.Date(2026, 12, 1, 10, 12, 0, 0, mustIST()))
	if len(res.Ran) != 1 || res.Ran[0] != "news_impact" || len(res.Errs) != 0 {
		t.Fatalf("tick %+v", res)
	}
	status, errText := lastRun(t, ctx, pool, "news_impact")
	if status != "skipped" {
		t.Fatalf("status %s (%s)", status, errText)
	}
	t.Logf("job_run news_impact: %s — %s", status, errText)
}

func TestNewsPicksJobSkipsWithoutAI(t *testing.T) {
	ctx, pool, cal, d := jobsPG(t, "news_picks")
	loc, _ := time.LoadLocation("Asia/Kolkata")
	now := time.Date(2026, 12, 8, 8, 40, 0, 0, loc)
	if ok, _ := cal.IsTradingDay(ctx, now); !ok {
		t.Skip("2026-12-08 is a holiday in this database")
	}
	res := d.Tick(ctx, now)
	if strings.Join(res.Ran, ",") != "news_picks" || len(res.Errs) != 0 {
		t.Fatalf("tick %+v", res)
	}
	status, errText := lastRun(t, ctx, pool, "news_picks")
	if status != "skipped" || !strings.Contains(errText, "AI not configured") {
		t.Fatalf("news_picks: %s (%s)", status, errText)
	}
	t.Logf("job_run news_picks: %s — %s", status, errText)
}

func mustIST() *time.Location {
	loc, _ := time.LoadLocation("Asia/Kolkata")
	return loc
}
