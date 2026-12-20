// Package cron is the /cron/tick dispatcher. Cloud Scheduler (or `make tick` locally) calls it every
// 5 minutes; each registered job decides if it is due based on the IST clock.
package cron

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"prebell/api/internal/db"
	"prebell/api/internal/jobrun"
	"prebell/api/internal/market"
)

type Job struct {
	Name string
	// Due reports whether the job should run on this tick. now is in IST.
	Due func(ctx context.Context, now time.Time) (bool, error)
	Run func(ctx context.Context) (rows int, detail any, err error)
	// Timeout per run (default 60s).
	Timeout time.Duration
	// Async runs the job in the background, detached from the tick request, for work that outlasts a
	// tick (the scheduler's curl gives up after ~280s). It is still logged to job_run. While a run is in
	// progress the job is not started again (Due is not even asked), so it never overlaps itself.
	Async bool
}

type Dispatcher struct {
	q    *db.Queries
	cal  *market.Calendar
	loc  *time.Location
	jobs []Job

	// run executes one job with job_run logging (jobrun.Run; tests swap it).
	run     func(ctx context.Context, q *db.Queries, name string, fn func(ctx context.Context) (int, any, error)) error
	mu      sync.Mutex
	running map[string]bool // async jobs in progress
	wg      sync.WaitGroup
}

func NewDispatcher(q *db.Queries, cal *market.Calendar, loc *time.Location) *Dispatcher {
	return &Dispatcher{q: q, cal: cal, loc: loc, run: jobrun.Run, running: map[string]bool{}}
}

func (d *Dispatcher) Register(j Job) { d.jobs = append(d.jobs, j) }

type TickResult struct {
	At  time.Time `json:"at"`
	Ran []string  `json:"ran"`
	// Started lists the async jobs this tick started in the background (their outcome is in job_run).
	Started []string          `json:"started,omitempty"`
	Errs    map[string]string `json:"errors,omitempty"`
}

// Tick runs every due job sequentially (work must finish inside the request on Cloud Run), except
// Async jobs, which it starts in the background and does not wait for.
func (d *Dispatcher) Tick(ctx context.Context, now time.Time) TickResult {
	now = now.In(d.loc)
	res := TickResult{At: now, Errs: map[string]string{}}
	for _, j := range d.jobs {
		if j.Async && !d.claim(j.Name) {
			continue // previous run still going
		}
		due, err := j.Due(ctx, now)
		if err != nil || !due {
			if j.Async {
				d.release(j.Name)
			}
			if err != nil {
				res.Errs[j.Name] = "due check: " + err.Error()
			}
			continue
		}
		timeout := j.Timeout
		if timeout == 0 {
			timeout = 60 * time.Second
		}
		if j.Async {
			d.wg.Add(1)
			go func(j Job) {
				defer d.wg.Done()
				defer d.release(j.Name)
				// Not tied to the tick request: the scheduler hanging up must not kill the run.
				jctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
				defer cancel()
				_ = d.run(jctx, d.q, j.Name, j.Run) // failures are logged and land in job_run
			}(j)
			res.Started = append(res.Started, j.Name)
			continue
		}
		jctx, cancel := context.WithTimeout(ctx, timeout)
		err = d.run(jctx, d.q, j.Name, j.Run)
		cancel()
		res.Ran = append(res.Ran, j.Name)
		if err != nil {
			res.Errs[j.Name] = err.Error()
		}
	}
	slog.Info("cron tick", "ran", res.Ran, "started", res.Started, "errors", len(res.Errs))
	return res
}

// Wait blocks until every async run started so far has finished (tests, graceful shutdown).
func (d *Dispatcher) Wait() { d.wg.Wait() }

func (d *Dispatcher) claim(name string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.running[name] {
		return false
	}
	d.running[name] = true
	return true
}

func (d *Dispatcher) release(name string) {
	d.mu.Lock()
	delete(d.running, name)
	d.mu.Unlock()
}

// ---- schedule helpers (all times IST) ----

// EveryTick: run on every 5-minute tick.
func EveryTick() func(context.Context, time.Time) (bool, error) {
	return func(context.Context, time.Time) (bool, error) { return true, nil }
}

// EveryNMinutes: run when minute-of-day is divisible by n (n should be a multiple of 5).
func EveryNMinutes(n int) func(context.Context, time.Time) (bool, error) {
	return func(_ context.Context, now time.Time) (bool, error) {
		return (now.Hour()*60+now.Minute())%n < 5, nil
	}
}

// DailyAt: run once in the 5-minute window starting at hh:mm.
func DailyAt(hh, mm int) func(context.Context, time.Time) (bool, error) {
	return func(_ context.Context, now time.Time) (bool, error) {
		start := hh*60 + mm
		cur := now.Hour()*60 + now.Minute()
		return cur >= start && cur < start+5, nil
	}
}

// OnTradingDays wraps a schedule so it only fires on NSE trading days.
func OnTradingDays(cal *market.Calendar, inner func(context.Context, time.Time) (bool, error)) func(context.Context, time.Time) (bool, error) {
	return func(ctx context.Context, now time.Time) (bool, error) {
		ok, err := cal.IsTradingDay(ctx, now)
		if err != nil || !ok {
			return false, err
		}
		return inner(ctx, now)
	}
}

// DuringMarketHours fires on every tick while the market is open.
func DuringMarketHours(cal *market.Calendar) func(context.Context, time.Time) (bool, error) {
	return func(ctx context.Context, now time.Time) (bool, error) { return cal.IsMarketOpen(ctx, now) }
}
