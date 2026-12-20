package newspicks

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"prebell/api/internal/impact"
)

var ist, _ = time.LoadLocation("Asia/Kolkata")

func cand(id int64, inst int64, ev string, imp int) Candidate {
	return Candidate{Kind: "news", ID: id, InstrumentID: inst, Symbol: "SYM", EventType: ev, Importance: imp, MCap: "large",
		Nifty500: true, Listed: true, Companies: 1, PublishedAt: time.Date(2026, 12, 4, 7, 0, 0, 0, ist)}
}

func TestEligiblePreFilter(t *testing.T) {
	now := time.Date(2026, 12, 4, 8, 0, 0, 0, ist)
	ok := cand(1, 10, "results", 4)
	if e, _ := Eligible(ok, now, 18*time.Hour); !e {
		t.Fatal("large-cap results must be eligible")
	}
	cases := map[string]func(*Candidate){
		"dividend never":       func(c *Candidate) { c.EventType = "dividend" },
		"other never":          func(c *Candidate) { c.EventType = "other" },
		"low importance":       func(c *Candidate) { c.EventType, c.Importance = "order_win", 2 },
		"illiquid small cap":   func(c *Candidate) { c.MCap, c.Nifty500 = "small", false },
		"not a stock":          func(c *Candidate) { c.Listed = false },
		"too old":              func(c *Candidate) { c.PublishedAt = now.Add(-19 * time.Hour) },
		"group story":          func(c *Candidate) { c.Companies = 5 },
		"BSE copy (duplicate)": func(c *Candidate) { c.DupFiling = true },
		"already picked today": func(c *Candidate) { c.PickedToday = true },
	}
	for name, mut := range cases {
		c := ok
		mut(&c)
		if e, why := Eligible(c, now, 18*time.Hour); e {
			t.Errorf("%s: eligible", name)
		} else if (name == "BSE copy (duplicate)" || name == "already picked today") && why != "duplicate" {
			t.Errorf("%s: reason %q", name, why)
		}
	}
	// guidance / business update qualifies at its rule importance (2); mid cap outside Nifty 500 is liquid
	g := cand(2, 11, "business_update", 2)
	g.MCap, g.Nifty500 = "mid", false
	if e, _ := Eligible(g, now, 18*time.Hour); !e {
		t.Fatal("business update should qualify")
	}
}

func TestPlanRunCaps(t *testing.T) {
	cfg := Config{DailyCap: 4, PerRun: 2, PerUserDaily: 5, MaxAge: 18 * time.Hour}
	var cs []Candidate
	for i := int64(1); i <= 6; i++ {
		cs = append(cs, cand(i, 100+i, "order_win", 3))
	}
	cs[5].Importance = 5 // ranked first
	reuse := cand(7, 200, "results", 3)
	reuse.HasImpact = true             // free: ranked before everything, never counts
	same := cand(8, 106, "results", 3) // second story on the top stock this run → later
	cs = append(cs, reuse, same)

	acts := map[int64]string{}
	for _, s := range PlanRun(cs, 1, cfg) {
		acts[s.C.ID] = s.Act
	}
	if acts[7] != ActReuse || acts[6] != ActAI || acts[8] != ActLater {
		t.Fatalf("acts %v", acts)
	}
	ai, later, capped := 0, 0, 0
	for _, a := range acts {
		switch a {
		case ActAI:
			ai++
		case ActLater:
			later++
		case ActCapped:
			capped++
		}
	}
	if ai != 2 || capped != 0 || later != 5 { // used 1 + 2 now = 3 < 4: the per-run cap (2) defers the rest, nothing capped
		t.Fatalf("ai %d capped %d later %d: %v", ai, capped, later, acts)
	}
	// daily cap reached: everything that needs AI is capped, reuse still works
	acts = map[int64]string{}
	for _, s := range PlanRun(cs, 4, cfg) {
		acts[s.C.ID] = s.Act
	}
	if acts[7] != ActReuse || acts[6] != ActCapped || acts[1] != ActCapped {
		t.Fatalf("capped run %v", acts)
	}
}

