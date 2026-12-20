package telegram

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/shopspring/decimal"
)

func TestTones(t *testing.T) {
	d := decimal.RequireFromString
	cases := map[string]string{
		ChangeRow("RELIANCE", d("3.2"), "₹1,284.50"):              "🟢 <b>RELIANCE</b> ▲ +3.20% · ₹1,284.50",
		ChangeRow("M&M", d("-0.854")):                             "🔴 <b>M&amp;M</b> ▼ −0.85%",
		ChangeRow("NIFTY 50", d("0.004"), "26,150.55", ""):        "⚪ <b>NIFTY 50</b> ▬ 0.00% · 26,150.55",
		ImpactRow("PINELABS", "negative", "medium (1–3%)"):        "🔴 <b>PINELABS</b> ▼ Negative · Medium (1–3%)",
		ImpactRow("LT", "positive", "large (>3%)"):                "🟢 <b>LT</b> ▲ Positive · Large (&gt;3%)",
		ImpactRow("TCS", "mixed", ""):                             "🟡 <b>TCS</b> ◆ Mixed",
		CallRow("INFY", "buy") + "|" + CallRow("X", "watch"):      "🟢 <b>INFY</b> ▲ <b>BUY</b>|🟡 <b>X</b> ◆ <b>WATCH</b>",
		CallRow("Y", "avoid", "🎯 40/100"):                         "🔴 <b>Y</b> ▼ <b>AVOID</b> · 🎯 40/100",
		BadgeHTML("buy") + BadgeHTML("avoid"):                     "🟢 <b>BUY</b>🔴 <b>AVOID</b>",
		ToneOfWord("Bullish").Dot() + ToneOfWord("hold").Dot():    "🟢🟡",
		ScoreDots(72) + "|" + ScoreDots(5) + "|" + ScoreDots(100): "●●●●○|○○○○○|●●●●●",
		Confidence(72, "AI: medium · NSE filing +10 & <x>"):       "🎯 <b>Confidence 72/100</b> ●●●●○\n<i>AI: medium · NSE filing +10 &amp; &lt;x&gt;</i>",
		Confidence(0, "x") + ConfidenceTag(0):                     "",
	}
	for got, want := range cases {
		if got != want {
			t.Errorf("got %q want %q", got, want)
		}
	}
	if v, why, ok := ParseConfidence("Confidence: 58/100 — AI: medium · 2 more sources +8"); !ok || v != 58 || why != "AI: medium · 2 more sources +8" {
		t.Fatalf("ParseConfidence = %d %q %v", v, why, ok)
	}
	if _, _, ok := ParseConfidence("Confidence is high"); ok {
		t.Fatal("ParseConfidence matched prose")
	}
}

func TestRupees(t *testing.T) {
	cases := map[string]string{
		"Pine Labs faces INR 73,30,76,811 tax demand": "Pine Labs faces ₹73.31 cr tax demand",
		"up 2.6% at Rs 1407.":                         "up 2.6% at ₹1,407.",
		"Rs. 2,50,000 penalty":                        "₹2.5 lakh penalty",
		"order worth Rs 5,000 crore":                  "order worth ₹5,000 crore",
		"₹4.9 lakh crore backlog":                     "₹4.9 lakh crore backlog",
		"Rs 12.50 dividend":                           "₹12.50 dividend",
		"$12-18 billion valuation, 3 INRs":            "$12-18 billion valuation, 3 INRs",
	}
	for in, want := range cases {
		if got := Rupees(in); got != want {
			t.Errorf("Rupees(%q) = %q want %q", in, got, want)
		}
	}
}

func TestFitHTMLAndBalancedSplit(t *testing.T) {
	short := "<b>hi</b> &amp; bye"
	if FitHTML(short, 100) != short {
		t.Fatal("short text changed")
	}
	long := "🔴 <b>X</b>\n<blockquote expandable>" + strings.Repeat("word &amp; <b>bold</b> ", 600) + "</blockquote>\n<i>footer</i>"
	got := FitHTML(long, MaxMessageLen)
	if u16len(got) > MaxMessageLen || !strings.Contains(got, "…") || !strings.HasSuffix(got, "</blockquote>") {
		t.Fatalf("fit: len %d, tail %q", u16len(got), got[len(got)-40:])
	}
	if len(openTags(got)) != 0 || strings.Count(got, "<b>") != strings.Count(got, "</b>") {
		t.Fatalf("unbalanced: %v", openTags(got))
	}
	if i := strings.LastIndex(got, "&"); i >= 0 && !strings.Contains(got[i:], ";") {
		t.Fatal("cut inside an entity")
	}
	// Split: an open blockquote is closed at the cut and reopened in the next part
	parts := Split(long, MaxMessageLen)
	if len(parts) < 2 {
		t.Fatalf("parts %d", len(parts))
	}
	for i, p := range parts {
		if u16len(p) > MaxMessageLen || len(openTags(p)) != 0 {
			t.Fatalf("part %d: len %d open %v", i, u16len(p), openTags(p))
		}
	}
	if !strings.HasPrefix(parts[1], "<blockquote expandable>") {
		t.Fatalf("blockquote not reopened: %q", parts[1][:40])
	}
}

