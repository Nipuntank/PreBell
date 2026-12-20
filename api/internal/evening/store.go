package evening

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PGStore reads State from the database and holds a session advisory lock during a run.
type PGStore struct {
	Pool *pgxpool.Pool
	Loc  *time.Location
}

// lockKey is the pg_advisory_lock key of the chain (any constant unique to this lock).
const lockKey int64 = 0x5072_6542_656c_6c45 // "PreBellE"

// The NAV date is the oldest latest_nav_date among the tracked (held / starred) schemes that published in
// the last week, so one late fund keeps the chain retrying while a wound-up one cannot block it. Without
// tracked schemes it falls back to the newest NAV date of all schemes.
const stateSQL = `
select (select max(trade_date) from price_daily where source = 'nse_bhavcopy'),
       (select max(signal_date) from signal_daily),
       coalesce((select min(m.latest_nav_date) from mf_scheme m
                 where m.is_active and m.latest_nav_date >= $1::date - 7
                   and m.scheme_code in (select scheme_code from tracked_scheme)),
                (select max(latest_nav_date) from mf_scheme)),
       (select count(*) from job_run where job_name = $3 and started_at >= $2),
       (select count(*) from job_run where job_name = $3 and started_at >= $2 and status = 'failed'),
       (select max(started_at) from job_run where job_name = $3)`

func (s PGStore) State(ctx context.Context, today, window time.Time) (State, error) {
	var bhav, sig, nav pgtype.Date
	var last pgtype.Timestamptz
	var st State
	err := s.Pool.QueryRow(ctx, stateSQL, today.Format("2006-01-02"), window, JobName).
		Scan(&bhav, &sig, &nav, &st.Attempts, &st.Failures, &last)
	if err != nil {
		return st, fmt.Errorf("evening state: %w", err)
	}
	st.LastBhav, st.LastSignal, st.LastNAV = s.date(bhav), s.date(sig), s.date(nav)
	if last.Valid {
		st.LastStart = last.Time.In(s.Loc)
	}
	return st, nil
}

func (s PGStore) date(d pgtype.Date) time.Time {
	if !d.Valid {
		return time.Time{}
	}
	y, m, dd := d.Time.Date()
	return time.Date(y, m, dd, 0, 0, 0, 0, s.Loc)
}

func (s PGStore) Lock(ctx context.Context) (func(), bool, error) {
	conn, err := s.Pool.Acquire(ctx)
	if err != nil {
		return nil, false, err
	}
	var ok bool
	if err := conn.QueryRow(ctx, `select pg_try_advisory_lock($1)`, lockKey).Scan(&ok); err != nil || !ok {
		conn.Release()
		return nil, false, err
	}
	return func() {
		_, _ = conn.Exec(context.WithoutCancel(ctx), `select pg_advisory_unlock($1)`, lockKey)
		conn.Release()
	}, true, nil
}

// Exec runs `uv run --quiet prebelljobs <job>` in the jobs/ directory, the way importrun.Local runs the
// import parser. The child gets the API's environment minus the secrets it has no use for; a timeout kills
// the whole process group (uv and its Python child).
type Exec struct {
	Dir string   // jobs/ directory (importrun.JobsDir())
	Cmd []string // default: uv run --quiet prebelljobs
}

// secretEnv are the API's own secrets: never handed to a Python job. (ANGEL_API_KEY stays: instrument_master
// maps Angel One tokens with it.)
var secretEnv = []string{
	"TELEGRAM_", "TOKEN_ENC_KEY=", "SECRET_KEY=", "JWE_KEY=", "SMTP_PASS=", "GEMINI_API_KEY=", "ANTHROPIC_API_KEY=",
	"OPENAI_API_KEY=", "ANGEL_PIN=", "ANGEL_TOTP_SECRET=", "ANGEL_CLIENT_CODE=", "CAS_PASSWORD=", "IMPORT_GITHUB_TOKEN=",
}

func childEnv(extra []string) []string {
	env := make([]string, 0, len(os.Environ())+len(extra))
	for _, e := range os.Environ() {
		drop := false
		for _, p := range secretEnv {
			if strings.HasPrefix(e, p) {
				drop = true
				break
			}
		}
		if !drop {
			env = append(env, e)
		}
	}
	return append(env, extra...)
}

func (x Exec) Run(ctx context.Context, job string, env ...string) error {
	argv := x.Cmd
	if len(argv) == 0 {
		argv = []string{"uv", "run", "--quiet", "prebelljobs"}
	}
	cmd := exec.CommandContext(ctx, argv[0], append(append([]string{}, argv[1:]...), job)...)
	cmd.Dir = x.Dir
	cmd.Env = childEnv(env)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 10 * time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &tail{buf: &stderr, max: 2048}
	err := cmd.Run()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return fmt.Errorf("prebelljobs %s: %w", job, ctx.Err())
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return fmt.Errorf("prebelljobs %s exited with code %d: %s", job, ee.ExitCode(), lastLine(stderr.String()))
	}
	return fmt.Errorf("prebelljobs %s: %w", job, err)
}

// lastLine is the last non-empty line of the child's stderr (the exception, for job_run.error).
func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			if len(l) > 300 {
				l = l[:300] + "…"
			}
			return l
		}
	}
	return "no output"
}

// tail keeps only the last max bytes written (as in importrun).
type tail struct {
	buf *bytes.Buffer
	max int
}

func (t *tail) Write(p []byte) (int, error) {
	t.buf.Write(p)
	if t.buf.Len() > t.max {
		b := append([]byte(nil), t.buf.Bytes()[t.buf.Len()-t.max:]...)
		t.buf.Reset()
		t.buf.Write(b)
	}
	return len(p), nil
}