func TestMaterialSuggestionHorizon(t *testing.T) {
	a := impact.Analysis{Direction: "positive", Size: "medium", Confidence: "high"}
	if !Material(a) || Suggestion(a) != "buy" {
		t.Fatal("positive/medium/high → material buy")
	}
	a.Confidence = "medium"
	if Suggestion(a) != "watch" {
		t.Fatal("positive medium confidence → watch")
	}
	for _, x := range []impact.Analysis{
		{Direction: "positive", Size: "small", Confidence: "high"},
		{Direction: "negative", Size: "large", Confidence: "low"},
		{Direction: "neutral", Size: "large", Confidence: "high"},
	} {
		if Material(x) {
			t.Errorf("not material: %+v", x)
		}
	}
	if Suggestion(impact.Analysis{Direction: "negative"}) != "avoid" || Suggestion(impact.Analysis{Direction: "mixed", Confidence: "high"}) != "watch" {
		t.Fatal("suggestion rule")
	}
	today := time.Date(2026, 12, 4, 0, 0, 0, 0, ist)
	if Horizon("next_session", impact.Session{NextSession: today}, today) != "today" ||
		Horizon("next_session", impact.Session{NextSession: today.AddDate(0, 0, 3)}, today) != "tomorrow" ||
		Horizon("long_term", impact.Session{}, today) != "weeks" || Horizon("today", impact.Session{}, today) != "today" {
		t.Fatal("horizon mapping")
	}
}

func TestRecipientsDedupeAndCap(t *testing.T) {
	ids := []uuid.UUID{uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()}
	rs := []Recipient{
		{UserID: ids[0], Linked: true, OptedIn: true},                      // gets it
		{UserID: ids[1], Linked: true, OptedIn: false},                     // opted out
		{UserID: ids[2], Linked: true, OptedIn: true, Watcher: true},       // holds/starred → regular impact alert
		{UserID: ids[3], Linked: true, OptedIn: true, GotStoryAlert: true}, // already alerted on this story
		{UserID: ids[4], Linked: true, OptedIn: true, SentToday: 5},        // daily cap
		{UserID: ids[5], Linked: false, OptedIn: true},                     // not linked
	}
	got := Recipients(rs, 5)
	if len(got) != 1 || got[0] != ids[0] {
		t.Fatalf("recipients %v", got)
	}
}

func TestStateKeepsAICalls(t *testing.T) {
	m := map[itemKey]string{}
	k := itemKey{"news", 1}
	setState(m, k, "ai_not_material")
	setState(m, k, "reused_picked") // a free pick on the other company must not hide the AI call
	if m[k] != "ai_not_material" {
		t.Fatal(m[k])
	}
	setState(m, k, "ai_picked")
	if m[k] != "ai_picked" {
		t.Fatal(m[k])
	}
}

