package newspicks

// DB-backed run of the picks job (local Supabase). Skipped unless PREBELL_PG_TEST is set:
//
//	PREBELL_PG_TEST=postgresql://postgres:postgres@127.0.0.1:54322/postgres go test -run TestPicksDB -v ./internal/newspicks/
//
// It creates its own users / instruments / news (dev-p7*@example.com) and deletes them afterwards. The run
// is restricted to its own news ids and users (OnlyNews / OnlyUsers), so real data is never analysed.

import (
	"context"
	"errors"
	"math/rand"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"prebell/api/internal/impact"
	"prebell/api/internal/jobrun"
)

type fakeAnalyst struct {
	calls int
	out   impact.Analysis
}

func (f *fakeAnalyst) Analyse(_ context.Context, in impact.Input) (impact.Analysis, string, error) {
	f.calls++
	if in.Importance > 3 {
		return impact.Analysis{}, "", errors.New("importance must be capped at 3 (fast model)")
	}
	return f.out, "fake-fast", nil
}

type weekdays struct{}

func (weekdays) IsTradingDay(_ context.Context, t time.Time) (bool, error) {
	return t.Weekday() != time.Saturday && t.Weekday() != time.Sunday, nil
}

func TestPicksDB(t *testing.T) {
	dsn := os.Getenv("PREBELL_PG_TEST")
	if dsn == "" {
		t.Skip("set PREBELL_PG_TEST to run against a local database")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	optIn, optOut, holder, capped := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	users := []uuid.UUID{optIn, optOut, holder, capped}
	tag := optIn.String()[:6]
	var big, small int64
	var newsIDs []int64
	defer func() {
		_, _ = pool.Exec(ctx, `delete from alert_event where user_id = any($1)`, users)
		_, _ = pool.Exec(ctx, `delete from app_user where id = any($1)`, users)
		_, _ = pool.Exec(ctx, `delete from news_pick where instrument_id = any($1)`, []int64{big, small})
		_, _ = pool.Exec(ctx, `delete from news_item where id = any($1)`, newsIDs)
		_, _ = pool.Exec(ctx, `delete from instrument where id = any($1)`, []int64{big, small})
	}()
	for i, u := range users {
		if _, err := pool.Exec(ctx, `insert into app_user (id, email) values ($1, $2)`, u, "dev-p7-"+u.String()[:8]+"@example.com"); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `insert into profile (user_id, telegram_chat_id) values ($1, $2)`, u, -9_000_000_000-rand.Int63n(1e9)-int64(i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `insert into notification_channel (user_id, channel, news_picks) values ($1, 'telegram', false)`, optOut); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `insert into instrument (nse_symbol, name, kind, mcap_bucket, is_nifty500) values ($1, $2, 'stock', 'large', true) returning id`,
		"P7B"+tag, "P7 Big Engineering "+tag+" Limited").Scan(&big); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `insert into instrument (nse_symbol, name, kind, mcap_bucket, is_nifty500) values ($1, $2, 'stock', 'micro', false) returning id`,
		"P7S"+tag, "P7 Tiny Traders "+tag+" Limited").Scan(&small); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into instrument_stat (instrument_id, trade_date, close) values ($1, current_date - 1, 250)`, big); err != nil {
		t.Fatal(err)
	}
	// the stock looks attractive (score 70, signal Buy, price inside the buy zone), so the rule-based
	// call (PickAdvice, the same rule as every news card's What to do) can be a buy
	if _, err := pool.Exec(ctx, `insert into score_daily (instrument_id, score_date, total) values ($1, current_date - 1, 70)`, big); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into signal_daily (instrument_id, signal_date, signal, buy_zone_low, buy_zone_high)
		values ($1, current_date - 1, 'buy', 240, 260)`, big); err != nil {
		t.Fatal(err)
	}
	var acct int64
	if err := pool.QueryRow(ctx, `insert into account (user_id, kind, provider, label) values ($1,'manual','manual','t') returning id`, holder).Scan(&acct); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into holding (user_id, account_id, instrument_id, qty, avg_cost, entry_mode) values ($1,$2,$3,10,100,'quick')`, holder, acct, big); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ { // "capped" already got 5 picks today
		if _, err := pool.Exec(ctx, `insert into alert_event (user_id, kind, severity, dedupe_key, message, status) values ($1, 'news_pick', 'normal', $2, 'x', 'sent')`,
			capped, "p7test:"+uuid.NewString()); err != nil {
			t.Fatal(err)
		}
	}
	addNews := func(title string, inst int64, ev string, imp int) int64 {
		var id int64
		if err := pool.QueryRow(ctx, `insert into news_item (source, url, url_hash, title, published_at, event_type, importance)
			values ('test', 'https://example.com/'||$1, $1, $2, now() - interval '10 minutes', $3, $4) returning id`,
			"p7test-"+uuid.NewString(), title, ev, imp).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `insert into news_company values ($1, $2, 'dictionary')`, id, inst); err != nil {
			t.Fatal(err)
		}
		newsIDs = append(newsIDs, id)
		return id
	}
	n1 := addNews("P7 Big Engineering bags ₹2,000 crore order", big, "order_win", 4)
	n2 := addNews("P7 Big Engineering second story", big, "order_win", 3)
	n3 := addNews("P7 Tiny Traders results", small, "results", 4)

	ist, _ := time.LoadLocation("Asia/Kolkata")
	cfg := Config{DailyCap: 1000, PerRun: 5, PerUserDaily: 5, MaxAge: 18 * time.Hour}

	// AI off: only the pre-filter runs; eligible stories stay unchecked for later.
	r := &Runner{Pool: pool, Cal: weekdays{}, Loc: ist, Cfg: cfg, OnlyNews: newsIDs, OnlyUsers: users}
	st, err := r.Run(ctx)
	if !errors.Is(err, jobrun.ErrSkipped) || st.Eligible != 2 || st.Ineligible != 1 {
		t.Fatalf("no-AI run %+v %v", st, err)
	}
	state := func(id int64) string {
		var s *string
		_ = pool.QueryRow(ctx, `select pick_state from news_item where id = $1`, id).Scan(&s)
		if s == nil {
			return ""
		}
		return *s
	}
	if state(n3) != "ineligible" || state(n1) != "" {
		t.Fatalf("states %q %q", state(n3), state(n1))
	}

	fa := &fakeAnalyst{out: impact.Analysis{Summary: "Order worth 6% of revenue", Importance: 3, EventType: "order_win", Sentiment: "positive",
		Direction: "positive", Size: "medium", Horizon: "today", Confidence: "high", Why: []string{"₹2,000 cr vs ₹33,000 cr revenue"}, ActionHint: "review"}}
	r.Analyst = fa
	st, err = r.Run(ctx)
	if err != nil || st.Picks != 1 || fa.calls != 1 || st.Deferred != 1 {
		t.Fatalf("AI run %+v calls %d err %v", st, fa.calls, err)
	}
	var sugg string
	var price float64
	if err := pool.QueryRow(ctx, `select suggestion, price_at_pick::float8 from news_pick where instrument_id = $1`, big).Scan(&sugg, &price); err != nil || sugg != "buy" || price != 250 {
		t.Fatalf("pick %s %v %v", sugg, price, err)
	}
	got := map[uuid.UUID]int{}
	rows, _ := pool.Query(ctx, `select user_id from alert_event where kind = 'news_pick' and instrument_id = $1`, big)
	for rows.Next() {
		var u uuid.UUID
		_ = rows.Scan(&u)
		got[u]++
	}
	rows.Close()
	if len(got) != 1 || got[optIn] != 1 {
		t.Fatalf("alerts %v (only the opted-in non-holder under the cap)", got)
	}
	var pl []byte
	if err := pool.QueryRow(ctx, `select payload from alert_event where kind = 'news_pick' and instrument_id = $1`, big).Scan(&pl); err != nil ||
		!strings.Contains(string(pl), "👉 <b>What to do:</b> 🟢 <b>CONSIDER BUYING</b>") || !strings.Contains(string(pl), "Good time to buy: Yes, looks attractive") ||
		strings.Contains(string(pl), "📌 Pick") {
		t.Fatalf("pick payload %s %v", pl, err)
	}
	if state(n1) != "ai_picked" || state(n2) != "" {
		t.Fatalf("states %q %q", state(n1), state(n2))
	}
	// next tick: the second story on the same stock is a duplicate; no AI, no new alert
	st, err = r.Run(ctx)
	if err != nil || fa.calls != 1 || state(n2) != "duplicate" || st.Alerts != 0 {
		t.Fatalf("second run %+v %v state %q", st, err, state(n2))
	}
}
