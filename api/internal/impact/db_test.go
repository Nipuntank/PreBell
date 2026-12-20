package impact

// DB-backed fan-out test (local Supabase). Skipped unless PREBELL_PG_TEST is set:
//
//	PREBELL_PG_TEST=postgresql://postgres:postgres@127.0.0.1:54322/postgres go test -run TestFanOutDB ./internal/impact/
//
// It creates its own users / instrument / news item and deletes them afterwards.

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestFanOutDB(t *testing.T) {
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

	holder, starrer, other := uuid.New(), uuid.New(), uuid.New()
	tag := holder.String()[:8]
	var instr, newsID int64
	cleanup := func() {
		_, _ = pool.Exec(ctx, `delete from alert_event where user_id = any($1)`, []uuid.UUID{holder, starrer, other})
		_, _ = pool.Exec(ctx, `delete from brief_item where user_id = any($1)`, []uuid.UUID{holder, starrer, other})
		_, _ = pool.Exec(ctx, `delete from app_user where id = any($1)`, []uuid.UUID{holder, starrer, other})
		_, _ = pool.Exec(ctx, `delete from news_item where id = $1`, newsID)
		_, _ = pool.Exec(ctx, `delete from instrument where id = $1`, instr)
	}
	defer cleanup()
	for _, u := range []uuid.UUID{holder, starrer, other} {
		if _, err := pool.Exec(ctx, `insert into app_user (id, email) values ($1, $2)`, u, "p4test-"+u.String()[:8]+"@example.com"); err != nil {
			t.Fatal(err)
		}
	}
	if err := pool.QueryRow(ctx, `insert into instrument (nse_symbol, name, kind) values ($1, $2, 'stock') returning id`,
		"P4T"+tag[:5], "P4 Test Widgets "+tag+" Limited").Scan(&instr); err != nil {
		t.Fatal(err)
	}
	var acct int64
	if err := pool.QueryRow(ctx, `insert into account (user_id, kind, provider, label) values ($1,'manual','manual','t') returning id`, holder).Scan(&acct); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into holding (user_id, account_id, instrument_id, qty, avg_cost, entry_mode)
		values ($1,$2,$3,10,100,'quick')`, holder, acct, instr); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into star (user_id, instrument_id) values ($1,$2)`, starrer, instr); err != nil {
		t.Fatal(err)
	}
	// "other" holds nothing relevant: it must get no alert.
	published := time.Now().Add(-10 * time.Minute)
	if err := pool.QueryRow(ctx, `insert into news_item (source, url, url_hash, title, published_at, event_type, importance)
		values ('test', 'https://example.com/'||$1, $1, 'P4 Test Widgets bags Rs 900 crore order', $2, 'order_win', 3) returning id`,
		"p4test-"+tag, published).Scan(&newsID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into news_company values ($1,$2,'dictionary')`, newsID, instr); err != nil {
		t.Fatal(err)
	}

	fa := &fakeAnalyst{}
	pr := &Processor{Pool: pool, Cal: fakeCal{}, Loc: ist, Analyst: fa, OnlyNews: []int64{newsID}}
	st, err := pr.Run(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if st.Analysed != 1 || st.Alerts != 2 || fa.calls != 1 {
		t.Fatalf("stats %+v calls %d", st, fa.calls)
	}
	sev := map[uuid.UUID]string{}
	rows, _ := pool.Query(ctx, `select user_id, severity from alert_event where dedupe_key = $1`, "news:p4test-"+tag)
	for rows.Next() {
		var u uuid.UUID
		var s string
		_ = rows.Scan(&u, &s)
		sev[u] = s
	}
	rows.Close()
	if len(sev) != 2 || sev[holder] != "critical" || sev[starrer] != "normal" {
		t.Fatalf("fan-out %v (holder critical, starrer normal, other none)", sev)
	}
	// per-recipient advice: the holder is asked "buy more", the starrer "buy"
	for u, q := range map[uuid.UUID]string{holder: "Good time to buy more: ", starrer: "Good time to buy: "} {
		var lines []string
		if err := pool.QueryRow(ctx, `select array(select jsonb_array_elements_text(payload->'lines')) from alert_event where dedupe_key = $1 and user_id = $2`,
			"news:p4test-"+tag, u).Scan(&lines); err != nil {
			t.Fatal(err)
		}
		has := func(p string) bool {
			for _, l := range lines {
				if strings.HasPrefix(l, p) {
					return true
				}
			}
			return false
		}
		if !has("What to do: ") || !has(q) {
			t.Errorf("advice lines for %v: %q", u, lines)
		}
	}
	var impacts int
	_ = pool.QueryRow(ctx, `select count(*) from news_impact where news_id = $1`, newsID).Scan(&impacts)
	if impacts != 1 {
		t.Fatalf("impacts %d (one per news × company, shared)", impacts)
	}
	// idempotent: re-processing creates nothing new
	_, _ = pool.Exec(ctx, `update news_item set processed_at = null where id = $1`, newsID)
	st, err = pr.Run(ctx, 10)
	if err != nil || st.Alerts != 0 || fa.calls != 1 {
		t.Fatalf("second run %+v calls %d err %v", st, fa.calls, err)
	}

	// no AI: code-only alert, no impact row
	_, _ = pool.Exec(ctx, `delete from alert_event where dedupe_key = $1`, "news:p4test-"+tag)
	_, _ = pool.Exec(ctx, `delete from news_impact where news_id = $1`, newsID)
	_, _ = pool.Exec(ctx, `update news_item set processed_at = null where id = $1`, newsID)
	pr.Analyst = nil
	st, err = pr.Run(ctx, 10)
	if err != nil || st.NoAI != 1 || st.Alerts != 2 {
		t.Fatalf("no-ai run %+v %v", st, err)
	}
	_ = pool.QueryRow(ctx, `select count(*) from news_impact where news_id = $1`, newsID).Scan(&impacts)
	var state string
	_ = pool.QueryRow(ctx, `select impact_state from news_item where id = $1`, newsID).Scan(&state)
	if impacts != 0 || state != "no_ai" {
		t.Fatalf("no-ai: impacts %d state %s", impacts, state)
	}
}
