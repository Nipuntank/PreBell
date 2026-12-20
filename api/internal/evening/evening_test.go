package evening

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"prebell/api/internal/jobrun"
)

var ist, _ = time.LoadLocation("Asia/Kolkata")

func d(day int) time.Time { return time.Date(2026, 12, day, 0, 0, 0, 0, ist) }

func at(day, hh, mm int) time.Time { return time.Date(2026, 12, day, hh, mm, 0, 0, ist) }

// fakeCal: weekdays are trading days except the listed holidays.
type fakeCal map[string]bool

func (f fakeCal) IsTradingDay(_ context.Context, t time.Time) (bool, error) {
	t = t.In(ist)
	return isWeekday(t) && !f[t.Format("2006-01-02")], nil
}

// fakeStore simulates the database: the runner moves its dates forward like the real jobs would.
type fakeStore struct {
	st       State
	locked   bool
	windows  []time.Time
	stateErr error
}

func (f *fakeStore) State(_ context.Context, _, window time.Time) (State, error) {
	f.windows = append(f.windows, window)
	return f.st, f.stateErr
}

func (f *fakeStore) Lock(context.Context) (func(), bool, error) {
	if f.locked {
		return nil, false, nil
	}
	f.locked = true
	return func() { f.locked = false }, true, nil
}

// fakeRunner records calls. published = last bhavcopy day NSE has out; nav = the NAV date AMFI serves.
type fakeRunner struct {
	store     *fakeStore
	published time.Time
	nav       time.Time
	fail      map[string]bool
	calls     []string
}

func (r *fakeRunner) Run(_ context.Context, job string, env ...string) error {
	r.calls = append(r.calls, strings.TrimSpace(job+" "+strings.Join(env, " ")))
	if r.fail[job] {
		return errors.New("prebelljobs " + job + " exited with code 1: boom")
	}
	switch job {
	case "bhavcopy":
		day, _ := time.ParseInLocation("2006-01-02", strings.TrimPrefix(env[0], "BHAV_DATE="), ist)
		if !day.After(r.published) {
			r.store.st.LastBhav = day
		}
	case "analytics_nightly":
		r.store.st.LastSignal = r.store.st.LastBhav
	case "amfi_nav":
		r.store.st.LastNAV = r.nav
	}
	return nil
}

func chain(st State, holidays ...string) (*Chain, *fakeStore) {
	cal := fakeCal{}
	for _, h := range holidays {
		cal[h] = true
	}
	fs := &fakeStore{st: st}
	return &Chain{Store: fs, Cal: cal, Loc: ist}, fs
}

func TestLatestEveningAndNextWindow(t *testing.T) {
	cases := []struct {
		now        time.Time
		evening    time.Time
		nextWindow time.Time
	}{
		{at(4, 12, 0), d(3), at(4, 19, 30)},  // Fri noon → Thu's evening; tonight next
		{at(4, 19, 30), d(4), at(7, 19, 30)}, // Fri 19:30 → Fri; next is Monday
		{at(5, 10, 0), d(4), at(7, 19, 30)},  // Saturday → Friday
		{at(7, 9, 0), d(4), at(7, 19, 30)},   // Monday morning → still Friday's evening
	}
	for _, c := range cases {
		if got := latestEvening(c.now); !got.Equal(c.evening) {
			t.Errorf("latestEvening(%v) = %v, want %v", c.now, got, c.evening)
		}
		if got := nextWindow(c.now); !got.Equal(c.nextWindow) {
			t.Errorf("nextWindow(%v) = %v, want %v", c.now, got, c.nextWindow)
		}
	}
}

func TestPlanUpToDateBeforeTheWindow(t *testing.T) {
	// Friday noon, Thursday fully loaded: nothing to do; the window counted from is Thursday 19:30.
	c, fs := chain(State{LastBhav: d(3), LastSignal: d(3), LastNAV: d(3)})
	p, err := c.Plan(context.Background(), at(4, 12, 0))
	if err != nil {
		t.Fatal(err)
	}
	if p.Pending() || !p.EODDay.Equal(d(3)) || !fs.windows[0].Equal(at(3, 19, 30)) {
		t.Fatalf("plan %+v windows %v", p, fs.windows)
	}
	due, msg := p.decide(at(4, 12, 0))
	if due || !strings.Contains(msg, "up to date") || !strings.Contains(msg, "2026-12-04 19:30") {
		t.Fatalf("due=%v %q", due, msg)
	}
}

