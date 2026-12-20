package telegram

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func TestDirectionHelpers(t *testing.T) {
	d := decimal.RequireFromString
	cases := map[string]string{
		Move(d("1.236")):                               "🟢 ▲ +1.24%",
		Move(d("-0.85")):                               "🔴 ▼ −0.85%",
		Move(d("0.001")):                               "⚪ ▬ 0.00%",
		MoveINR(d("2345"), 0):                          "🟢 ▲ +₹2,345",
		MoveINR(d("-123456"), 0):                       "🔴 ▼ −₹1,23,456",
		MoveINRPct(d("-2345"), ptr(d("-0.19")), 0):     "🔴 ▼ <b>−₹2,345</b> (−0.19%)",
		MoveINRPct(d("0"), nil, 0):                     "⚪ ▬ <b>₹0</b>",
		Badge("buy") + Badge("Watch") + Badge("AVOID"): "🟢 BUY🟡 WATCH🔴 AVOID",
		Mood("positive") + Mood("negative") + Mood("flat") + Mood("mixed"): "🟢 Positive🔴 Negative🟡 Flat🟡 Mixed",
		Num(d("26150.55"), 2):                         "26,150.55",
		Cap("medium (1–3%)"):                          "Medium (1–3%)",
		SourceLabel("bs") + "|" + SourceLabel("odd"):  "Business Standard|odd",
		Link("javascript:x", "x"):                     "",
		Link("https://a.com/?a=1&b=<2>", "Read <it>"): `<a href="https://a.com/?a=1&amp;b=&lt;2&gt;">Read &lt;it&gt;</a>`,
		Blocks("a", "", " ", "b\nc"):                  "a\n\nb\nc",
		Section("<b>H</b>", "", "• x"):                "<b>H</b>\n• x",
		Section("<b>H</b>"):                           "",
		Expandable("x & y"):                           "<blockquote expandable>x & y</blockquote>",
	}
	for got, want := range cases {
		if got != want {
			t.Errorf("got %q want %q", got, want)
		}
	}
	ist, _ := time.LoadLocation("Asia/Kolkata")
	at := time.Date(2026, 12, 3, 18, 35, 0, 0, ist)
	if Day(at) != "Thu, 3 Dec" || Clock(at) != "6:35 pm" || When(at) != "3 Dec, 6:35 pm" {
		t.Errorf("dates: %q %q %q", Day(at), Clock(at), When(at))
	}
	if p := PctChange(d("110"), d("100")); p == nil || p.String() != "10" || PctChange(d("1"), d("0")) != nil {
		t.Errorf("PctChange = %v", p)
	}
}

func ptr(d decimal.Decimal) *decimal.Decimal { return &d }

