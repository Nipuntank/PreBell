package portfoliodb

// DB integration test for corporate actions. Runs only with PORTFOLIO_DB_TEST=1 against the local
// Supabase Postgres; everything happens inside one transaction that is always rolled back.

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"prebell/api/internal/db"
)

func TestApplyCorporateActionsDB(t *testing.T) {
	if os.Getenv("PORTFOLIO_DB_TEST") != "1" {
		t.Skip("set PORTFOLIO_DB_TEST=1 to run against the local database")
	}
	ctx := context.Background()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		url = "postgresql://postgres:postgres@127.0.0.1:54322/postgres"
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Skip("no database: ", err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx) // never keep anything

	q := db.New(tx)
	var user uuid.UUID
	if err := tx.QueryRow(ctx, `select id from auth.users order by created_at limit 1`).Scan(&user); err != nil {
		t.Skip("no auth user to attach test rows to")
	}
	var instr int64
	if err := tx.QueryRow(ctx, `insert into instrument (isin, nse_symbol, name, kind) values ('INE000T99999','P2CATEST','P2 CA Test Ltd','stock') returning id`).Scan(&instr); err != nil {
		t.Fatal(err)
	}
	acc, err := q.CreateAccount(ctx, db.CreateAccountParams{UserID: user, Kind: "manual", Provider: "test", Label: "ca-test"})
	if err != nil {
		t.Fatal(err)
	}
	acc2, err := q.CreateAccount(ctx, db.CreateAccountParams{UserID: user, Kind: "manual", Provider: "test", Label: "ca-test-2"})
	if err != nil {
		t.Fatal(err)
	}
	today := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	exDate := time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC)
	dec := decimal.RequireFromString

	// snapshot holding stated before the ex-date
	snap, err := q.InsertHolding(ctx, db.InsertHoldingParams{UserID: user, AccountID: acc.ID, InstrumentID: &instr,
		Qty: dec("10"), AvgCost: dec("1000"), EntryMode: "quick", AsOf: Date(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC))})
	if err != nil {
		t.Fatal(err)
	}
	// transaction-backed position bought before the ex-date
	price, amount := dec("1000"), dec("10000")
	if _, err := q.InsertTxn(ctx, db.InsertTxnParams{UserID: user, AccountID: acc2.ID, InstrumentID: &instr, TxnDate: Date(time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)),
		Kind: "buy", Qty: dec("10"), Price: decimal.NullDecimal{Decimal: price, Valid: true}, Amount: decimal.NullDecimal{Decimal: amount, Valid: true}, Source: "manual"}); err != nil {
		t.Fatal(err)
	}
	if _, err := RecomputePosition(ctx, q, user, Pos{AccountID: acc2.ID, InstrumentID: &instr}, today); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `insert into corporate_action (instrument_id, kind, ex_date, ratio_from, ratio_to) values ($1,'split',$2,1,5)`, instr, exDate); err != nil {
		t.Fatal(err)
	}

	n, err := ApplyCorporateActions(ctx, tx, q, today)
	if err != nil || n < 1 {
		t.Fatalf("applied %d, err %v", n, err)
	}
	h, _ := q.GetHolding(ctx, db.GetHoldingParams{ID: snap.ID, UserID: user})
	if !h.Qty.Equal(dec("50")) || !h.AvgCost.Equal(dec("200")) || !FromDate(h.AsOf).Equal(exDate) {
		t.Fatalf("snapshot after split: qty %s avg %s asOf %v", h.Qty, h.AvgCost, h.AsOf.Time)
	}
	h2, _ := q.GetHoldingByPos(ctx, db.GetHoldingByPosParams{UserID: user, AccountID: acc2.ID, InstrumentID: &instr})
	if !h2.Qty.Equal(dec("50")) || !h2.AvgCost.Equal(dec("200")) {
		t.Fatalf("txn position after split: qty %s avg %s", h2.Qty, h2.AvgCost)
	}
	// once only
	var applied bool
	_ = tx.QueryRow(ctx, `select applied_at is not null from corporate_action where instrument_id=$1`, instr).Scan(&applied)
	if !applied {
		t.Fatal("applied_at not set")
	}
	if _, err := ApplyCorporateActions(ctx, tx, q, today); err != nil {
		t.Fatal(err)
	}
	h, _ = q.GetHolding(ctx, db.GetHoldingParams{ID: snap.ID, UserID: user})
	if !h.Qty.Equal(dec("50")) {
		t.Fatalf("second run must not re-apply: qty %s", h.Qty)
	}
}