func TestPlanCatchesUpMissedDaysSkippingHolidays(t *testing.T) {
	// Mac off since Monday 30 Nov's load; Wednesday 2 Dec is a holiday; Friday 21:00.
	nov30 := time.Date(2026, 11, 30, 0, 0, 0, 0, ist)
	c, _ := chain(State{LastBhav: nov30, LastSignal: nov30, LastNAV: nov30}, "2026-12-02")
	p, err := c.Plan(context.Background(), at(4, 21, 0))
	if err != nil {
		t.Fatal(err)
	}
	var days []string
	for _, x := range p.Days {
		days = append(days, ymd(x))
	}
	if strings.Join(days, ",") != "2026-12-01,2026-12-03,2026-12-04" || !p.NAV || p.NAVOnce || p.Analytics {
		t.Fatalf("plan days %v %+v", days, p)
	}
	if due, msg := p.decide(at(4, 21, 0)); !due || !strings.Contains(msg, "3 day(s)") {
		t.Fatalf("due=%v %q", due, msg)
	}
}

func TestPlanWeekendAndHolidayNAV(t *testing.T) {
	// Saturday after a complete Friday: nothing.
	c, _ := chain(State{LastBhav: d(4), LastSignal: d(4), LastNAV: d(4)})
	p, _ := c.Plan(context.Background(), at(5, 20, 0))
	if p.Pending() {
		t.Fatalf("weekend plan %+v", p)
	}
	// Friday 25 Dec is an NSE holiday: no prices; AMFI NAV tried once, then left alone.
	c, _ = chain(State{LastBhav: d(24), LastSignal: d(24), LastNAV: d(24)}, "2026-12-25")
	p, _ = c.Plan(context.Background(), at(25, 19, 35))
	if len(p.Days) != 0 || !p.NAV || !p.NAVOnce || !p.EODDay.Equal(d(24)) {
		t.Fatalf("holiday plan %+v", p)
	}
	if due, _ := p.decide(at(25, 19, 35)); !due {
		t.Fatal("first holiday NAV attempt should be due")
	}
	p.State.Attempts, p.State.LastStart = 1, at(25, 19, 35)
	if due, msg := p.decide(at(25, 22, 0)); due || !strings.Contains(msg, "NSE holiday") {
		t.Fatalf("second holiday attempt: due=%v %q", due, msg)
	}
}

func TestDecideRetryRules(t *testing.T) {
	p := Plan{NAVDay: d(4), Window: at(4, 19, 30), Days: []time.Time{d(4)}, EODDay: d(4)}
	now := at(4, 20, 0)
	p.State = State{Attempts: 1, LastStart: at(4, 19, 50)}
	if due, msg := p.decide(now); due || !strings.Contains(msg, "retry after 20:05") {
		t.Fatalf("throttle: due=%v %q", due, msg)
	}
	p.State.LastStart = at(4, 19, 45)
	if due, _ := p.decide(now); !due {
		t.Fatal("15 minutes later it is due again")
	}
	p.State.Failures = MaxFailures
	if due, msg := p.decide(now); due || !strings.Contains(msg, "failed runs") {
		t.Fatalf("failure cap: due=%v %q", due, msg)
	}
	p.State.Failures, p.State.Attempts = 0, MaxAttempts
	if due, msg := p.decide(now); due || !strings.Contains(msg, "gave up") {
		t.Fatalf("attempt cap: due=%v %q", due, msg)
	}
}

func TestRunLoadsDaysInOrderAndWaitsForUnpublished(t *testing.T) {
	// Friday 19:30, last load Monday 30 Nov; NSE has published up to Thursday only.
	nov30 := time.Date(2026, 11, 30, 0, 0, 0, 0, ist)
	c, fs := chain(State{LastBhav: nov30, LastSignal: nov30, LastNAV: d(3)})
	r := &fakeRunner{store: fs, published: d(3), nav: d(3)}
	c.Runner, c.Now = r, func() time.Time { return at(4, 19, 30) }
	rows, detail, err := c.Run(context.Background())
	want := []string{
		"instrument_master",
		"bhavcopy BHAV_DATE=2026-12-01", "index_history", "analytics_nightly",
		"bhavcopy BHAV_DATE=2026-12-02", "index_history", "analytics_nightly",
		"bhavcopy BHAV_DATE=2026-12-03", "index_history", "analytics_nightly",
		"bhavcopy BHAV_DATE=2026-12-04", // not out yet: stop here
		"fii_dii", "price_backfill",
		"amfi_nav", // AMFI still on Thursday: waiting too
	}
	if strings.Join(r.calls, " | ") != strings.Join(want, " | ") {
		t.Fatalf("calls\n got %v\nwant %v", r.calls, want)
	}
	rep := detail.(*Report)
	if rows != 3 || !errors.Is(err, jobrun.ErrSkipped) || len(rep.Waiting) != 2 ||
		!strings.Contains(err.Error(), "NSE bhavcopy for 2026-12-04") || !strings.Contains(err.Error(), "AMFI NAV for 2026-12-04") {
		t.Fatalf("rows %d err %v report %+v", rows, err, rep)
	}
	if fs.locked {
		t.Fatal("lock not released")
	}

	// 15 minutes later both are out: only Friday + the NAV run.
	r.published, r.nav, r.calls = d(4), d(4), nil
	c.Now = func() time.Time { return at(4, 19, 45) }
	if _, _, err := c.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	want = []string{"instrument_master", "bhavcopy BHAV_DATE=2026-12-04", "index_history", "analytics_nightly",
		"fii_dii", "price_backfill", "amfi_nav"}
	if strings.Join(r.calls, " | ") != strings.Join(want, " | ") {
		t.Fatalf("second run calls %v", r.calls)
	}
}

