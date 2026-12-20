// Package evening is the nightly data chain: the Python jobs that GitHub Actions runs in production
// (.github/workflows/phase1-market-data.yml at 19:00 + 23:30 and phase5-analytics.yml at 20:00), run as
// one /cron/tick job, evening_chain, so a machine that only has the 5-minute tick keeps its data fresh.
//
// Steps (each one is `uv run prebelljobs <job>` in jobs/, and logs its own job_run row):
//
//	instrument_master
//	for every NSE trading day not loaded yet, oldest first:  bhavcopy (BHAV_DATE=day) → index_history → analytics_nightly
//	fii_dii, price_backfill                                  (once, after new days loaded)
//	amfi_nav                                                 (when the tracked schemes' NAV is behind)
//
// When: Mon–Fri from 19:30 IST. Due is state-based, not clock-based: it compares what the database holds
// (latest bhavcopy day, latest signal day, NAV date of the tracked schemes) with what should exist by now,
// so a late tick (the Mac was asleep at 19:30) or a machine that was off for days catches up on the next
// tick, up to CatchUpDays back. Data not published yet (NSE / AMFI) ends a run as 'skipped' and the next
// attempt follows RetryEvery later, up to MaxAttempts runs (MaxFailures failed ones) per evening.
// Weekends and NSE holidays load no prices; on a weekday NSE holiday amfi_nav is tried once, because AMFI
// may still publish. The job is Async (it outlasts a tick) and never overlaps itself: the dispatcher skips
// it while a run is in progress and a Postgres advisory lock guards against a second server process.
package evening

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"prebell/api/internal/jobrun"
)

// JobName is the job_run.job_name of the chain.
const JobName = "evening_chain"

var (
	// StartHour:StartMin IST opens the evening window (NSE's bhavcopy is usually out by ~18:00-19:00).
	StartHour, StartMin = 19, 30
	// RetryEvery spaces the attempts of one evening (data not published yet, or a failed step).
	RetryEvery = 15 * time.Minute
	// MaxAttempts runs per evening: 20 × 15 min reaches past midnight, when AMFI is late.
	MaxAttempts = 20
	// MaxFailures failed runs per evening; each one Telegrams the admin (job_failure_notifier), so stop there.
	MaxFailures = 3
	// CatchUpDays is how far back (calendar days) a run will load missed bhavcopies.
	CatchUpDays = 14
	// StepTimeout caps one Python job (price_backfill's first run is the slow one).
	StepTimeout = 20 * time.Minute
)

// TradingDays is the slice of *market.Calendar the chain needs.
type TradingDays interface {
	IsTradingDay(ctx context.Context, t time.Time) (bool, error)
}

// State is what the database holds now. Dates are midnight in the app time zone; zero = none.
type State struct {
	LastBhav   time.Time // max price_daily.trade_date loaded from the NSE bhavcopy
	LastSignal time.Time // max signal_daily.signal_date (the last day analytics_nightly finished)
	LastNAV    time.Time // NAV date of the tracked schemes (the oldest of those that publish daily)
	Attempts   int       // evening_chain runs started since the current window opened
	Failures   int       // ... of which failed
	LastStart  time.Time // start of the latest evening_chain run
}

// Store reads State and holds the cross-process run lock (PGStore in production).
type Store interface {
	State(ctx context.Context, today, window time.Time) (State, error)
	// Lock takes the run lock; ok is false while another process holds it.
	Lock(ctx context.Context) (unlock func(), ok bool, err error)
}

// Runner runs one prebelljobs job; env adds KEY=VALUE pairs to the child's environment (Exec in production).
type Runner interface {
	Run(ctx context.Context, job string, env ...string) error
}

// Plan is what is still to do at a given moment.
type Plan struct {
	NAVDay    time.Time   // latest weekday whose evening has started
	Window    time.Time   // NAVDay at StartHour:StartMin: attempts are counted from here
	EODDay    time.Time   // latest NSE trading day whose evening has started (zero if none in range)
	Days      []time.Time // trading days whose bhavcopy is not loaded yet, oldest first
	Analytics bool        // prices are loaded but analytics_nightly has not caught up with them
	NAV       bool        // tracked NAVs are older than NAVDay
	NAVOnce   bool        // NAVDay is an NSE holiday: try amfi_nav once, no retries
	State     State
}

// Pending reports whether anything is left to do.
func (p Plan) Pending() bool { return len(p.Days) > 0 || p.Analytics || p.NAV }

func (p Plan) equity() bool { return len(p.Days) > 0 || p.Analytics }

// Chain is the evening_chain job.
type Chain struct {
	Store  Store
	Cal    TradingDays
	Runner Runner
	Loc    *time.Location
	Now    func() time.Time // defaults to time.Now
	// Off disables the job (Due is always false): production loads this data with the GitHub workflows
	// and its container has no Python.
	Off bool

	mu       sync.Mutex
	lastNote string
}

