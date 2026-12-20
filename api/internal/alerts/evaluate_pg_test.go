package alerts

// DB-backed tests for the evaluators and the engine routing (real Postgres, fake sender).
//   PREBELL_PG_TEST=postgresql://postgres:postgres@127.0.0.1:54322/postgres go test -run PG -v ./internal/alerts/
// Uses dev-p3@example.com (holds INFY/ITC/TCS + a fund, stars HDFCBANK/RELIANCE/INFY) and cleans up.
// Evaluators run with Evaluator.Only and the engine with Engine.Only = dev-p3, so no other user's rules,
// events or queue are read or changed (TestEngineRoutingPG asserts another user's queued alerts stay queued).

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"prebell/api/internal/db"
	"prebell/api/internal/telegram"
)

type fakeSender struct {
	mu   sync.Mutex
	sent []telegram.OutMessage
}

func (f *fakeSender) SendLong(_ context.Context, m telegram.OutMessage) ([]telegram.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, m)
	return []telegram.Message{{MessageID: int64(len(f.sent))}}, nil
}

func pgSetup(t *testing.T) (context.Context, *pgxpool.Pool, *db.Queries, uuid.UUID) {
	dsn := os.Getenv("PREBELL_PG_TEST")
	if dsn == "" {
		t.Skip("PREBELL_PG_TEST not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var uid uuid.UUID
	if err := pool.QueryRow(ctx, `select id from app_user where email = 'dev-p3@example.com'`).Scan(&uid); err != nil {
		t.Skip("dev-p3@example.com missing")
	}
	var linked bool
	_ = pool.QueryRow(ctx, `select telegram_chat_id is not null from profile where user_id = $1`, uid).Scan(&linked)
	if linked {
		t.Skipf("%s has a linked Telegram chat: this test links a throw-away chat and unlinks at the end, so it only runs on an unlinked test account", "dev-p3@example.com")
	}
	return ctx, pool, db.New(pool), uid
}

func TestEvaluatorsPG(t *testing.T) {
	ctx, pool, q, uid := pgSetup(t)
	ForgetEnsured()
	clean := func() {
		_, _ = pool.Exec(ctx, `delete from alert_event where user_id = $1`, uid)
		_, _ = pool.Exec(ctx, `delete from alert_rule where user_id = $1 and instrument_id is not null`, uid)
	}
	clean()
	t.Cleanup(clean)
	var infy, itc int64
	_ = pool.QueryRow(ctx, `select id from instrument where nse_symbol = 'INFY'`).Scan(&infy)
	_ = pool.QueryRow(ctx, `select id from instrument where nse_symbol = 'ITC'`).Scan(&itc)
	var infyChg, itcClose float64
	var td time.Time
	_ = pool.QueryRow(ctx, `select change_pct::float8, trade_date from instrument_stat where instrument_id = $1`, infy).Scan(&infyChg, &td)
	_ = pool.QueryRow(ctx, `select close::float8 from instrument_stat where instrument_id = $1`, itc).Scan(&itcClose)
	t.Logf("INFY EOD change %.3f%% on %s; ITC close %.2f", infyChg, td.Format("2006-01-02"), itcClose)

	// Override INFY's move rule to 2% normal / 2.5% critical → levels 2, 2.5, 5.
	if _, err := q.CreateRule(ctx, db.CreateRuleParams{UserID: uid, Kind: KindPriceMove, InstrumentID: &infy,
		Params: []byte(`{"normal":2,"critical":2.5}`), Severity: "normal"}); err != nil {
		t.Fatal(err)
	}
	// Custom one-shot target: ITC below (close + 1).
	tgt := itcClose + 1
	tr, err := q.CreateRule(ctx, db.CreateRuleParams{UserID: uid, Kind: KindTargetPrice, InstrumentID: &itc,
		Params: mustJSON(map[string]any{"price": tgt, "direction": "below"}), Severity: "critical"})
	if err != nil {
		t.Fatal(err)
	}
	loc, _ := time.LoadLocation("Asia/Kolkata")
	ev := &Evaluator{Q: q, Loc: loc, Only: []uuid.UUID{uid}}
	now := time.Date(td.Year(), td.Month(), td.Day(), 19, 35, 0, 0, loc)
	n, st, err := ev.Prices(ctx, now, "eod")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("eod run 1: inserted %d %+v", n, st.ByKind)
	rows, _ := q.RecentEvents(ctx, db.RecentEventsParams{UserID: uid, Lim: 50})
	var keys []string
	for _, r := range rows {
		keys = append(keys, r.Kind+"/"+r.Severity+" "+r.Message[:strings.IndexByte(r.Message+"\n", '\n')])
	}
	t.Logf("events: %v", keys)
	var moveKey string
	_ = pool.QueryRow(ctx, `select dedupe_key from alert_event where user_id = $1 and kind = 'price_move' and instrument_id = $2`, uid, infy).Scan(&moveKey)
	if infyChg >= 2.5 && !strings.HasSuffix(moveKey, ":2.5") {
		t.Fatalf("INFY move key = %q (change %.2f)", moveKey, infyChg)
	}
	var sev string
	_ = pool.QueryRow(ctx, `select severity from alert_event where dedupe_key = $1 and user_id = $2`, moveKey, uid).Scan(&sev)
	if infyChg >= 2.5 && sev != "critical" {
		t.Fatalf("INFY severity %s", sev)
	}
	var tcount int
	_ = pool.QueryRow(ctx, `select count(*) from alert_event where user_id = $1 and kind = 'target_price' and instrument_id = $2`, uid, itc).Scan(&tcount)
	if tcount != 1 {
		t.Fatalf("ITC target events = %d", tcount)
	}
	var active bool
	_ = pool.QueryRow(ctx, `select active from alert_rule where id = $1`, tr.ID).Scan(&active)
	if active {
		t.Fatal("one-shot target rule still active")
	}
	// re-run: dedupe → nothing new
	n2, _, err := ev.Prices(ctx, now, "eod")
	if err != nil || n2 != 0 {
		t.Fatalf("eod run 2 inserted %d (%v)", n2, err)
	}
	// metals + NAV + portfolio run cleanly on real data (thresholds may or may not be crossed)
	for name, f := range map[string]func(context.Context, time.Time) (int, *EvalStats, error){"metals": ev.Metals, "nav": ev.NavDrops, "portfolio": ev.Portfolio} {
		n, st, err := f(ctx, now)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		t.Logf("%s: inserted %d users %d", name, n, st.Users)
	}
}

func TestEngineRoutingPG(t *testing.T) {
	ctx, pool, q, uid := pgSetup(t)
	ForgetEnsured()
	if err := EnsureDefaults(ctx, q, uid); err != nil {
		t.Fatal(err)
	}
	chat := int64(7_100_000_001)
	_, _ = pool.Exec(ctx, `update profile set telegram_chat_id = $2 where user_id = $1`, uid, chat)
	clean := func() {
		_, _ = pool.Exec(ctx, `delete from alert_event where user_id = $1 and dedupe_key like 'p3eng:%'`, uid)
		_, _ = pool.Exec(ctx, `update profile set telegram_chat_id = null where user_id = $1`, uid)
		_, _ = pool.Exec(ctx, `update notification_channel set daily_cap = 20, muted_until = null where user_id = $1 and channel = 'telegram'`, uid)
		_, _ = pool.Exec(ctx, `delete from message_log where chat_id = $1`, chat)
	}
	t.Cleanup(clean)
	_, _ = pool.Exec(ctx, `delete from alert_event where user_id = $1`, uid)
	loc, _ := time.LoadLocation("Asia/Kolkata")

	// Another user's queue must never be touched: a throwaway user (deleted afterwards, cascade) with a
	// due critical alert and one old enough to be expired. Both must still be queued at the end.
	other := uuid.New()
	if _, err := pool.Exec(ctx, `insert into app_user (id, email) values ($1, $2)`, other, "dev-p3-other-"+other.String()[:8]+"@example.com"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `delete from app_user where id = $1`, other) })
	for _, key := range []string{"p3eng:other-due", "p3eng:other-old"} {
		if _, err := Enqueue(ctx, q, Event{UserID: other, Kind: KindPriceMove, Severity: "critical", DedupeKey: key, Message: key}); err != nil {
			t.Fatal(err)
		}
	}
	_, _ = pool.Exec(ctx, `update alert_event set created_at = now() - interval '3 days' where user_id = $1 and dedupe_key = 'p3eng:other-old'`, other)
	t.Cleanup(func() {
		for _, key := range []string{"p3eng:other-due", "p3eng:other-old"} {
			var s string
			_ = pool.QueryRow(ctx, `select status from alert_event where user_id = $1 and dedupe_key = $2`, other, key).Scan(&s)
			if s != "queued" {
				t.Errorf("another user's alert %s was touched by the engine: status %q", key, s)
			}
		}
	})

	fs := &fakeSender{}
	only := []uuid.UUID{uid}
	eng := &Engine{Q: q, Cfg: telegram.Config{}, Sender: fs, Loc: loc, Limiter: &Limiter{}, Only: only}
	status := func(key string) (s, reason string) {
		var r *string
		_ = pool.QueryRow(ctx, `select status, status_reason from alert_event where user_id = $1 and dedupe_key = $2`, uid, key).Scan(&s, &r)
		if r != nil {
			reason = *r
		}
		return
	}
	put := func(key, sev string) {
		if _, err := Enqueue(ctx, q, Event{UserID: uid, Kind: KindPriceMove, Severity: sev, DedupeKey: key, Message: key}); err != nil {
			t.Fatal(err)
		}
	}
	// quiet hours (23:15 IST): normal held until 07:30, critical sent
	// yesterday 23:15 → today 07:35, so the rows (created now) are never older than 24 h in engine time
	night := time.Now().In(loc).AddDate(0, 0, -1)
	night = time.Date(night.Year(), night.Month(), night.Day(), 23, 15, 0, 0, loc)
	put("p3eng:normal-night", "normal")
	put("p3eng:critical-night", "critical")
	put("p3eng:digest", "digest")
	if _, _, err := eng.Run(ctx, night); err != nil {
		t.Fatal(err)
	}
	if s, r := status("p3eng:normal-night"); s != "queued" || r != "quiet_hours" {
		t.Fatalf("normal at night: %s/%s", s, r)
	}
	var nb time.Time
	_ = pool.QueryRow(ctx, `select not_before from alert_event where user_id = $1 and dedupe_key = 'p3eng:normal-night'`, uid).Scan(&nb)
	if h, m := nb.In(loc).Hour(), nb.In(loc).Minute(); h != 7 || m != 30 {
		t.Fatalf("not_before = %v", nb.In(loc))
	}
	if s, _ := status("p3eng:critical-night"); s != "sent" {
		t.Fatalf("critical at night: %s", s)
	}
	if s, r := status("p3eng:digest"); s != "digested" || r != "digest" {
		t.Fatalf("digest: %s/%s", s, r)
	}
	// next morning 07:35 the held alert goes out
	if _, _, err := eng.Run(ctx, night.Add(8*time.Hour+20*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if s, _ := status("p3eng:normal-night"); s != "sent" {
		t.Fatalf("held alert after quiet hours: %s", s)
	}
	// daily cap: cap 2 at noon → 2 already sent today (by sent_at = real now) … use cap 0 to be date-safe
	_, _ = pool.Exec(ctx, `update notification_channel set daily_cap = 0 where user_id = $1 and channel = 'telegram'`, uid)
	put("p3eng:over-cap", "normal")
	put("p3eng:critical-over-cap", "critical")
	noon := time.Now().In(loc)
	noon = time.Date(noon.Year(), noon.Month(), noon.Day(), 12, 0, 0, 0, loc)
	if _, _, err := eng.Run(ctx, noon); err != nil {
		t.Fatal(err)
	}
	if s, r := status("p3eng:over-cap"); s != "digested" || r != "daily_cap" {
		t.Fatalf("over cap: %s/%s", s, r)
	}
	if s, _ := status("p3eng:critical-over-cap"); s != "sent" {
		t.Fatalf("critical over cap: %s", s)
	}
	// no sender → job skipped, row stays queued
	put("p3eng:no-token", "critical")
	_, _, err := (&Engine{Q: q, Loc: loc, Only: only}).Run(ctx, noon)
	if err == nil || !strings.Contains(err.Error(), "skipped") {
		t.Fatalf("no sender: %v", err)
	}
	if s, _ := status("p3eng:no-token"); s != "queued" {
		t.Fatalf("no token: %s", s)
	}
	t.Logf("sent %d messages; first: %q", len(fs.sent), fs.sent[0].Text)
}
