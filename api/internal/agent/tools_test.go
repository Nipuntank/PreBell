package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func ist() *time.Location { l, _ := time.LoadLocation("Asia/Kolkata"); return l }

func execJSON(t *testing.T, tl *Tools, user uuid.UUID, name, input string) map[string]any {
	t.Helper()
	out, err := tl.Exec(context.Background(), user, name, json.RawMessage(input))
	if err != nil {
		t.Fatalf("%s(%s): %v", name, input, err)
	}
	b, _ := json.Marshal(out)
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// Every tool runs; per-user tools only ever see/change the caller's rows.
func TestToolsUserScoping(t *testing.T) {
	tx := testTx(t)
	f := seed(t, tx)
	tl := &Tools{DB: tx, Loc: ist()}
	ctx := context.Background()

	// get_portfolio: A holds P5TESTX, B holds nothing
	pa := execJSON(t, tl, f.A, "get_portfolio", `{}`)
	if pa["holdings_total"].(float64) != 1 {
		t.Fatalf("A holdings_total = %v", pa["holdings_total"])
	}
	pb := execJSON(t, tl, f.B, "get_portfolio", `{}`)
	if pb["holdings_total"].(float64) != 0 {
		t.Fatalf("B sees holdings: %v", pb["holdings_total"])
	}

	// get_portfolio_move: only A's position contributes
	ma := execJSON(t, tl, f.A, "get_portfolio_move", `{"date":"2026-11-27"}`)
	if ma["total_change_inr"].(float64) != 50 { // 10 × (105 − 100)
		t.Fatalf("A move = %v", ma["total_change_inr"])
	}
	mb := execJSON(t, tl, f.B, "get_portfolio_move", `{"date":"2026-11-27"}`)
	if mb["total_change_inr"].(float64) != 0 {
		t.Fatalf("B move = %v", mb["total_change_inr"])
	}

	// get_news: A's portfolio has the news, B's portfolio is empty, B's starred has it
	if n := len(execJSON(t, tl, f.A, "get_news", `{"target":"portfolio"}`)["items"].([]any)); n != 1 {
		t.Fatalf("A portfolio news = %d", n)
	}
	if n := len(execJSON(t, tl, f.B, "get_news", `{"target":"portfolio"}`)["items"].([]any)); n != 0 {
		t.Fatalf("B portfolio news = %d", n)
	}
	if n := len(execJSON(t, tl, f.B, "get_news", `{"target":"starred"}`)["items"].([]any)); n != 1 {
		t.Fatalf("B starred news = %d", n)
	}
	if n := len(execJSON(t, tl, f.A, "get_news", `{"target":"starred"}`)["items"].([]any)); n != 0 {
		t.Fatalf("A starred news (TESTY only) = %d", n)
	}

	// star / unstar only touch the caller
	execJSON(t, tl, f.B, "star", `{"symbol":"P5TESTY","note":"from B"}`)
	execJSON(t, tl, f.A, "unstar", `{"symbol":"P5TESTX"}`) // A never starred X; must not remove B's star
	var nA, nB int
	_ = tx.QueryRow(ctx, `select count(*) from star where user_id = $1`, f.A).Scan(&nA)
	_ = tx.QueryRow(ctx, `select count(*) from star where user_id = $1`, f.B).Scan(&nB)
	if nA != 1 || nB != 2 {
		t.Fatalf("stars A=%d B=%d, want 1 and 2", nA, nB)
	}
	un := execJSON(t, tl, f.A, "unstar", `{"symbol":"P5TESTY"}`)
	if un["ok"] != true {
		t.Fatalf("unstar A: %v", un)
	}
	_ = tx.QueryRow(ctx, `select count(*) from star where user_id = $1 and instrument_id = $2`, f.B, f.Y).Scan(&nB)
	if nB != 1 {
		t.Fatal("A's unstar removed B's star")
	}

	// add_alert is written for the caller only
	al := execJSON(t, tl, f.A, "add_alert", `{"symbol":"P5TESTX","kind":"price_above","value":120}`)
	var owner uuid.UUID
	var kind string
	var params []byte
	if err := tx.QueryRow(ctx, `select user_id, kind, params from alert_rule where id = $1`, int64(al["rule_id"].(float64))).Scan(&owner, &kind, &params); err != nil {
		t.Fatal(err)
	}
	if owner != f.A || kind != "target_price" || !strings.Contains(string(params), `"direction": "above"`) && !strings.Contains(string(params), `"direction":"above"`) {
		t.Fatalf("alert rule owner=%v kind=%s params=%s", owner, kind, params)
	}
	if _, err := tl.Exec(ctx, f.A, "add_alert", json.RawMessage(`{"symbol":"P5TESTX","kind":"price_above"}`)); err == nil {
		t.Fatal("add_alert without value must fail")
	}

	// review list: A sees X (held) + Y (starred); B sees X (starred, with target) + Y (starred above)
	ra, err := Review(ctx, tx, f.A, ist())
	if err != nil {
		t.Fatal(err)
	}
	rb, err := Review(ctx, tx, f.B, ist())
	if err != nil {
		t.Fatal(err)
	}
	if len(ra.Items) != 1 || !ra.Items[0].Held || ra.Items[0].Starred { // A unstarred Y above
		t.Fatalf("A review = %+v", ra.Items)
	}
	if ra.Items[0].Signal == nil || ra.Items[0].Signal.Signal != "accumulate" || !ra.Items[0].Signal.Changed {
		t.Fatalf("A review signal = %+v", ra.Items[0].Signal)
	}
	if ra.Items[0].HoldingValue == nil || *ra.Items[0].HoldingValue != 1050 {
		t.Fatalf("A holding value = %v", ra.Items[0].HoldingValue)
	}
	if len(rb.Items) != 2 {
		t.Fatalf("B review items = %d", len(rb.Items))
	}
	for _, it := range rb.Items {
		if it.Held {
			t.Fatal("B review shows a holding")
		}
		if it.Symbol != nil && *it.Symbol == "P5TESTX" && (it.TargetPrice == nil || *it.TargetPrice != 130 || it.News == nil) {
			t.Fatalf("B X item = %+v", it)
		}
	}

	// shared-data tools all run (no user data inside)
	for _, c := range []struct{ name, in string }{
		{"search_instrument", `{"query":"P5TEST"}`}, {"get_quote", `{"symbols":["P5TESTX","NOPE"]}`},
		{"get_price_history", `{"symbol":"P5TESTX","period":"1m"}`}, {"get_technicals", `{"symbol":"P5TESTX"}`},
		{"get_fundamentals", `{"symbol":"P5TESTX"}`}, {"get_valuation", `{"symbol":"P5TESTX"}`},
		{"get_shareholding", `{"symbol":"P5TESTX"}`}, {"get_signal", `{"symbol":"P5TESTX"}`},
		{"get_metal_rates", `{}`}, {"get_market_overview", `{}`}, {"run_screen", `{"sector":"Test Sector"}`},
		{"get_portfolio_move", `{}`},
	} {
		out := execJSON(t, tl, f.A, c.name, c.in)
		if len(out) == 0 {
			t.Fatalf("%s returned nothing", c.name)
		}
	}
	q := execJSON(t, tl, f.A, "get_quote", `{"symbols":["P5TESTX"]}`)["quotes"].([]any)[0].(map[string]any)
	if q["price"].(float64) != 105 || q["as_of"] != "2026-11-27" {
		t.Fatalf("quote = %v", q)
	}
	h := execJSON(t, tl, f.A, "get_price_history", `{"symbol":"P5TESTX","period":"1m"}`)
	if h["return_pct"].(float64) != 5 {
		t.Fatalf("history return = %v", h["return_pct"])
	}
	sig := execJSON(t, tl, f.A, "get_signal", `{"symbol":"P5TESTX"}`)["signal"].(map[string]any)
	if sig["label"] != "Accumulate" || sig["date"] != "2026-11-27" {
		t.Fatalf("signal = %v", sig)
	}
	if _, err := tl.Exec(ctx, f.A, "get_quote", json.RawMessage(`{"symbols":`)); err == nil {
		t.Fatal("bad JSON must be a tool error")
	}
	if _, err := tl.Exec(ctx, f.A, "get_signal", json.RawMessage(`{"symbol":"NOSUCHSYM"}`)); err == nil {
		t.Fatal("unknown symbol must be a tool error")
	}
}

func TestToolDefsComplete(t *testing.T) {
	want := []string{"search_instrument", "get_quote", "get_price_history", "get_technicals", "get_fundamentals", "get_valuation",
		"get_shareholding", "get_news", "get_signal", "get_portfolio", "get_portfolio_move", "get_mf", "get_metal_rates",
		"get_market_overview", "run_screen", "star", "unstar", "add_alert"}
	have := map[string]bool{}
	for _, d := range ToolDefs {
		have[d.Name] = true
		if d.Description == "" || d.Label == "" {
			t.Errorf("%s: missing description/label", d.Name)
		}
	}
	for _, w := range want {
		if !have[w] {
			t.Errorf("missing tool %s", w)
		}
	}
}

func TestHoldingLabelAndZone(t *testing.T) {
	for sig, want := range map[string]string{"buy": "Hold", "accumulate": "Hold", "hold": "Hold", "wait": "Review", "avoid": "Consider exit"} {
		if HoldingLabel(sig) != want {
			t.Errorf("%s → %s", sig, HoldingLabel(sig))
		}
	}
	p, lo, hi := 100.0, 95.0, 101.0
	if z := InZone(&p, &lo, &hi); z == nil || !*z {
		t.Fatal("100 in [95,101]")
	}
	if InZone(&p, nil, &hi) != nil {
		t.Fatal("unknown zone must be nil")
	}
}

func TestTelegramHTML(t *testing.T) {
	md := "## Verdict\n**Accumulate** — price <b> ₹1,512 (28 Nov 2026)\n- see [Mint](https://www.livemint.com/a?x=1&y=2)\n| a | b |\n|---|---|\n| 1 | 2 |"
	got := TelegramHTML(md, []Source{{URL: "https://www.reuters.com/z", Title: "Reuters"}})
	for _, want := range []string{"<b>Verdict</b>", "<b>Accumulate</b>", "&lt;b&gt;", `<a href="https://www.livemint.com/a?x=1&amp;y=2">Mint</a>`,
		"• see", "1 · 2", "<b>Sources</b>", "https://www.reuters.com/z"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "---") {
		t.Errorf("table separator kept:\n%s", got)
	}
}

func TestMatchHelpers(t *testing.T) {
	if MatchName("Infosys Limited") != "infosys" || MatchName("ITC Ltd") != "" {
		t.Fatal("MatchName")
	}
	if !containsWord("tcs q3 results beat", "tcs") || containsWord("etcsomething", "tcs") {
		t.Fatal("containsWord")
	}
}