func (c *Chain) now() time.Time {
	if c.Now != nil {
		return c.Now().In(c.Loc)
	}
	return time.Now().In(c.Loc)
}

func dayOf(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

func isWeekday(t time.Time) bool { return t.Weekday() != time.Saturday && t.Weekday() != time.Sunday }

// windowOpens is day d at StartHour:StartMin.
func windowOpens(d time.Time) time.Time {
	y, m, dd := d.Date()
	return time.Date(y, m, dd, StartHour, StartMin, 0, 0, d.Location())
}

// latestEvening is the latest weekday (today or earlier) whose evening window has opened.
func latestEvening(now time.Time) time.Time {
	d := dayOf(now)
	if now.Before(windowOpens(d)) {
		d = d.AddDate(0, 0, -1)
	}
	for !isWeekday(d) {
		d = d.AddDate(0, 0, -1)
	}
	return d
}

func ymd(t time.Time) string {
	if t.IsZero() {
		return "none"
	}
	return t.Format("2006-01-02")
}

// Plan reads the state and works out what is left at now.
func (c *Chain) Plan(ctx context.Context, now time.Time) (Plan, error) {
	now = now.In(c.Loc)
	today := dayOf(now)
	p := Plan{NAVDay: latestEvening(now)}
	p.Window = windowOpens(p.NAVDay)
	st, err := c.Store.State(ctx, today, p.Window)
	if err != nil {
		return p, err
	}
	p.State = st
	// Weekdays only, like the bhavcopy job: a weekend special session (Muhurat) has no regular bhavcopy run.
	var trading []time.Time
	navTrading := false
	for d := today.AddDate(0, 0, -CatchUpDays); !d.After(p.NAVDay); d = d.AddDate(0, 0, 1) {
		if !isWeekday(d) {
			continue
		}
		ok, err := c.Cal.IsTradingDay(ctx, d)
		if err != nil {
			return p, err
		}
		if ok {
			trading = append(trading, d)
			navTrading = navTrading || d.Equal(p.NAVDay)
		}
	}
	if n := len(trading); n > 0 {
		p.EODDay = trading[n-1]
	}
	for _, d := range trading {
		if st.LastBhav.IsZero() || d.After(st.LastBhav) {
			p.Days = append(p.Days, d)
		}
	}
	p.Analytics = len(p.Days) == 0 && !st.LastBhav.IsZero() && st.LastSignal.Before(st.LastBhav)
	p.NAV = st.LastNAV.Before(p.NAVDay)
	p.NAVOnce = p.NAV && !navTrading
	return p, nil
}

// decide applies the retry rules to a plan: (due, a one-line status for the log).
func (p Plan) decide(now time.Time) (bool, string) {
	st := p.State
	if !p.Pending() {
		return false, fmt.Sprintf("up to date (prices %s, signals %s, NAVs %s); next window opens %s",
			ymd(st.LastBhav), ymd(st.LastSignal), ymd(st.LastNAV), nextWindow(now).Format("2006-01-02 15:04"))
	}
	if st.Failures >= MaxFailures {
		return false, fmt.Sprintf("gave up for the %s evening after %d failed runs (see job_run)", ymd(p.NAVDay), st.Failures)
	}
	if st.Attempts >= MaxAttempts {
		return false, fmt.Sprintf("gave up for the %s evening after %d runs: %s", ymd(p.NAVDay), st.Attempts, p.todo())
	}
	if !p.equity() && p.NAVOnce && st.Attempts > 0 {
		return false, fmt.Sprintf("%s is an NSE holiday and AMFI published no NAV for it (tried once)", ymd(p.NAVDay))
	}
	if !st.LastStart.IsZero() && now.Sub(st.LastStart) < RetryEvery {
		return false, fmt.Sprintf("retry after %s: %s", st.LastStart.Add(RetryEvery).In(now.Location()).Format("15:04"), p.todo())
	}
	return true, "due: " + p.todo()
}

func (p Plan) todo() string {
	var parts []string
	if n := len(p.Days); n > 0 {
		parts = append(parts, fmt.Sprintf("bhavcopy %s..%s (%d day(s))", ymd(p.Days[0]), ymd(p.Days[n-1]), n))
	}
	if p.Analytics {
		parts = append(parts, "analytics for "+ymd(p.State.LastBhav))
	}
	if p.NAV {
		parts = append(parts, "AMFI NAV for "+ymd(p.NAVDay))
	}
	return strings.Join(parts, ", ")
}

// nextWindow is the next weekday evening window after now.
func nextWindow(now time.Time) time.Time {
	d := dayOf(now)
	if !now.Before(windowOpens(d)) {
		d = d.AddDate(0, 0, 1)
	}
	for !isWeekday(d) {
		d = d.AddDate(0, 0, 1)
	}
	return windowOpens(d)
}

// note logs the status line when it changes, so the API log shows the job's decision once, not every tick.
func (c *Chain) note(msg string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if msg != c.lastNote {
		c.lastNote = msg
		slog.Info("evening_chain", "status", msg)
	}
}

// Due is the cron Due func.
func (c *Chain) Due(ctx context.Context, now time.Time) (bool, error) {
	if c.Off {
		c.note("off (EVENING_CHAIN=off, or not a local env without EVENING_CHAIN=on)")
		return false, nil
	}
	p, err := c.Plan(ctx, now)
	if err != nil {
		return false, err
	}
	due, msg := p.decide(now.In(c.Loc))
	c.note(msg)
	return due, nil
}

// Step is one Python job of a run, for job_run.detail.
type Step struct {
	Job     string  `json:"job"`
	Date    string  `json:"date,omitempty"`
	Seconds float64 `json:"seconds"`
	Error   string  `json:"error,omitempty"`
}

// Report is the job_run.detail of a run.
type Report struct {
	Plan    string   `json:"plan"`
	Loaded  []string `json:"loaded,omitempty"` // bhavcopy days loaded (each followed by analytics)
	NAVDate string   `json:"navDate,omitempty"`
	Waiting []string `json:"waiting,omitempty"` // not published yet: retried later
	Steps   []Step   `json:"steps"`
}

// Run is one attempt: everything the plan says is missing, in order.
func (c *Chain) Run(ctx context.Context) (int, any, error) {
	unlock, ok, err := c.Store.Lock(ctx)
	if err != nil {
		return 0, nil, err
	}
	if !ok {
		return 0, nil, jobrun.Skip("another evening_chain run holds the lock")
	}
	defer unlock()

	now := c.now()
	p, err := c.Plan(ctx, now)
	if err != nil {
		return 0, nil, err
	}
	rep := &Report{Plan: p.todo(), Steps: []Step{}}
	if !p.Pending() {
		return 0, rep, nil
	}
	var failed []string
	step := func(job, date string, env ...string) bool {
		t0 := time.Now()
		sctx, cancel := context.WithTimeout(ctx, StepTimeout)
		err := c.Runner.Run(sctx, job, env...)
		cancel()
		s := Step{Job: job, Date: date, Seconds: time.Since(t0).Round(100 * time.Millisecond).Seconds()}
		if err != nil {
			s.Error = err.Error()
			failed = append(failed, job)
		}
		rep.Steps = append(rep.Steps, s)
		return err == nil
	}
	state := func() (State, bool) {
		st, err := c.Store.State(ctx, dayOf(now), p.Window)
		if err != nil {
			failed = append(failed, "state check")
			rep.Steps = append(rep.Steps, Step{Job: "state check", Error: err.Error()})
			return st, false
		}
		return st, true
	}

	if len(p.Days) > 0 {
		step("instrument_master", "") // a failure here is reported but does not block the prices
		for _, d := range p.Days {
			ds := ymd(d)
			if !step("bhavcopy", ds, "BHAV_DATE="+ds) {
				break
			}
			st, ok := state()
			if !ok {
				break
			}
			if st.LastBhav.Before(d) {
				rep.Waiting = append(rep.Waiting, "NSE bhavcopy for "+ds)
				break
			}
			rep.Loaded = append(rep.Loaded, ds)
			step("index_history", ds) // NIFTY levels for the signals; analytics still runs without them
			if !step("analytics_nightly", ds) {
				break // the next day's analytics builds on this one: retry later, in order
			}
		}
		if len(rep.Loaded) > 0 {
			step("fii_dii", "")
			step("price_backfill", "")
		}
	} else if p.Analytics {
		step("analytics_nightly", ymd(p.State.LastBhav))
	}

	if p.NAV && step("amfi_nav", ymd(p.NAVDay)) {
		if st, ok := state(); ok {
			rep.NAVDate = ymd(st.LastNAV)
			if st.LastNAV.Before(p.NAVDay) {
				w := "AMFI NAV for " + ymd(p.NAVDay)
				if p.NAVOnce {
					w += " (NSE holiday, not retried)"
				}
				rep.Waiting = append(rep.Waiting, w)
			}
		}
	}

	rows := len(rep.Loaded)
	switch {
	case len(failed) > 0:
		return rows, rep, fmt.Errorf("evening chain: %s failed (see their job_run rows); retry after %s",
			strings.Join(failed, ", "), RetryEvery)
	case len(rep.Waiting) > 0:
		return rows, rep, jobrun.Skip("not published yet: " + strings.Join(rep.Waiting, ", ") + "; retry after " + RetryEvery.String())
	}
	return rows, rep, nil
}