func TestRunStopsOnFailedBhavcopyAndReportsIt(t *testing.T) {
	c, fs := chain(State{LastBhav: d(3), LastSignal: d(3), LastNAV: d(4)})
	r := &fakeRunner{store: fs, published: d(4), nav: d(4), fail: map[string]bool{"bhavcopy": true}}
	c.Runner, c.Now = r, func() time.Time { return at(4, 19, 30) }
	_, detail, err := c.Run(context.Background())
	if err == nil || errors.Is(err, jobrun.ErrSkipped) || !strings.Contains(err.Error(), "bhavcopy failed") {
		t.Fatalf("err %v", err)
	}
	if strings.Join(r.calls, ",") != "instrument_master,bhavcopy BHAV_DATE=2026-12-04" {
		t.Fatalf("calls %v", r.calls)
	}
	if steps := detail.(*Report).Steps; steps[1].Error == "" {
		t.Fatalf("steps %+v", steps)
	}
}

func TestRunAnalyticsOnlyAndLock(t *testing.T) {
	// Prices are in but analytics failed last time: only analytics_nightly runs.
	c, fs := chain(State{LastBhav: d(4), LastSignal: d(3), LastNAV: d(4)})
	r := &fakeRunner{store: fs, published: d(4), nav: d(4)}
	c.Runner, c.Now = r, func() time.Time { return at(4, 20, 0) }
	if _, _, err := c.Run(context.Background()); err != nil || strings.Join(r.calls, ",") != "analytics_nightly" {
		t.Fatalf("err %v calls %v", err, r.calls)
	}
	// Another process holds the lock: skipped, nothing run.
	fs.locked, r.calls = true, nil
	if _, _, err := c.Run(context.Background()); !errors.Is(err, jobrun.ErrSkipped) || len(r.calls) != 0 {
		t.Fatalf("locked: err %v calls %v", err, r.calls)
	}
}

func TestExecRunsJobWithEnvAndWithoutSecrets(t *testing.T) {
	t.Setenv("TELEGRAM_BOT_TOKEN", "secret-token")
	t.Setenv("GEMINI_API_KEY", "secret-key")
	t.Setenv("ANGEL_API_KEY", "kept")
	dir := t.TempDir()
	// Stand-in for `uv run prebelljobs`: writes what it got, fails for the job named "bad".
	x := Exec{Dir: dir, Cmd: []string{"sh", "-c",
		`echo "$1 $BHAV_DATE ${TELEGRAM_BOT_TOKEN:-none} ${GEMINI_API_KEY:-none} $ANGEL_API_KEY" > out.txt; ` +
			`[ "$1" = bad ] && { echo "Traceback" >&2; echo "RuntimeError: no file" >&2; exit 3; }; exit 0`, "sh"}}
	if err := x.Run(context.Background(), "bhavcopy", "BHAV_DATE=2026-12-04"); err != nil {
		t.Fatal(err)
	}
	out, _ := os.ReadFile(dir + "/out.txt")
	if strings.TrimSpace(string(out)) != "bhavcopy 2026-12-04 none none kept" {
		t.Fatalf("child saw %q", out)
	}
	err := x.Run(context.Background(), "bad")
	if err == nil || !strings.Contains(err.Error(), "exited with code 3: RuntimeError: no file") {
		t.Fatalf("err %v", err)
	}
}

func TestExecTimeoutKillsTheProcessGroup(t *testing.T) {
	x := Exec{Dir: t.TempDir(), Cmd: []string{"sh", "-c", "sleep 30 & wait", "sh"}}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	t0 := time.Now()
	err := x.Run(ctx, "slow")
	if err == nil || !errors.Is(err, context.DeadlineExceeded) || time.Since(t0) > 5*time.Second {
		t.Fatalf("err %v after %v", err, time.Since(t0))
	}
}

func TestOffIsNeverDue(t *testing.T) {
	nov30 := time.Date(2026, 11, 30, 0, 0, 0, 0, ist)
	c, fs := chain(State{LastBhav: nov30, LastSignal: nov30, LastNAV: nov30})
	c.Off = true
	if due, err := c.Due(context.Background(), at(4, 20, 0)); due || err != nil || len(fs.windows) != 0 {
		t.Fatalf("off: due=%v err=%v state reads %d", due, err, len(fs.windows))
	}
	c.Off = false
	if due, _ := c.Due(context.Background(), at(4, 20, 0)); !due {
		t.Fatal("on: four days behind should be due")
	}
}
