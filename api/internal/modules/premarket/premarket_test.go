package premarket

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"prebell/api/internal/config"
	"prebell/api/internal/db"
	"prebell/api/internal/modules"
	"prebell/api/internal/modules/modtest"
	"prebell/api/internal/premarket"
)

// User B must never see user A's portfolio paragraph. Runs inside a transaction that is rolled back
// (today's real outlook, if any, is untouched).
func TestPremarketTodayUserIsolation(t *testing.T) {
	pool := modtest.Pool(t)
	defer pool.Close()
	ctx := context.Background()
	loc, _ := time.LoadLocation("Asia/Kolkata")
	today := time.Now().In(loc).Format("2006-01-02")

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	a, b := uuid.New(), uuid.New()
	for _, u := range []uuid.UUID{a, b} {
		if _, err := tx.Exec(ctx, `insert into app_user (id, email) values ($1, $2)`, u, "dev-p7-"+u.String()[:8]+"@example.com"); err != nil {
			t.Fatal(err)
		}
	}
	_, _ = tx.Exec(ctx, `delete from market_outlook where trade_date = $1::date`, today)
	content, _ := json.Marshal(premarket.Outlook{TradeDate: today, Mood: "flat", MoodWhy: "test", Drivers: []string{"d"}, Disclaimer: premarket.Disclaimer})
	var oid int64
	if err := tx.QueryRow(ctx, `insert into market_outlook (trade_date, status, attempts, content, model) values ($1::date, 'ok', 1, $2, 'test') returning id`,
		today, content).Scan(&oid); err != nil {
		t.Fatal(err)
	}
	secret := "A-ONLY: you hold 40% in P7SECRET"
	note, _ := json.Marshal(premarket.PortfolioNote{Text: secret})
	if _, err := tx.Exec(ctx, `insert into market_outlook_user (outlook_id, user_id, content) values ($1, $2, $3)`, oid, a, note); err != nil {
		t.Fatal(err)
	}

	s := &handlers{&modules.Deps{Cfg: &config.Config{Location: loc}, Pool: pool, Q: db.New(tx)}}
	old := aiConfigured
	aiConfigured = func() bool { return true }
	defer func() { aiConfigured = old }()

	var va, vb premarket.View
	if code := modtest.GetJSON(t, s.premarketToday, "/api/premarket/today", a, &va); code != 200 {
		t.Fatalf("A: %d", code)
	}
	if va.Status != "ready" || !va.IsToday || va.Portfolio == nil || va.Portfolio.Text != secret {
		t.Fatalf("A view %+v", va)
	}
	if code := modtest.GetJSON(t, s.premarketToday, "/api/premarket/today", b, &vb); code != 200 {
		t.Fatalf("B: %d", code)
	}
	raw, _ := json.Marshal(vb)
	if vb.Status != "ready" || vb.Portfolio != nil || strings.Contains(string(raw), "P7SECRET") {
		t.Fatalf("B sees A's paragraph: %s", raw)
	}

	// no outlook today + AI off → "AI not configured" empty state
	if _, err := tx.Exec(ctx, `delete from market_outlook where id = $1`, oid); err != nil {
		t.Fatal(err)
	}
	aiConfigured = func() bool { return false }
	var vc premarket.View
	modtest.GetJSON(t, s.premarketToday, "/api/premarket/today", a, &vc)
	if vc.Status != "ai_not_configured" || vc.IsToday || vc.Portfolio != nil {
		t.Fatalf("empty state %+v", vc)
	}
}