func payload(title string, lines ...string) []byte {
	b, _ := json.Marshal(Payload{Title: title, Lines: lines})
	return b
}

func TestDigestLine(t *testing.T) {
	cases := []struct {
		kind, msg string
		p         []byte
		want      string
	}{
		{"news_impact", "", payload("PINELABS · Regulatory action / penalty", "Pine Labs faces INR 73,30,76,811 tax demand",
			"Impact: negative · medium (1–3%) · next session · confidence medium", "Confidence: 58/100 — AI: medium"),
			"🔴 <b>PINELABS</b> ▼ Pine Labs faces ₹73.31 cr tax demand · <i>negative, medium (1–3%)</i> · 🎯 58/100"},
		{"filing", "", payload("INFY · Quarterly results", "Results <Q2>", "On your review list · NSE filing, 1 Dec 18:00 IST"),
			"📄 <b>INFY</b> Results &lt;Q2&gt;"},
		{"news_impact", "", payload("PINELABS · Regulatory action / penalty", "Pine Labs tax demand",
			"Impact: negative · small (<1%) · next session · confidence low", "Confidence: 43/100 — AI: low",
			"What to do: HOLD — the hit is small", "Good time to buy more: Not now — signal Avoid"),
			"🔴 <b>PINELABS</b> ▼ Pine Labs tax demand · <i>negative, small (&lt;1%)</i> · 🎯 43/100 · 👉 HOLD"},
		{"news_impact", "", payload("LT · Credit rating", "CLSA picks L&T", "Impact: positive · medium (1–3%) · today · confidence medium",
			"What to do: WAIT & WATCH — x"),
			"🟢 <b>LT</b> ▲ CLSA picks L&amp;T · <i>positive, medium (1–3%)</i> · 👉 WAIT &amp; WATCH"},
		{"filing", "", payload("INFY · Quarterly results", "Results Q2", "What to do: WAIT & WATCH — no AI read on this yet"),
			"📄 <b>INFY</b> Results Q2 · 👉 WAIT &amp; WATCH"},
		{"news_pick", "", payload("News pick · TATAPOWER · BUY", "Order win / contract: Tata Power wins SJVN deal", "Confidence: 71/100 — x"),
			"🟢 <b>TATAPOWER</b> ▲ <b>BUY</b> · Tata Power wins SJVN deal · 🎯 71/100"},
		{"price_move", "", payload("INFY ▲ +5.20% today", "Price ₹1,234.00"), "🟢 <b>INFY</b> ▲ +5.20% today"},
		{"portfolio_move", "", payload("💼 Portfolio ▼ −2.10% today"), "🔴 <b>Portfolio</b> ▼ −2.10% today"},
		{"metal_move", "", payload("🪙 Gold 24K ▲ +1.60%"), "🟢 <b>Gold 24K</b> ▲ +1.60%"},
		{"week52", "", payload("M&M at a new 52-week low", "Price ₹900.00"), "🔴 <b>M&amp;M</b> ▼ New 52-week low"},
		{"nav_drop", "", payload("📉 Parag Parikh Flexi Cap NAV −2.30%"), "🔴 <b>Parag Parikh Flexi Cap</b> ▼ −2.30% · NAV drop"},
		{"signal_change", "", payload("INFY: signal Hold → Buy", "Strong momentum"), "🟢 <b>INFY</b> ▲ Signal Hold → <b>Buy</b>"},
		{"premarket", "", payload("Pre-market outlook: Negative — crude up"), "🔴 <b>Pre-market outlook</b> ▼ Negative · crude up"},
		{"target_price", "", payload("🎯 INFY hit your target ₹1,200.00", "Price ₹1,201.00"), "🎯 INFY hit your target ₹1,200.00 — Price ₹1,201.00"},
		{"generic", "", payload("Upcoming dividend: ITC", "ITC goes ex-dividend"), "💸 Upcoming dividend: ITC — ITC goes ex-dividend"},
		{"job_failure", "⚠️ PreBell: 1 job failed\n• x (go) — y", nil, "🚨 ⚠️ PreBell: 1 job failed"},
		{"generic", "Something <odd>\nmore", []byte(`{}`), "• Something &lt;odd&gt; — more"},
	}
	for _, c := range cases {
		if got := DigestLine(c.kind, c.msg, c.p); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.kind, got, c.want)
		}
	}
}

