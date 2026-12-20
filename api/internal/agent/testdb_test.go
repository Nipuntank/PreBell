package agent

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// testTx opens a transaction on the local Supabase Postgres that is always rolled back.
// Skips when the database is not reachable (CI without DB).
func testTx(t *testing.T) pgx.Tx {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		url = "postgresql://postgres:postgres@127.0.0.1:54322/postgres"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Skip("no local database: ", err)
	}
	var ok bool
	if err := conn.QueryRow(ctx, `select to_regclass('public.valuation_daily') is not null`).Scan(&ok); err != nil || !ok {
		conn.Close(context.Background())
		t.Skip("phase 5 migration not applied")
	}
	tx, err := conn.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = tx.Rollback(context.Background())
		conn.Close(context.Background())
	})
	return tx
}

type fixture struct {
	A, B       uuid.UUID
	X, Y       int64 // instruments TESTX (A holds, B stars), TESTY (A stars)
	newsID     int64
	signalDate time.Time
	accountA   int64
}

// seed creates two users and a small market in the transaction.
func seed(t *testing.T, tx pgx.Tx) fixture {
	t.Helper()
	ctx := context.Background()
	var f fixture
	f.A, f.B = uuid.New(), uuid.New()
	for i, u := range []uuid.UUID{f.A, f.B} {
		if _, err := tx.Exec(ctx, `insert into app_user (id, email) values ($1, $2)`, u, []string{"p5-test-a@example.com", "p5-test-b@example.com"}[i]); err != nil {
			t.Fatal(err)
		}
	}
	mk := func(sym, name string) int64 {
		var id int64
		if err := tx.QueryRow(ctx, `insert into instrument (nse_symbol, name, kind, sector, is_nifty500) values ($1, $2, 'stock', 'Test Sector', true) returning id`, sym, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	f.X, f.Y = mk("P5TESTX", "Phase Five Testx Limited"), mk("P5TESTY", "Phase Five Testy Limited")
	day := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	prev := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
	for _, id := range []int64{f.X, f.Y} {
		if _, err := tx.Exec(ctx, `insert into price_daily (instrument_id, trade_date, open, high, low, close, prev_close, volume) values
			($1, $2, 100, 102, 98, 100, 95, 1000), ($1, $3, 104, 106, 103, 105, 100, 2000)`, id, prev, day); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `insert into instrument_stat (instrument_id, trade_date, close, prev_close, change_pct, high_52w, low_52w)
			values ($1, $2, 105, 100, 5, 120, 80)`, id, day); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.QueryRow(ctx, `insert into account (user_id, kind, provider, label) values ($1, 'manual', 'test', 'p5') returning id`, f.A).Scan(&f.accountA); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `insert into holding (user_id, account_id, instrument_id, qty, avg_cost, entry_mode) values ($1, $2, $3, 10, 90, 'quick')`, f.A, f.accountA, f.X); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `insert into star (user_id, instrument_id, target_price, note) values ($1, $2, 130, 'b note'), ($3, $4, null, 'a note')`, f.B, f.X, f.A, f.Y); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `insert into news_item (source, url, url_hash, title, published_at) values ('test', 'https://example.com/p5', 'p5testhash', 'Testx wins order', now() - interval '1 day') returning id`).Scan(&f.newsID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `insert into news_company (news_id, instrument_id, match_method) values ($1, $2, 'dictionary')`, f.newsID, f.X); err != nil {
		t.Fatal(err)
	}
	f.signalDate = day
	if _, err := tx.Exec(ctx, `insert into signal_daily (instrument_id, signal_date, signal, buy_zone_low, buy_zone_high, reasons, prev_signal, score_total, price)
		values ($1, $2, 'accumulate', 98, 104, $3, 'wait', 66.5, 105)`, f.X, day,
		`{"lines":["Quality in top 20% of sector","Price near support","Valuation fair"],"main_risk":"Order book concentration","composite":66.5,
		  "factors":{"fundamentals":72,"valuation":55,"technicals":60,"news":null,"performance":58},"red_flags":[],"data_gaps":["no news analysis"]}`); err != nil {
		t.Fatal(err)
	}
	return f
}
