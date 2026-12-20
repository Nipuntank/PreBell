package portfolio

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"prebell/api/internal/auth"
	"prebell/api/internal/config"
	"prebell/api/internal/db"
	"prebell/api/internal/modules"
)

// Deleting portfolio rows: an account goes with all its holdings, transactions and lots in one go; holdings,
// transactions and manual assets delete individually; another user's ids are 404 and leave the rows alone.
// Runs against the local database (skips without it); throwaway users are deleted afterwards (cascade).
func TestDeleteAccountCascadeAndIsolation(t *testing.T) {
	pool, s := testServer(t)
	ctx := context.Background()
	owner, other := testUser(t, pool, "p2-del-owner"), testUser(t, pool, "p2-del-other")

	var instr int64
	if err := pool.QueryRow(ctx, `select id from instrument where kind = 'stock' and is_active order by id limit 1`).Scan(&instr); err != nil {
		t.Skip("no instrument rows: ", err)
	}

	// owner: a quick holding in the default "Manual" account …
	rec := call(s.quickEntry, http.MethodPost, owner, "", fmt.Sprintf(`{"instrumentId":%d,"qty":"300","avgCost":"1200"}`, instr))
	if rec.Code != http.StatusCreated {
		t.Fatalf("quick entry: %d %s", rec.Code, rec.Body.String())
	}
	var quick struct {
		ID        int64 `json:"id"`
		AccountID int64 `json:"accountId"`
	}
	mustJSON(t, rec, &quick)

	// … and a dated buy (txn + lot) in a second account.
	rec = call(s.createAccount, http.MethodPost, owner, "", `{"label":"Zerodha test","provider":"zerodha","kind":"demat"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create account: %d %s", rec.Code, rec.Body.String())
	}
	var acct db.Account
	mustJSON(t, rec, &acct)
	rec = call(s.createTxn, http.MethodPost, owner, "", fmt.Sprintf(`{"accountId":%d,"instrumentId":%d,"kind":"buy","date":"2025-01-10","qty":"5","price":"1000"}`, acct.ID, instr))
	if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
		t.Fatalf("create txn: %d %s", rec.Code, rec.Body.String())
	}
	if n := countRows(t, pool, `select count(*) from lot where account_id = $1`, acct.ID); n == 0 {
		t.Fatalf("expected a lot for the dated buy")
	}

	// another user can delete none of it
	for _, c := range []struct {
		name string
		h    http.HandlerFunc
		id   int64
	}{
		{"account", s.deleteAccount, quick.AccountID},
		{"account2", s.deleteAccount, acct.ID},
		{"holding", s.deleteHolding, quick.ID},
	} {
		if rec := call(c.h, http.MethodDelete, other, fmt.Sprint(c.id), ""); rec.Code != http.StatusNotFound {
			t.Fatalf("other user deleting %s: %d %s", c.name, rec.Code, rec.Body.String())
		}
	}
	var txnID int64
	if err := pool.QueryRow(ctx, `select id from portfolio_txn where account_id = $1`, acct.ID).Scan(&txnID); err != nil {
		t.Fatal(err)
	}
	if rec := call(s.deleteTxn, http.MethodDelete, other, fmt.Sprint(txnID), ""); rec.Code != http.StatusNotFound {
		t.Fatalf("other user deleting txn: %d", rec.Code)
	}
	if n := countRows(t, pool, `select count(*) from holding where user_id = $1`, owner); n != 2 {
		t.Fatalf("owner holdings after foreign deletes = %d, want 2", n)
	}

	// owner deletes the non-empty dated account: holdings, txns and lots go in one transaction
	rec = call(s.deleteAccount, http.MethodDelete, owner, fmt.Sprint(acct.ID), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete account: %d %s", rec.Code, rec.Body.String())
	}
	var del struct {
		Deleted         bool   `json:"deleted"`
		Label           string `json:"label"`
		HoldingsDeleted int    `json:"holdingsDeleted"`
		TxnsDeleted     int    `json:"txnsDeleted"`
	}
	mustJSON(t, rec, &del)
	if !del.Deleted || del.Label != "Zerodha test" || del.HoldingsDeleted != 1 || del.TxnsDeleted != 1 {
		t.Fatalf("delete account response %+v", del)
	}
	for _, q := range []string{
		`select count(*) from account where id = $1`, `select count(*) from holding where account_id = $1`,
		`select count(*) from portfolio_txn where account_id = $1`, `select count(*) from lot where account_id = $1`,
	} {
		if n := countRows(t, pool, q, acct.ID); n != 0 {
			t.Fatalf("%s → %d rows left", q, n)
		}
	}
	// deleting it again is 404
	if rec := call(s.deleteAccount, http.MethodDelete, owner, fmt.Sprint(acct.ID), ""); rec.Code != http.StatusNotFound {
		t.Fatalf("second delete: %d", rec.Code)
	}

	// owner deletes the "Manual" account with its quick holding (the user's real case)
	if rec := call(s.deleteAccount, http.MethodDelete, owner, fmt.Sprint(quick.AccountID), ""); rec.Code != http.StatusOK {
		t.Fatalf("delete Manual: %d %s", rec.Code, rec.Body.String())
	}
	if n := countRows(t, pool, `select count(*) from holding where user_id = $1`, owner); n != 0 {
		t.Fatalf("holdings left after deleting both accounts: %d", n)
	}
	// the overview reflects it
	rec = call(s.overview, http.MethodGet, owner, "", "")
	var ov struct {
		Totals struct {
			Value string `json:"value"`
		} `json:"totals"`
	}
	mustJSON(t, rec, &ov)
	if ov.Totals.Value != "0" {
		t.Fatalf("overview value after delete = %q", ov.Totals.Value)
	}
}

func TestDeleteHoldingTxnAssetOwnerOnly(t *testing.T) {
	pool, s := testServer(t)
	ctx := context.Background()
	owner, other := testUser(t, pool, "p2-delh-owner"), testUser(t, pool, "p2-delh-other")
	var instr int64
	if err := pool.QueryRow(ctx, `select id from instrument where kind = 'stock' and is_active order by id limit 1`).Scan(&instr); err != nil {
		t.Skip("no instrument rows: ", err)
	}

	// two dated buys → one holding, two txns, lots
	for _, d := range []string{"2024-03-01", "2025-02-03"} {
		rec := call(s.createTxn, http.MethodPost, owner, "", fmt.Sprintf(`{"instrumentId":%d,"kind":"buy","date":"%s","qty":"2","price":"500"}`, instr, d))
		if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
			t.Fatalf("create txn: %d %s", rec.Code, rec.Body.String())
		}
	}
	var holdingID, txnID int64
	if err := pool.QueryRow(ctx, `select id from holding where user_id = $1`, owner).Scan(&holdingID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `select id from portfolio_txn where user_id = $1 order by txn_date limit 1`, owner).Scan(&txnID); err != nil {
		t.Fatal(err)
	}

	// single txn: other → 404; owner → gone, holding recomputed to qty 2
	if rec := call(s.deleteTxn, http.MethodDelete, other, fmt.Sprint(txnID), ""); rec.Code != http.StatusNotFound {
		t.Fatalf("other deleting txn: %d", rec.Code)
	}
	if rec := call(s.deleteTxn, http.MethodDelete, owner, fmt.Sprint(txnID), ""); rec.Code != http.StatusOK {
		t.Fatalf("delete txn: %d %s", rec.Code, rec.Body.String())
	}
	if n := countRows(t, pool, `select count(*) from portfolio_txn where user_id = $1`, owner); n != 1 {
		t.Fatalf("txns after delete = %d, want 1", n)
	}

	// holding: removes its remaining txn and lots
	rec := call(s.deleteHolding, http.MethodDelete, owner, fmt.Sprint(holdingID), "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"txnsDeleted":1`) {
		t.Fatalf("delete holding: %d %s", rec.Code, rec.Body.String())
	}
	for _, q := range []string{`select count(*) from holding where user_id = $1`, `select count(*) from portfolio_txn where user_id = $1`, `select count(*) from lot where user_id = $1`} {
		if n := countRows(t, pool, q, owner); n != 0 {
			t.Fatalf("%s → %d", q, n)
		}
	}

	// manual asset
	rec = call(s.createAsset, http.MethodPost, owner, "", `{"kind":"fd","label":"SBI FD","invested":"100000","value":"104000"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create asset: %d %s", rec.Code, rec.Body.String())
	}
	var asset struct {
		ID int64 `json:"id"`
	}
	mustJSON(t, rec, &asset)
	if rec := call(s.deleteAsset, http.MethodDelete, other, fmt.Sprint(asset.ID), ""); rec.Code != http.StatusNotFound {
		t.Fatalf("other deleting asset: %d", rec.Code)
	}
	if rec := call(s.deleteAsset, http.MethodDelete, owner, fmt.Sprint(asset.ID), ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete asset: %d %s", rec.Code, rec.Body.String())
	}
	if n := countRows(t, pool, `select count(*) from asset_manual where user_id = $1`, owner); n != 0 {
		t.Fatalf("assets left: %d", n)
	}
}

func testServer(t *testing.T) (*pgxpool.Pool, *handlers) {
	t.Helper()
	url := "postgresql://postgres:postgres@127.0.0.1:54322/postgres"
	if v := strings.TrimSpace(os.Getenv("DATABASE_URL")); v != "" {
		url = v
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, url)
	if err == nil {
		err = pool.Ping(ctx)
	}
	if err != nil {
		t.Skip("no local database: ", err)
	}
	t.Cleanup(pool.Close)
	if env == nil {
		t.Setenv("MF_NAV_BACKFILL", "off")
		env = newEnv()
	}
	loc, _ := time.LoadLocation("Asia/Kolkata")
	return pool, &handlers{&modules.Deps{Cfg: &config.Config{Location: loc}, Pool: pool, Q: db.New(pool)}}
}

func testUser(t *testing.T, pool *pgxpool.Pool, prefix string) uuid.UUID {
	t.Helper()
	uid := uuid.New()
	if _, err := pool.Exec(context.Background(), `insert into app_user (id, email) values ($1, $2)`, uid, prefix+"-"+uid.String()[:8]+"@example.com"); err != nil {
		t.Skip("cannot create test user: ", err)
	}
	t.Cleanup(func() { pool.Exec(context.Background(), `delete from app_user where id = $1`, uid) }) //nolint:errcheck
	return uid
}

// call runs one handler as `user`, with chi's {id} set when id != "".
func call(h http.HandlerFunc, method string, user uuid.UUID, id, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/portfolio/x", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rc := chi.NewRouteContext()
	if id != "" {
		rc.URLParams.Add("id", id)
	}
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rc)
	req = req.WithContext(auth.WithUser(ctx, &auth.User{ID: user}))
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

func countRows(t *testing.T, pool *pgxpool.Pool, q string, arg any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), q, arg).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

func mustJSON(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
}
