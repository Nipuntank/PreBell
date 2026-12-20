package audit

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	auditlog "prebell/api/internal/audit"
	"prebell/api/internal/config"
	"prebell/api/internal/db"
	"prebell/api/internal/modules"
	"prebell/api/internal/modules/modtest"
)

// GET /api/audit through the handler: a holding's create / update / delete come back with readable summaries,
// newest first, only for their owner; filters and bad input. Runs inside a transaction that is rolled back;
// both users are created by the test.
func TestListAuditPerUser(t *testing.T) {
	pool := modtest.Pool(t)
	defer pool.Close()
	ctx := context.Background()
	var ok bool
	if err := pool.QueryRow(ctx, `select to_regclass('public.audit_log') is not null`).Scan(&ok); err != nil || !ok {
		t.Skip("migration 20261204007200_audit_log not applied")
	}
	loc, _ := time.LoadLocation("Asia/Kolkata")
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	a, b := uuid.New(), uuid.New()
	for _, u := range []uuid.UUID{a, b} {
		exec(`insert into app_user (id, email) values ($1, $2)`, u, "dev-audit-"+u.String()[:8]+"@example.com")
	}
	var instr, acct, hold int64
	if err := tx.QueryRow(ctx, `insert into instrument (isin, nse_symbol, name, kind) values ('INE000A99M01','AUDITMOD','Audit Module Ltd','stock') returning id`).Scan(&instr); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `insert into account (user_id, kind, provider, label) values ($1,'manual','manual','Mod Test') returning id`, a).Scan(&acct); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `insert into holding (user_id, account_id, instrument_id, qty, avg_cost, entry_mode) values ($1,$2,$3,300,100,'quick') returning id`, a, acct, instr).Scan(&hold); err != nil {
		t.Fatal(err)
	}
	exec(`update holding set qty = 250 where id = $1`, hold)
	exec(`delete from holding where id = $1`, hold)

	s := &handlers{&modules.Deps{Cfg: &config.Config{Location: loc}, Pool: pool, Q: db.New(tx)}}

	var page auditlog.Page
	if code := modtest.GetJSON(t, s.list, "/api/audit?entity=holding", a, &page); code != 200 {
		t.Fatalf("status %d", code)
	}
	want := []struct{ action, summary string }{
		{"delete", "Deleted holding AUDITMOD (Mod Test)"},
		{"update", "Holding AUDITMOD (Mod Test): qty 300 → 250"},
		{"create", "Added holding AUDITMOD (Mod Test): 300 @ ₹100"},
	}
	if len(page.Items) != len(want) {
		t.Fatalf("items %+v", page.Items)
	}
	for i, w := range want {
		it := page.Items[i]
		if it.Action != w.action || it.Summary != w.summary || it.Entity != "holding" || it.EntityID == nil || *it.EntityID != strconv.FormatInt(hold, 10) {
			t.Errorf("item %d = %+v, want %s %q", i, it, w.action, w.summary)
		}
	}
	if page.NextCursor != nil {
		t.Errorf("unexpected next cursor %s", *page.NextCursor)
	}

	// paging: limit 1 → cursor → the next row
	if modtest.GetJSON(t, s.list, "/api/audit?entity=holding&limit=1", a, &page); page.NextCursor == nil || len(page.Items) != 1 {
		t.Fatalf("limit 1: %+v", page)
	}
	first := page.Items[0].ID
	modtest.GetJSON(t, s.list, "/api/audit?entity=holding&limit=1&before="+*page.NextCursor, a, &page)
	if len(page.Items) != 1 || page.Items[0].ID == first || page.Items[0].Action != "update" {
		t.Fatalf("page 2: %+v", page.Items)
	}

	// action + search filters
	modtest.GetJSON(t, s.list, "/api/audit?action=create&q=auditmod", a, &page)
	if len(page.Items) != 1 || page.Items[0].Action != "create" {
		t.Fatalf("filtered: %+v", page.Items)
	}

	// another user sees nothing, even with A's cursor
	modtest.GetJSON(t, s.list, "/api/audit", b, &page)
	if len(page.Items) != 0 {
		t.Fatalf("B sees %d of A's rows", len(page.Items))
	}
	modtest.GetJSON(t, s.list, "/api/audit?before="+strconv.FormatInt(first+1, 10), b, &page)
	if len(page.Items) != 0 {
		t.Fatalf("B reads through A's cursor: %d rows", len(page.Items))
	}

	// bad filters answer 400 with a message
	var e map[string]string
	if code := modtest.GetJSON(t, s.list, "/api/audit?entity=price_daily", a, &e); code != 400 || e["error"] == "" {
		t.Fatalf("bad entity: %d %v", code, e)
	}
}
