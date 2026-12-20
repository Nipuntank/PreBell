package audit

// Trigger + reader tests against the local database. Skipped unless PREBELL_PG_TEST is set:
//
//	PREBELL_PG_TEST=postgresql://postgres:postgres@127.0.0.1:54322/postgres go test -count=1 -run PG -v ./internal/audit/
//
// Everything runs inside one transaction that is always rolled back, on two throwaway users created by
// the test: no real user's rows are read or written.

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"prebell/api/internal/db"
)

type auditRow struct {
	Entity, Action, Summary string
	EntityID, Source        *string
	Changes                 map[string][2]any
	UserID                  uuid.UUID
	TxID                    *int64
}

func TestAuditTriggersPG(t *testing.T) {
	dsn := os.Getenv("PREBELL_PG_TEST")
	if dsn == "" {
		t.Skip("set PREBELL_PG_TEST")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Skip("no database: ", err)
	}
	defer conn.Close(ctx)
	var ok bool
	if err := conn.QueryRow(ctx, `select to_regclass('public.audit_log') is not null`).Scan(&ok); err != nil || !ok {
		t.Skip("migration 20261204007200_audit_log not applied")
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx) // never keep anything

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	newUser := func() uuid.UUID {
		t.Helper()
		id := uuid.New()
		exec(`insert into app_user (id, email) values ($1, $2)`, id, "audit-test-"+id.String()[:8]+"@example.invalid")
		exec(`insert into profile (user_id) values ($1) on conflict do nothing`, id)
		return id
	}
	rows := func(user uuid.UUID, where string) []auditRow {
		t.Helper()
		rs, err := tx.Query(ctx, `select entity, action, summary, entity_id, source, changes, user_id, tx_id from audit_log
			where user_id = $1 `+where+` order by id`, user)
		if err != nil {
			t.Fatal(err)
		}
		defer rs.Close()
		var out []auditRow
		for rs.Next() {
			var r auditRow
			var ch []byte
			if err := rs.Scan(&r.Entity, &r.Action, &r.Summary, &r.EntityID, &r.Source, &ch, &r.UserID, &r.TxID); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(ch, &r.Changes); err != nil {
				t.Fatalf("changes %s: %v", ch, err)
			}
			out = append(out, r)
		}
		return out
	}
	count := func(user uuid.UUID) int {
		t.Helper()
		var n int
		if err := tx.QueryRow(ctx, `select count(*) from audit_log where user_id = $1`, user).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	alice, bob := newUser(), newUser()
	if n := count(alice); n != 0 {
		t.Fatalf("a new user starts with %d audit rows (signup must not log)", n)
	}

	var instr int64
	if err := tx.QueryRow(ctx, `insert into instrument (isin, nse_symbol, name, kind) values ('INE000A99T01','AUDITTST','Audit Test Ltd','stock') returning id`).Scan(&instr); err != nil {
		t.Fatal(err)
	}
	var acct, hold int64
	if err := tx.QueryRow(ctx, `insert into account (user_id, kind, provider, label) values ($1,'demat','zerodha','Audit Zerodha') returning id`, alice).Scan(&acct); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `insert into holding (user_id, account_id, instrument_id, qty, avg_cost, entry_mode) values ($1,$2,$3,300,2450.50,'quick') returning id`,
		alice, acct, instr).Scan(&hold); err != nil {
		t.Fatal(err)
	}

	// create
	got := rows(alice, `and entity = 'holding'`)
	if len(got) != 1 || got[0].Action != "create" || got[0].UserID != alice {
		t.Fatalf("holding create: %+v", got)
	}
	c := got[0]
	if c.Summary != "Added holding AUDITTST (Audit Zerodha): 300 @ ₹2450.5" {
		t.Errorf("create summary %q", c.Summary)
	}
	if c.Changes["qty"][1] != float64(300) || c.Changes["stock"][1] != "AUDITTST" || c.Changes["account"][1] != "Audit Zerodha" || c.Changes["qty"][0] != nil {
		t.Errorf("create changes %+v", c.Changes)
	}
	if _, has := c.Changes["invested"]; has {
		t.Errorf("derived column 'invested' logged: %+v", c.Changes)
	}

	// update: only the changed field
	exec(`update holding set qty = 250 where id = $1`, hold)
	got = rows(alice, `and entity = 'holding' and action = 'update'`)
	if len(got) != 1 {
		t.Fatalf("holding update rows: %+v", got)
	}
	if got[0].Summary != "Holding AUDITTST (Audit Zerodha): qty 300 → 250" || len(got[0].Changes) != 1 ||
		got[0].Changes["qty"][0] != float64(300) || got[0].Changes["qty"][1] != float64(250) {
		t.Errorf("update row %+v", got[0])
	}

	// no-op update, and an update of derived / bookkeeping columns only: nothing logged
	before := count(alice)
	exec(`update holding set qty = qty, avg_cost = avg_cost where id = $1`, hold)
	exec(`update holding set as_of = current_date - 3 where id = $1`, hold)
	if n := count(alice); n != before {
		t.Fatalf("no-op updates wrote %d rows", n-before)
	}

	// delete: the old key fields
	exec(`delete from holding where id = $1`, hold)
	got = rows(alice, `and entity = 'holding' and action = 'delete'`)
	if len(got) != 1 || got[0].Summary != "Deleted holding AUDITTST (Audit Zerodha)" || got[0].Changes["qty"][0] != float64(250) || got[0].Changes["qty"][1] != nil {
		t.Fatalf("delete row %+v", got)
	}

	// secrets never reach audit_log: broker token, Telegram chat id
	exec(`insert into broker_connection (user_id, broker, status, token_encrypted) values ($1,'angel','connected','\xdeadbeef'::bytea)`, alice)
	exec(`update broker_connection set token_encrypted = '\xfeedface'::bytea, token_expires_at = now() + interval '1 day' where user_id = $1`, alice)
	exec(`update profile set telegram_chat_id = 987654321, telegram_linked_at = now() where user_id = $1`, alice)
	var leaks int
	if err := tx.QueryRow(ctx, `select count(*) from audit_log where user_id = $1
		and (changes::text ~* '(token|encrypted|password|hash|deadbeef|feedface|987654321)' or summary ~ '987654321')`, alice).Scan(&leaks); err != nil {
		t.Fatal(err)
	}
	if leaks != 0 {
		t.Fatalf("%d audit rows carry a secret", leaks)
	}
	if got = rows(alice, `and entity = 'broker_connection' and action = 'update'`); len(got) != 0 {
		t.Errorf("token-only update logged: %+v", got)
	}
	if got = rows(alice, `and entity = 'telegram_link'`); len(got) != 1 || got[0].Summary != "Telegram linked" {
		t.Errorf("telegram link: %+v", got)
	}

	// source inference: an import commit tags the rows it wrote
	var job int64
	if err := tx.QueryRow(ctx, `insert into import_job (user_id, source, status, file_name) values ($1,'csv_zerodha','preview_ready','audit.csv') returning id`, alice).Scan(&job); err != nil {
		t.Fatal(err)
	}
	exec(`insert into holding (user_id, account_id, instrument_id, qty, avg_cost, entry_mode) values ($1,$2,$3,10,100,'import')`, alice, acct, instr)
	exec(`update import_job set status = 'committed', summary = '{"holdingsAdded": 1}' where id = $1`, job)
	got = rows(alice, `and id > (select coalesce(max(id), 0) from audit_log where user_id = $1 and entity = 'import' and action = 'create')`)
	if len(got) != 2 {
		t.Fatalf("import commit rows: %+v", got)
	}
	for _, r := range got {
		if r.Source == nil || *r.Source != "import" {
			t.Errorf("import commit row without source 'import': %+v", r)
		}
	}
	if got = rows(alice, `and entity = 'import' and action = 'update'`); len(got) != 1 || got[0].Summary != "Import committed: audit.csv — 1 holding added" {
		t.Errorf("import commit: %+v", got)
	}

	// account delete cascade: one transaction, so the web can group it
	exec(`delete from account where id = $1`, acct)
	got = rows(alice, `and action = 'delete' and entity in ('account','holding') and tx_id = pg_current_xact_id()::text::bigint`)
	if len(got) < 2 {
		t.Errorf("cascade rows not in one transaction: %+v", got)
	}

	// isolation: Bob sees none of Alice's rows, and Alice's ids are no cursor for him
	q := db.New(tx)
	ist, _ := time.LoadLocation("Asia/Kolkata")
	pBob, _ := ParseQuery(nil, bob, ist)
	page, err := List(ctx, q, pBob)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 0 {
		t.Fatalf("bob sees %d rows", len(page.Items))
	}
	var aliceID int64
	if err := tx.QueryRow(ctx, `select max(id) from audit_log where user_id = $1`, alice).Scan(&aliceID); err != nil {
		t.Fatal(err)
	}
	pBob.BeforeID = &aliceID
	if page, _ = List(ctx, q, pBob); len(page.Items) != 0 {
		t.Fatalf("bob reads through alice's cursor: %d rows", len(page.Items))
	}

	// paging for Alice: 2 per page, pages don't overlap, all of them in (at, id) desc order
	pA, _ := ParseQuery(nil, alice, ist)
	pA.RowLimit = 2
	seen := map[int64]bool{}
	pages := 0
	for {
		page, err := List(ctx, q, pA)
		if err != nil {
			t.Fatal(err)
		}
		pages++
		for _, it := range page.Items {
			if seen[it.ID] {
				t.Fatalf("row %d on two pages", it.ID)
			}
			seen[it.ID] = true
		}
		if page.NextCursor == nil {
			break
		}
		if len(page.Items) != 2 {
			t.Fatalf("short page before the end: %d", len(page.Items))
		}
		id := page.Items[1].ID
		pA.BeforeID = &id
		if pages > 50 {
			t.Fatal("paging does not end")
		}
	}
	if total := count(alice); len(seen) != total {
		t.Fatalf("paged %d of %d rows", len(seen), total)
	}

	// filters: entity + search
	e, s := "holding", "AUDITTST"
	pA = db.ListAuditParams{UserID: alice, Entity: &e, Q: &s, RowLimit: 50}
	page, err = List(ctx, q, pA)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range page.Items {
		if it.Entity != "holding" || !strings.Contains(it.Summary, "AUDITTST") {
			t.Errorf("filter let through %+v", it)
		}
	}
	if len(page.Items) == 0 {
		t.Error("entity+search filter found nothing")
	}

	// deleting the user removes the trail and the cascade writes no orphan rows
	exec(`delete from app_user where id = $1`, alice)
	if n := count(alice); n != 0 {
		t.Fatalf("%d audit rows left after the user was deleted", n)
	}
}