func TestBuildAlert(t *testing.T) {
	c := cand(1, 10, "order_win", 3)
	c.Symbol, c.Title, c.Source = "LT", "L&T wins ₹5,000 cr <order>", "NSE"
	p := 3500.5
	good := impact.Snapshot{ScoreTotal: fp(66), Signal: "buy", BuyLow: fp(3400), BuyHigh: fp(3600), Price: fp(3500.5), DMA200: fp(3300)}
	an := impact.Analysis{Direction: "positive", Size: "medium", Confidence: "high", Summary: "Order is 2% of backlog",
		Why: []string{"Backlog ₹4.9 lakh cr"}}
	call, adv := PickAdvice(an, c.Symbol, good) // unscored: never more than watch
	msg, pl := BuildAlert(c, an, call, adv, "today", &p, ist)
	if call != "watch" || pl.Title != "News pick · LT · WATCH" || !strings.Contains(msg, "Price at pick: ₹3,500.50") || pl.Lines[len(pl.Lines)-1] != Disclaimer {
		t.Fatalf("alert %q %+v", msg, pl)
	}
	// Telegram message (docs/telegram.md §8): the shared NewsCard — the pick's call is the What to do line
	c.URL = "https://example.com/a?x=1&y=2"
	sc := impact.ConfidenceScore(impact.ScoreInputs{Kind: impact.ScorePick, AIConfidence: "high", Direction: "positive",
		Source: impact.SourceExchange, SourceLabel: "NSE filing", Signal: "buy"})
	an.Score, an.Why = &sc, []string{"backlog ₹4.9 lakh cr"}
	call, adv = PickAdvice(an, c.Symbol, good)
	_, pl = BuildAlert(c, an, call, adv, "today", &p, ist)
	want := "🔔 <b>LT · Order win / contract</b>\n" +
		"<i>News pick · Market-wide pick · NSE · 4 Dec, 7:00 am</i>\n\n" +
		"<b>L&amp;T wins ₹5,000 cr &lt;order&gt;</b>\n\n" +
		"🟢 Impact: <b>Positive ▲ · Medium (1–3%)</b> · Today · Confidence High\n" +
		"🎯 Confidence score: <b>93/100</b> ●●●●●\n" +
		"👉 <b>What to do:</b> 🟢 <b>CONSIDER BUYING</b> — a medium (1–3%) boost, confidence 93/100 and signal Buy — you could consider buying\n" +
		"📊 <b>Stock check:</b> PreBell score 66/100 · Signal Buy, buy zone ₹3,400–₹3,600 · ₹3,501 · above 200-DMA\n" +
		"⏱️ <b>Good time to buy?</b> 🟢 <b>Yes, looks attractive</b> — PreBell score 66/100, signal Buy, price inside the buy zone and above the 200-DMA\n" +
		"<blockquote expandable><b>Why it matters for LT:</b> Order is 2% of backlog\n" +
		"• Backlog ₹4.9 lakh cr\n" +
		"<i>Score drivers — AI: high · NSE filing +10 · signal Buy agrees +8</i></blockquote>\n" +
		"💰 Price at pick <b>₹3,500.50</b>\n" +
		"<a href=\"https://example.com/a?x=1&amp;y=2\">Read article</a>\n" +
		"<i>" + Disclaimer + "</i>"
	if call != "buy" || pl.HTML != want {
		t.Fatalf("html (%s)\n%s\nwant\n%s", call, pl.HTML, want)
	}
	if strings.Count(pl.HTML, "📌") != 0 || strings.Count(pl.HTML, "What to do") != 1 {
		t.Fatal("one call per card")
	}
	// a negative pick: AVOID FOR NOW, Not now; a medium-confidence positive is capped at watch even on an attractive stock
	neg := impact.Analysis{Direction: "negative", Size: "large", Confidence: "low", Score: &impact.Score{Value: 45}}
	call, adv = PickAdvice(neg, c.Symbol, good)
	_, negPl := BuildAlert(c, neg, call, adv, "weeks", nil, ist)
	if call != "avoid" || !strings.Contains(negPl.HTML, "🔴 Impact: <b>Negative ▼ · Large (&gt;3%)</b> · Next few weeks · Confidence Low") ||
		!strings.Contains(negPl.HTML, "👉 <b>What to do:</b> 🔴 <b>AVOID FOR NOW</b>") || !strings.Contains(negPl.HTML, "⏱️ <b>Good time to buy?</b> 🔴 <b>Not now</b>") ||
		strings.Contains(negPl.HTML, "Price at pick") || negPl.Title != "News pick · LT · AVOID" {
		t.Fatalf("negative pick html:\n%s", negPl.HTML)
	}
	med := impact.Analysis{Direction: "positive", Size: "large", Confidence: "medium", Score: &impact.Score{Value: 80}}
	if call, adv = PickAdvice(med, c.Symbol, good); call != "watch" || adv.Action != impact.ActWaitWatch || adv.Buy != impact.BuyYes ||
		!strings.Contains(adv.Reason, "not high enough for a buy call") {
		t.Fatalf("medium-confidence pick %s %+v", call, adv)
	}
	// a stored call that disagrees with fresh advice (RenderPick) keeps the call, drops the advice
	_, old := BuildAlert(c, an, "watch", adv, "today", nil, ist)
	if !strings.Contains(old.HTML, "👉 <b>What to do:</b> 🟡 <b>WAIT &amp; WATCH</b>") {
		t.Fatalf("stored call:\n%s", old.HTML)
	}
	// payload text is plain: the Phase 3 formatter escapes it
	if !strings.Contains(pl.Lines[0], "<order>") || len(pl.Buttons) != 4 || pl.Lines[2] != "Confidence: 93/100 — AI: high · NSE filing +10 · signal Buy agrees +8" ||
		!strings.HasPrefix(pl.Lines[3], "What to do: CONSIDER BUYING — ") {
		t.Fatalf("payload %+v", pl)
	}
	if ActionOf("buy") != impact.ActConsiderBuy || ActionOf("avoid") != impact.ActAvoidForNow || ActionOf("watch") != impact.ActWaitWatch ||
		CallOf(impact.ActConsiderBuy) != "buy" || CallOf(impact.ActAvoidForNow) != "avoid" || CallOf(impact.ActHold) != "watch" {
		t.Fatal("call ↔ action")
	}
}

func fp(v float64) *float64 { return &v }