func TestAdviceLines(t *testing.T) {
	for _, c := range []struct {
		line, act, why string
		ok             bool
	}{
		{"What to do: HOLD — small hit — no action needed yet", "HOLD", "small hit — no action needed yet", true},
		{"What to do: REVIEW / REDUCE", "REVIEW / REDUCE", "", true},
		{"Watch: x", "", "", false},
	} {
		a, w, ok := ParseWhatToDo(c.line)
		if a != c.act || w != c.why || ok != c.ok {
			t.Errorf("ParseWhatToDo(%q) = %q %q %v", c.line, a, w, ok)
		}
	}
	if q, v, w, ok := ParseBuyTime("Good time to buy more: Yes, looks attractive — score 66/100"); !ok || q != "Good time to buy more" ||
		v != "Yes, looks attractive" || w != "score 66/100" {
		t.Errorf("ParseBuyTime %q %q %q", q, v, w)
	}
	if _, v, _, ok := ParseBuyTime("Good time to buy: Wait"); !ok || v != "Wait" {
		t.Errorf("ParseBuyTime bare %q", v)
	}
	for a, want := range map[string]Tone{"HOLD": ToneNeutral, "ADD ON DIPS": ToneUp, "BOOK PARTIAL PROFIT": ToneNeutral,
		"REVIEW / REDUCE": ToneDown, "CONSIDER BUYING": ToneUp, "WAIT & WATCH": ToneNeutral, "AVOID FOR NOW": ToneDown,
		"Yes, looks attractive": ToneUp, "Wait": ToneNeutral, "Not now": ToneDown, "something else": ToneNeutral} {
		if got := ActionTone(a); got != want {
			t.Errorf("ActionTone(%q) = %v want %v", a, got, want)
		}
	}
	if ActionTag("") != "" || ActionTag("WAIT & WATCH") != "👉 WAIT &amp; WATCH" {
		t.Error("ActionTag")
	}
}

func TestFormatAlertKinds(t *testing.T) {
	// signal change (Python producer) with the engine-added score line
	sig := payload("INFY: signal Hold → Buy", "Strong momentum <20d>", "Buy zone ₹1,500–₹1,560 (price ₹1,580.00)",
		"Main risk: valuation", "Confidence: 64/100 — signal · PreBell score 68/100 +7")
	text, _ := FormatAlertKind(Config{}, "signal_change", "normal", "x", sig)
	want := "🟢 <b>INFY</b> ▲ Signal Hold → <b>Buy</b>\n<i>Signal change</i>\n\n" +
		"🎯 <b>Confidence 64/100</b> ●●●○○\n<i>signal · PreBell score 68/100 +7</i>\n\n" +
		"• Strong momentum &lt;20d&gt;\n\n" +
		"📍 Buy zone ₹1,500–₹1,560 (price ₹1,580.00)\n⚠️ <b>Main risk:</b> Valuation"
	if text != want {
		t.Fatalf("signal\n%s\nwant\n%s", text, want)
	}
	// job failure from the message only (alerts.OutboxSender stores no payload)
	text, _ = FormatAlertKind(Config{}, "job_failure", "critical", "⚠️ PreBell: 2 jobs failed\n• bhavcopy (go) 3 Dec 18:05 — timeout <30s>\n• news (python)  — x\n… and 3 more", nil)
	want = "🚨 <b>PreBell: 2 jobs failed</b>\n<i>Admin notice · see job_run for details</i>\n\n" +
		"❌ <b>bhavcopy</b> · go · 3 Dec 18:05\n<code>timeout &lt;30s&gt;</code>\n❌ <b>news</b> · python\n<code>x</code>\n<i>… and 3 more</i>"
	if text != want {
		t.Fatalf("job failure\n%s\nwant\n%s", text, want)
	}
	// generic with several lines → bullets, title icon by prefix
	text, _ = FormatAlertKind(Config{}, "generic", "digest", "x", payload("Allocation drift above 5 pp", "Equity 70% vs 60%", "Debt 20% vs 30%"))
	if text != "⚖️ <b>Allocation drift above 5 pp</b>\n\n• Equity 70% vs 60%\n• Debt 20% vs 30%" {
		t.Fatalf("generic %q", text)
	}
	// a news card with the score line: score block, AI word not repeated in the subtitle
	ni := payload("JPL · Other", "Jio Platforms JV could unlock $12-18 billion",
		"Impact: positive · medium (1–3%) · today · confidence medium", "Confidence: 62/100 — AI: medium · 2 more sources +8 · Google News (minor outlet) -4",
		"You hold JPL · google_news, 3 Dec 11:12 IST")
	text, _ = FormatAlertKind(Config{}, "news_impact", "normal", "x", ni)
	want = "📰 <b>JPL</b>\n<i>You hold JPL · Google News · 3 Dec, 11:12 am</i>\n\n" +
		"<b>Jio Platforms JV could unlock $12-18 billion</b>\n\n" +
		"🟢 Impact: <b>Positive ▲ · Medium (1–3%)</b> · Today · Confidence Medium\n" +
		"🎯 Confidence score: <b>62/100</b> ●●●○○\n" +
		"<blockquote expandable><i>Score drivers — AI: medium · 2 more sources +8 · Google News (minor outlet) -4</i></blockquote>"
	if text != want {
		t.Fatalf("news card\n%s\nwant\n%s", text, want)
	}
	// a pre-rendered payload.html that is too long is cut to one valid message
	huge, _ := json.Marshal(Payload{HTML: "<b>" + strings.Repeat("x ", 5000) + "</b>"})
	text, _ = FormatAlertKind(Config{}, "premarket", "normal", "x", huge)
	if u16len(text) > MaxMessageLen || !strings.HasSuffix(text, "…</b>") {
		t.Fatalf("huge html len %d", u16len(text))
	}
}
