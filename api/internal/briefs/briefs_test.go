package briefs

import (
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/shopspring/decimal"

	"prebell/api/internal/db"
	"prebell/api/internal/portfoliodb"
)

func TestKindFor(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Kolkata")
	if KindFor(time.Date(2026, 12, 2, 8, 30, 0, 0, loc)) != Morning || KindFor(time.Date(2026, 12, 2, 16, 0, 0, 0, loc)) != Evening {
		t.Fatal("KindFor")
	}
}

func TestFormatIndexLine(t *testing.T) {
	d := func(s string) pgtype.Date {
		v, _ := time.Parse("2006-01-02", s)
		return pgtype.Date{Time: v, Valid: true}
	}
	rows := []db.IndexLatestRow{
		{IndexCode: "NIFTY50", TradeDate: d("2026-12-01"), Close: decimal.RequireFromString("26150.55")},
		{IndexCode: "NIFTY50", TradeDate: d("2026-11-30"), Close: decimal.RequireFromString("25607.70")},
		{IndexCode: "SENSEX", TradeDate: d("2026-12-01"), Close: decimal.RequireFromString("83339.26"), ChangePct: decimal.NullDecimal{Decimal: decimal.RequireFromString("-1.17"), Valid: true}},
	}
	got := strings.Join(FormatIndexLines(rows, []string{"NIFTY50", "SENSEX", "BANKNIFTY"}), "\n")
	want := "🟢 <b>Nifty 50</b> ▲ +2.12% · 26,150.55\n🔴 <b>Sensex</b> ▼ −1.17% · 83,339.26"
	if got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestSectionsEscapesAndGroups(t *testing.T) {
	items := []db.BriefItemsRow{
		{Section: "news", Content: []byte(`{"text":"Q2 beat <estimates> & guidance up","symbol":"INFY"}`)},
		{Section: "news", Content: []byte(`{"text":"LT order win"}`)},
		{Section: "signals", Content: []byte(`{"text":"TATAMOTORS: Wait → Accumulate","symbol":"TATAMOTORS","signal":"accumulate"}`)},
		{Section: "news", Content: []byte(`{"text":"Pine Labs faces INR 73,30,76,811 tax demand — negative, medium (1–3%) · confidence 58/100","symbol":"PINELABS"}`)},
		{Section: "events", Content: []byte(`{"text":"AGM on 9 Dec","symbol":"TCS"}`)},
		{Section: "news", Content: []byte(`{"nottext":1}`)},
	}
	got := sections(items)
	for _, w := range []string{"📰 <b>Overnight news</b>", "• <b>INFY</b>: Q2 beat &lt;estimates&gt; &amp; guidance up", "• LT order win",
		"🔴 <b>PINELABS</b> ▼ Pine Labs faces ₹73.31 cr tax demand · <i>negative, medium (1–3%)</i> · 🎯 58/100\n",
		"\n\n📡 <b>Signals</b>\n🟢 <b>TATAMOTORS</b> ▲ Wait → Accumulate", "📅 <b>Events</b>\n• <b>TCS</b>: AGM on 9 Dec"} {
		if !strings.Contains(got, w) {
			t.Fatalf("missing %q in\n%s", w, got)
		}
	}

}

func TestPortfolioText(t *testing.T) {
	d := func(s string) decimal.Decimal { return decimal.RequireFromString(s) }
	dp := func(s string) *decimal.Decimal { v := d(s); return &v }
	sym := "INFY"
	xirr := 0.142
	ov := &portfoliodb.Overview{XIRR: &xirr}
	ov.Totals.Value, ov.Totals.Invested = d("1234567"), d("1000000")
	ov.Totals.PnL, ov.Totals.PnLPct = d("234567"), dp("23.46")
	ov.Totals.DayChange, ov.Totals.DayChangePct = d("-2345"), dp("-0.19")
	mv := portfoliodb.HoldingView{Name: "Infosys", Symbol: &sym}
	mv.DayChangePct, mv.DayChange = dp("3.1"), dp("1234")
	ov.Movers = []portfoliodb.HoldingView{mv}
	got := PortfolioText(ov, "Portfolio", "Fri, 4 Dec · 3:42 pm")
	want := "💼 <b>Portfolio</b>\n<i>Fri, 4 Dec · 3:42 pm</i>\n\n" +
		"• Value: <b>₹12,34,567</b> · Invested ₹10,00,000\n" +
		"🔴 <b>Day P&amp;L</b> ▼ −₹2,345 (−0.19%)\n" +
		"🟢 <b>Total P&amp;L</b> ▲ +₹2,34,567 (+23.46%)\n" +
		"• XIRR: 14.2%\n\n" +
		"📊 <b>Top movers</b>\n🟢 <b>INFY</b> ▲ +3.10% · +₹1,234"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}
