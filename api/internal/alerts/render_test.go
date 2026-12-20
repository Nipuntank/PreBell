package alerts

import (
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"prebell/api/internal/db"
	"prebell/api/internal/portfoliodb"
)

func TestAlertHTML(t *testing.T) {
	d := decimal.RequireFromString
	prev := d("1173")
	p := &PricePoint{Day: time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC), Price: d("1234"), Prev: &prev, ChangePct: d("5.2"), Live: true}
	r := db.WatchedInstrumentsRow{Held: true, HeldQty: d("10")}
	got := MoveHTML(r, p, "INFY", "normal", 5)
	want := "🟢 <b>INFY</b> ▲ +5.20% · ₹1,234.00\n<i>Price alert · Live · crossed your ±5% alert</i>\n\n" +
		"💼 You hold 10 · ₹12,340 · Today 🟢 ▲ +₹610\n" +
		"📊 Prev close ₹1,173.00"
	if got != want {
		t.Fatalf("move\n%s\nwant\n%s", got, want)
	}
	// a fall at close, critical, starred not held
	p2 := &PricePoint{Day: time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC), Price: d("900"), ChangePct: d("-7.456")}
	got = MoveHTML(db.WatchedInstrumentsRow{Starred: true}, p2, "M&M", "critical", 5)
	if !strings.HasPrefix(got, "🔴 <b>M&amp;M</b> ▼ −7.46% · ₹900.00\n<i>🚨 Big move · Close on Thu, 3 Dec · crossed your ±5% alert</i>") ||
		!strings.Contains(got, "⭐ On your review list") {
		t.Fatalf("fall:\n%s", got)
	}
	ev := targetEvent(r, p, "INFY", d("1200"), "k", "")
	if !strings.HasPrefix(ev.Payload.HTML, "🎯 <b>INFY</b> hit your target <b>₹1,200.00</b>\n<i>Target alert · Live</i>\n\n💰 Price: <b>₹1,234.00</b> · 🟢 ▲ +5.20%") ||
		ev.Payload.Title != "🎯 INFY hit your target ₹1,200.00" {
		t.Fatalf("target: %+v", ev.Payload)
	}

	dp := func(s string) *decimal.Decimal { v := d(s); return &v }
	sym := "TCS"
	mv := portfoliodb.HoldingView{Symbol: &sym}
	mv.DayChangePct, mv.DayChange = dp("-3.2"), dp("-4000")
	ov := &portfoliodb.Overview{Movers: []portfoliodb.HoldingView{mv}}
	ov.Totals.Value, ov.Totals.DayChange, ov.Totals.DayChangePct = d("587000"), d("-12345"), dp("-2.1")
	got = PortfolioMoveHTML(ov, 2)
	want = "🔴 <b>Portfolio</b> ▼ −2.10% · −₹12,345 today\n<i>Portfolio alert · crossed your ±2% alert</i>\n\n" +
		"💰 Value: <b>₹5,87,000</b>\n\n" +
		"📊 <b>Top movers</b>\n🔴 <b>TCS</b> ▼ −3.20% · −₹4,000"
	if got != want {
		t.Fatalf("portfolio\n%s\nwant\n%s", got, want)
	}

	c := MetalChange{Date: time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC), Session: "pm", Rate: d("78000"), Unit: "10g",
		Prev: d("76770"), PrevDate: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC), ChangePct: d("1.6")}
	got = MetalHTML("Gold 24K", c)
	want = "🟢 <b>Gold 24K</b> ▲ +1.60% · ₹78,000 per 10 g\n<i>🪙 IBJA PM rate · Thu, 3 Dec</i>\n\n📅 Previous: ₹76,770 on Wed, 2 Dec"
	if got != want {
		t.Fatalf("metal\n%s\nwant\n%s", got, want)
	}

	// 52-week low: red row; NAV drop head
	low := d("850")
	ev = week52Event(db.WatchedInstrumentsRow{Low52w: decimal.NullDecimal{Decimal: low, Valid: true}}, p2, "M&M", "low", "k", "")
	if !strings.HasPrefix(ev.Payload.HTML, "🔴 <b>M&amp;M</b> ▼ New 52-week low · ₹900.00\n<i>52-week alert · Close on Thu, 3 Dec</i>") ||
		!strings.Contains(ev.Payload.HTML, "📊 52-week low: ₹850.00") {
		t.Fatalf("week52:\n%s", ev.Payload.HTML)
	}
	nav := d("78.12345")
	if got := NavHead("Parag Parikh Flexi Cap", &nav, d("-2.3")); got != "🔴 <b>Parag Parikh Flexi Cap</b> ▼ −2.30% · NAV 78.1235" {
		t.Fatalf("nav head %q", got)
	}
}

func TestInsertScoreLine(t *testing.T) {
	got := InsertScoreLine([]string{"Headline", "Impact: positive · small (<1%) · today · confidence low", "Summary"}, "Confidence: 40/100 — AI: low")
	if strings.Join(got, "|") != "Headline|Impact: positive · small (<1%) · today · confidence low|Confidence: 40/100 — AI: low|Summary" {
		t.Fatalf("after impact: %v", got)
	}
	if got := InsertScoreLine([]string{"a"}, "C"); strings.Join(got, "|") != "a|C" {
		t.Fatalf("append: %v", got)
	}
}
