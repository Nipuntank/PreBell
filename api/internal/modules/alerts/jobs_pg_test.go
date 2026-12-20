package alerts

// eodPending against the local database, inside a transaction that is always rolled back (the job_run rows
// it inserts never land). Dates are in 2030 so the real job_run rows cannot interfere.

import (
	"context"
	"testing"
	"time"

	"prebell/api/internal/modules/modtest"
)

func TestEODDueAfterLaterBhavcopyPG(t *testing.T) {
	pool := modtest.Pool(t)
	defer pool.Close()
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	ist, _ := time.LoadLocation("Asia/Kolkata")
	at := func(hh, mm int) time.Time { return time.Date(2030, 1, 7, hh, mm, 0, 0, ist) }
	insert := func(job, status string, start, end time.Time) {
		t.Helper()
		if _, err := tx.Exec(ctx, `insert into job_run (job_name, runner, started_at, finished_at, status)
			values ($1, case when $1 = 'bhavcopy' then 'python' else 'go' end, $2, $3, $4)`, job, start, end, status); err != nil {
			t.Fatal(err)
		}
	}
	check := func(now time.Time, want bool, why string) {
		t.Helper()
		got, err := eodPending(ctx, tx, now)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("%s: due=%v at %v", why, got, now.Format("15:04"))
		}
	}
	check(at(19, 0), false, "before the window")
	check(at(19, 30), true, "window opens: first evaluation")
	insert("alert_eval_eod", "ok", at(19, 30), at(19, 31))
	check(at(19, 35), false, "evaluated, no newer bhavcopy")
	insert("bhavcopy", "skipped", at(19, 32), at(19, 33))
	check(at(19, 40), false, "a skipped bhavcopy loaded nothing")
	insert("bhavcopy", "ok", at(19, 36), at(19, 37))
	check(at(19, 40), true, "bhavcopy loaded after the evaluation")
	insert("alert_eval_eod", "ok", at(19, 40), at(19, 41))
	check(at(19, 45), false, "evaluated on the new prices")
}
