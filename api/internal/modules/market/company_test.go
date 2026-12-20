package market

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"prebell/api/internal/modules/modtest"
)

// Fundamentals endpoint: shape on a real instrument, and the "latest report" is the caller's own only.
func TestFundamentalsUserIsolation(t *testing.T) {
	pool := modtest.Pool(t)
	defer pool.Close()
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	var iid int64
	if err := tx.QueryRow(ctx, `select id from instrument where kind = 'stock' and nse_symbol is not null order by id limit 1`).Scan(&iid); err != nil {
		t.Skip("no instruments loaded")
	}
	a, b := uuid.New(), uuid.New()
	for _, u := range []uuid.UUID{a, b} {
		if _, err := tx.Exec(ctx, `insert into app_user (id, email) values ($1, $2)`, u, "dev-p8-"+u.String()[:8]+"@example.com"); err != nil {
			t.Fatal(err)
		}
	}
	var rid int64
	if err := tx.QueryRow(ctx, `insert into report (instrument_id, created_by, content_md, title, signal, status)
		values ($1, $2, 'P8SECRET', 'A only', 'buy', 'done') returning id`, iid, a).Scan(&rid); err != nil {
		t.Fatal(err)
	}
	// a corporate action dated in the future shows as upcoming; a dividend last month feeds the yield
	if _, err := tx.Exec(ctx, `insert into corporate_action (instrument_id, kind, ex_date, amount_per_share, description)
		values ($1, 'dividend', current_date + 400, 1, 'P8 future'), ($1, 'dividend', current_date - 400, 1, 'P8 old')
		on conflict do nothing`, iid); err != nil {
		t.Fatal(err)
	}

	oa, err := load(ctx, tx, a, iid)
	if err != nil {
		t.Fatal(err)
	}
	if oa.LatestReport == nil || oa.LatestReport.ID != rid {
		t.Fatalf("A should see own report: %+v", oa.LatestReport)
	}
	ob, err := load(ctx, tx, b, iid)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(ob)
	if ob.LatestReport != nil || strings.Contains(string(raw), "P8SECRET") || strings.Contains(string(raw), `"A only"`) {
		t.Fatalf("B sees A's report: %s", raw)
	}
	var future bool
	for _, c := range oa.CorporateActions {
		if c.Description != nil && *c.Description == "P8 future" {
			future = c.Upcoming
		}
	}
	if !future {
		t.Fatal("future corporate action not flagged upcoming")
	}
	if oa.Annual == nil || oa.Quarterly == nil || oa.Shareholding == nil {
		t.Fatal("lists must be [] not null")
	}
}