// The impact processor's plain alert (internal/impact BuildAlert) is laid out as a NewsCard.
func TestFormatAlertNewsImpact(t *testing.T) {
	p, _ := json.Marshal(map[string]any{
		"title": "PINELABS · Regulatory action / penalty",
		"lines": []string{"Pine Labs faces INR 73,30,76,811 tax demand after IT <assessment>",
			"Impact: negative · medium (1–3%) · next session · confidence medium",
			"Pine Labs received an income tax demand of INR 73,30,76,811.", "• the demand is ~1% of revenue", "• appeal likely",
			"Priced in: None, news came after hours", "Watch: company disclosure & appeal",
			"You hold PINELABS · google_news, 4 Dec 00:58 IST"},
		"buttons": []map[string]string{{"text": "Full analysis", "action": "more:PINELABS"}},
		"url":     "https://news.google.com/a?x=1&y=2",
	})
	text, kb := FormatAlertKind(Config{}, "news_impact", "normal", "x", p)
	want := "📰 <b>PINELABS · Regulatory action / penalty</b>\n" +
		"<i>You hold PINELABS · Google News · 4 Dec, 12:58 am</i>\n\n" +
		"<b>Pine Labs faces ₹73.31 cr tax demand after IT &lt;assessment&gt;</b>\n\n" +
		"🔴 Impact: <b>Negative ▼ · Medium (1–3%)</b> · Next session · Confidence Medium\n" +
		"<blockquote expandable><b>Why it matters for PINELABS:</b> Pine Labs received an income tax demand of ₹73.31 cr.\n" +
		"• The demand is ~1% of revenue\n• Appeal likely\n" +
		"⚖️ <b>Priced in:</b> None, news came after hours\n" +
		"👀 <b>Watch:</b> Company disclosure &amp; appeal</blockquote>\n" +
		`<a href="https://news.google.com/a?x=1&amp;y=2">Read article</a>`
	if text != want {
		t.Fatalf("got\n%s\nwant\n%s", text, want)
	}
	if kb == nil || kb.InlineKeyboard[0][0].CallbackData != "more:PINELABS" {
		t.Fatalf("keyboard %+v", kb)
	}
	// the recipient's advice (internal/impact Advise): What to do, Stock check, Good time to buy right after
	// the score line, the summary first in the quote, the disclaimer last
	adv, _ := json.Marshal(Payload{Title: "PINELABS · Regulatory action / penalty", URL: "https://x.test/a", Lines: []string{
		"Pine Labs Discloses Income-Tax Assessment Order",
		"Impact: negative · small (<1%) · next session · confidence low",
		"Confidence: 43/100 — AI: low · signal Avoid agrees +8",
		"What to do: HOLD — the hit is small (<1%), confidence 43/100 and signal Avoid — no action needed yet",
		"Stock check: PreBell score 39/100 (strong growth 79, weak quality 14) · Signal Avoid · ₹173.41 (32% below 52w high)",
		"Good time to buy more: Not now — signal Avoid",
		"Pine Labs disclosed an income-tax assessment order.", "• demand vs PAT <unclear>",
		"Watch: appeal status", "You hold PINELABS · google_news, 4 Dec 03:17 IST"}})
	text, _ = FormatAlertKind(Config{}, "news_impact", "normal", "x", adv)
	want = "📰 <b>PINELABS · Regulatory action / penalty</b>\n" +
		"<i>You hold PINELABS · Google News · 4 Dec, 3:17 am</i>\n\n" +
		"<b>Pine Labs Discloses Income-Tax Assessment Order</b>\n\n" +
		"🔴 Impact: <b>Negative ▼ · Small (&lt;1%)</b> · Next session · Confidence Low\n" +
		"🎯 Confidence score: <b>43/100</b> ●●○○○\n" +
		"👉 <b>What to do:</b> 🟡 <b>HOLD</b> — the hit is small (&lt;1%), confidence 43/100 and signal Avoid — no action needed yet\n" +
		"📊 <b>Stock check:</b> PreBell score 39/100 (strong growth 79, weak quality 14) · Signal Avoid · ₹173.41 (32% below 52w high)\n" +
		"⏱️ <b>Good time to buy more?</b> 🔴 <b>Not now</b> — signal Avoid\n" +
		"<blockquote expandable><b>Why it matters for PINELABS:</b> Pine Labs disclosed an income-tax assessment order.\n" +
		"• Demand vs PAT &lt;unclear&gt;\n" +
		"👀 <b>Watch:</b> Appeal status\n" +
		"<i>Score drivers — AI: low · signal Avoid agrees +8</i></blockquote>\n" +
		`<a href="https://x.test/a">Read article</a>` + "\n" +
		"<i>Not investment advice — PreBell's rule-based suggestion.</i>"
	if text != want {
		t.Fatalf("advice card\n%s\nwant\n%s", text, want)
	}
	// low confidence with advice: the What to do line replaces the 🔅 heads-up line; tones per action
	for _, c := range []struct{ act, buy, dot, buyDot string }{
		{"ADD ON DIPS", "Yes, looks attractive", "🟢", "🟢"}, {"REVIEW / REDUCE", "Not now", "🔴", "🔴"},
		{"WAIT & WATCH", "Wait", "🟡", "🟡"}, {"AVOID FOR NOW", "Not now", "🔴", "🔴"}, {"CONSIDER BUYING", "Yes, looks attractive", "🟢", "🟢"},
		{"BOOK PARTIAL PROFIT", "Wait", "🟡", "🟡"},
	} {
		pl, _ := json.Marshal(Payload{Title: "X · Other", Lines: []string{"h", "Impact: positive · large (>3%) · today · confidence low",
			"Confidence: 30/100 — AI: low", "What to do: " + c.act, "Good time to buy: " + c.buy + " — r"}})
		text, _ = FormatAlertKind(Config{}, "news_impact", "normal", "x", pl)
		if !strings.Contains(text, "👉 <b>What to do:</b> "+c.dot+" <b>"+Escape(c.act)+"</b>\n⏱️ <b>Good time to buy?</b> "+c.buyDot+" <b>"+c.buy+"</b> — r") ||
			strings.Contains(text, "🔅") || strings.Contains(text, "Stock check") {
			t.Errorf("%s:\n%s", c.act, text)
		}
	}
	// positive / mixed tones, review list footer
	pos, _ := json.Marshal(Payload{Title: "LT · Order win / contract", Lines: []string{"L&T wins order",
		"Impact: positive · large (>3%) · today · confidence low", "On your review list · bs, 3 Dec 18:35 IST"}})
	text, _ = FormatAlertKind(Config{}, "news_impact", "normal", "x", pos)
	if !strings.HasPrefix(text, "📰 <b>LT · Order win / contract</b>\n<i>On your review list · Business Standard · 3 Dec, 6:35 pm</i>\n\n<b>L&amp;T wins order</b>") ||
		!strings.Contains(text, "🟢 Impact: <b>Positive ▲ · Large (&gt;3%)</b> · Today · Confidence Low") || !strings.Contains(text, "🔅 Low confidence") {
		t.Fatalf("positive:\n%s", text)
	}
	mixed, _ := json.Marshal(Payload{Title: "TCS · Other", Lines: []string{"TCS news", "Impact: mixed · small (<1%) · today · confidence high"}})
	if text, _ = FormatAlertKind(Config{}, "news_impact", "normal", "x", mixed); !strings.Contains(text, "🟡 Impact: <b>Mixed ◆ · Small (&lt;1%)</b>") {
		t.Fatalf("mixed:\n%s", text)
	}
	// a filing without analysis: document icon, no tone
	f, _ := json.Marshal(map[string]any{"title": "INFY · Quarterly results", "lines": []string{"Financial results for Q2", "Revenue up 5%",
		"On your review list · NSE filing, 1 Dec 18:00 IST"}})
	text, _ = FormatAlertKind(Config{}, "filing", "critical", "x", f)
	if text != "📄 <b>INFY · Quarterly results</b>\n<i>On your review list · NSE filing · 1 Dec, 6:00 pm</i>\n\n<b>Financial results for Q2</b>\n\n<blockquote expandable>Revenue up 5%</blockquote>" {
		t.Fatalf("filing:\n%s", text)
	}
	// generic alert whose title brings its own emoji: no severity icon in front
	g, _ := json.Marshal(Payload{Title: "🎯 INFY hit your target ₹1,200.00", Lines: []string{"Price ₹1,201.00"}})
	if text, _ = FormatAlert(Config{}, "critical", "x", g); text != "🎯 <b>INFY hit your target ₹1,200.00</b>\n\nPrice ₹1,201.00" {
		t.Fatalf("emoji title: %q", text)
	}
}
