package premarket

// Runs premarket_outlook through the real dispatcher + job_run logging. Skipped unless PREBELL_PG_TEST
// is set. Without an AI key the job records 'skipped' and stores nothing (premarket.Job.Run returns
// before any write); Due only reads market_outlook.

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"prebell/api/internal/config"
	"prebell/api/internal/cron"
	"prebell/api/internal/db"
	"prebell/api/internal/llm"
	"prebell/api/internal/market"
	"prebell/api/internal/modules"
)

func TestPremarketJobSkipsWithoutAI(t *testing.T) {
	dsn := os.Getenv("PREBELL_PG_TEST")
	if dsn == "" {
		t.Skip("set PREBELL_PG_TEST")
	}
	if _, err := llm.New(nil); !errors.Is(err, llm.ErrNotConfigured) {
		t.Skip("an AI key is set: the job runs AI instead of skipping")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	loc, _ := time.LoadLocation("Asia/Kolkata")
	q := db.New(pool)
	cal := market.NewCalendar(q, loc)
	d := cron.NewDispatcher(q, cal, loc)
	for _, j := range Jobs(&modules.Deps{Cfg: &config.Config{Location: loc}, Q: q, Pool: pool, Cal: cal}) {
		d.Register(j)
	}
	// Tuesday 08:40 IST: due; 10:00: not.
	now := time.Date(2026, 12, 8, 8, 40, 0, 0, loc)
	if ok, _ := cal.IsTradingDay(ctx, now); !ok {
		t.Skip("2026-12-08 is a holiday in this database")
	}
	res := d.Tick(ctx, now)
	if strings.Join(res.Ran, ",") != "premarket_outlook" || len(res.Errs) != 0 {
		t.Fatalf("tick %+v", res)
	}
	var status, errText string
	if err := pool.QueryRow(ctx, `select status, coalesce(error,'') from job_run where job_name = 'premarket_outlook' order by id desc limit 1`).
		Scan(&status, &errText); err != nil {
		t.Fatal(err)
	}
	if status != "skipped" || !strings.Contains(errText, "AI not configured") {
		t.Fatalf("premarket_outlook: %s (%s)", status, errText)
	}
	t.Logf("job_run premarket_outlook: %s — %s", status, errText)
	if res := d.Tick(ctx, time.Date(2026, 12, 8, 10, 0, 0, 0, loc)); len(res.Ran) != 0 {
		t.Fatalf("outlook due at 10:00: %+v", res)
	}
}
