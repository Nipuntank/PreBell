package impact

import (
	"strings"
	"testing"
)

func f(v float64) *float64 { return &v }

// a stock that passes every "good time to buy" test: score 66, signal Buy, price in the buy zone,
// P/E below its 5y median, above the 200-DMA.
func goodStock() Snapshot {
	return Snapshot{ScoreTotal: f(66), Quality: f(70), Value: f(55), Growth: f(62), Momentum: f(35), Signal: "buy",
		BuyLow: f(95), BuyHigh: f(105), Price: f(100), High52: f(130), Low52: f(80), DMA200: f(90), Trend: "up",
		PE: f(20), PE5y: f(25), SectorPE: f(22)}
}

func with(s Snapshot, mod func(*Snapshot)) Snapshot { mod(&s); return s }

func TestAdviseRuleTable(t *testing.T) {
	smallW, bigW := Position{PnLPct: f(12), WeightPct: f(2)}, Position{PnLPct: f(12), WeightPct: f(14)}
	richProfit := Position{PnLPct: f(42), WeightPct: f(6)}
	wait := with(goodStock(), func(s *Snapshot) { s.Signal = "wait" })
	avoid := with(goodStock(), func(s *Snapshot) { s.Signal = "avoid" })
	hold := with(goodStock(), func(s *Snapshot) { s.Signal = "hold"; s.Price = f(120) }) // out of the zone
	stretchedDown := with(goodStock(), func(s *Snapshot) { s.Signal = "hold"; s.PE = f(45); s.Price = f(85) })
	stretched := with(goodStock(), func(s *Snapshot) { s.PE = f(33) })
	lowScore := with(goodStock(), func(s *Snapshot) { s.ScoreTotal = f(52) })
	zoneOnly := with(goodStock(), func(s *Snapshot) { s.Signal = "wait" }) // in the zone, signal Wait

	cases := []struct {
		name         string
		in           AdviceInputs
		action, buy  string
		reasonHas    []string
		buyReasonHas []string
	}{
		// ---- calm: no direction / low score / small move ----
		{"held, no analysis", AdviceInputs{Relation: RelHeld, Stock: goodStock()}, ActHold, BuyYes,
			[]string{"no AI read on this yet", "no action needed yet"}, []string{"PreBell score 66/100", "signal Buy"}},
		{"held, neutral", AdviceInputs{Relation: RelHeld, Direction: "neutral", Size: "large", Score: 80, Stock: hold}, ActHold, BuyWait,
			[]string{"the news is neutral", "no action needed yet"}, []string{"mixed:"}},
		{"held, mixed", AdviceInputs{Relation: RelHeld, Direction: "mixed", Size: "medium", Score: 60, Stock: hold}, ActHold, BuyWait, nil, nil},
		{"held, low score negative large", AdviceInputs{Relation: RelHeld, Direction: "negative", Size: "large", Score: 35, Stock: hold,
			Watch: "Monitor the appeal outcome."}, ActHold, BuyWait,
			[]string{"confidence is low (35/100)", "no action needed yet", "watch: monitor the appeal outcome"}, nil},
		{"held, unscored positive", AdviceInputs{Relation: RelHeld, Direction: "positive", Size: "large", Score: 0, Stock: goodStock()},
			ActHold, BuyYes, []string{"not scored yet"}, nil},
		{"held, small negative, signal avoid", AdviceInputs{Relation: RelHeld, Symbol: "PINELABS", Direction: "negative", Size: "small",
			Score: 43, Stock: avoid, Position: Position{PnLPct: f(5.3), WeightPct: f(0.4)}}, ActHold, BuyNotNow,
			[]string{"the hit is small (<1%)", "confidence 43/100", "signal Avoid", "you're up 5%", "PINELABS is under 1% of your portfolio"},
			[]string{"signal Avoid"}},
		{"starred, low score", AdviceInputs{Relation: RelStarred, Direction: "positive", Size: "large", Score: 39, Stock: goodStock()},
			ActWaitWatch, BuyYes, []string{"no action needed yet", "the stock itself looks attractive"}, nil},
		{"starred, small positive", AdviceInputs{Relation: RelStarred, Direction: "positive", Size: "small", Score: 90, Stock: goodStock()},
			ActWaitWatch, BuyYes, []string{"the boost is small (<1%)"}, nil},
		{"market, neutral", AdviceInputs{Relation: RelMarket, Direction: "neutral", Size: "medium", Score: 70, Stock: hold}, ActWaitWatch, BuyWait, nil, nil},

		// ---- held, negative ----
		{"held, large negative, score 55", AdviceInputs{Relation: RelHeld, Direction: "negative", Size: "large", Score: 55, Stock: goodStock()},
			ActReviewReduce, BuyNotNow, []string{"a large (>3%) hit", "review the position"}, []string{"negative news (confidence 55/100)"}},
		{"held, large negative, score 54", AdviceInputs{Relation: RelHeld, Direction: "negative", Size: "large", Score: 54, Stock: hold},
			ActHold, BuyWait, []string{"not serious enough to sell on"}, nil},
		{"held, medium negative, score 70", AdviceInputs{Relation: RelHeld, Direction: "negative", Size: "medium", Score: 70, Stock: hold},
			ActReviewReduce, BuyNotNow, nil, []string{"negative news (confidence 70/100)"}},
		{"held, medium negative 50 + signal wait agrees", AdviceInputs{Relation: RelHeld, Direction: "negative", Size: "medium", Score: 50, Stock: wait},
			ActReviewReduce, BuyNotNow, nil, nil},
		{"held, medium negative 50 + signal avoid agrees", AdviceInputs{Relation: RelHeld, Direction: "negative", Size: "medium", Score: 50, Stock: avoid},
			ActReviewReduce, BuyNotNow, nil, []string{"signal Avoid"}},
		{"held, medium negative 60, signal buy", AdviceInputs{Relation: RelHeld, Direction: "negative", Size: "medium", Score: 60, Stock: goodStock()},
			ActHold, BuyNotNow, []string{"not serious enough to sell on"}, []string{"negative news (confidence 60/100)"}},
		{"held, medium negative 45, signal buy", AdviceInputs{Relation: RelHeld, Direction: "negative", Size: "medium", Score: 45, Stock: goodStock()},
			ActHold, BuyWait, nil, nil},

		// ---- held, positive ----
		{"held, add on dips", AdviceInputs{Relation: RelHeld, Symbol: "LT", Direction: "positive", Size: "medium", Score: 78, Stock: goodStock(), Position: smallW},
			ActAddOnDips, BuyYes, []string{"a medium (1–3%) boost", "confidence 78/100", "signal Buy", "LT is 2% of your portfolio", "you could add on dips"},
			[]string{"price inside the buy zone", "P/E below its usual", "above the 200-DMA"}},
		{"held, strong but weight 14%", AdviceInputs{Relation: RelHeld, Direction: "positive", Size: "large", Score: 80, Stock: goodStock(), Position: bigW},
			ActHold, BuyYes, []string{"not strong enough to add on"}, nil},
		{"held, strong but weight unknown", AdviceInputs{Relation: RelHeld, Direction: "positive", Size: "large", Score: 80, Stock: goodStock()},
			ActHold, BuyYes, nil, nil},
		{"held, strong but signal wait (zone only)", AdviceInputs{Relation: RelHeld, Direction: "positive", Size: "large", Score: 80, Stock: zoneOnly, Position: smallW},
			ActHold, BuyYes, nil, nil},
		{"held, strong but score 69", AdviceInputs{Relation: RelHeld, Direction: "positive", Size: "medium", Score: 69, Stock: goodStock(), Position: smallW},
			ActHold, BuyYes, nil, nil},
		{"held, strong but stretched", AdviceInputs{Relation: RelHeld, Direction: "positive", Size: "medium", Score: 80, Stock: stretched, Position: smallW},
			ActHold, BuyWait, nil, []string{"P/E stretched"}},
		{"held, book partial profit", AdviceInputs{Relation: RelHeld, Direction: "positive", Size: "large", Score: 60, Stock: hold, Position: richProfit},
			ActBookProfit, BuyWait, []string{"you're up 42%", "book part of the gain"}, nil},
		{"held, big spike but only up 12%", AdviceInputs{Relation: RelHeld, Direction: "positive", Size: "large", Score: 60, Stock: hold, Position: smallW},
			ActHold, BuyWait, nil, nil},
		{"held, big spike, up 42% but buy verdict yes → no booking", AdviceInputs{Relation: RelHeld, Direction: "positive", Size: "large", Score: 60,
			Stock: goodStock(), Position: richProfit}, ActHold, BuyYes, nil, nil},

		// ---- starred / market, negative ----
		{"starred, medium negative", AdviceInputs{Relation: RelStarred, Direction: "negative", Size: "medium", Score: 45, Stock: goodStock()},
			ActAvoidForNow, BuyNotNow, []string{"avoid buying for now"}, []string{"negative news (confidence 45/100)"}},
		{"starred, small negative, signal wait", AdviceInputs{Relation: RelStarred, Direction: "negative", Size: "small", Score: 60, Stock: wait},
			ActWaitWatch, BuyNotNow, []string{"the hit is small"}, nil},
		{"market, large negative", AdviceInputs{Relation: RelMarket, Direction: "negative", Size: "large", Score: 41, Stock: hold},
			ActAvoidForNow, BuyNotNow, nil, nil},

		// ---- starred / market, positive ----
		{"starred, consider buying", AdviceInputs{Relation: RelStarred, Direction: "positive", Size: "medium", Score: 65, Stock: goodStock()},
			ActConsiderBuy, BuyYes, []string{"you could consider buying"}, nil},
		{"starred, consider buying above zone", AdviceInputs{Relation: RelStarred, Direction: "positive", Size: "large", Score: 75,
			Stock: with(goodStock(), func(s *Snapshot) { s.Price = f(110); s.BuyLow, s.BuyHigh = f(80), f(100) })},
			ActConsiderBuy, BuyYes, []string{"ideally near the buy zone"}, []string{"10% above the buy zone"}},
		{"starred, score 64", AdviceInputs{Relation: RelStarred, Direction: "positive", Size: "medium", Score: 64, Stock: goodStock()},
			ActWaitWatch, BuyYes, []string{"not strong enough to buy on this news alone"}, nil},
		{"starred, PreBell score 52", AdviceInputs{Relation: RelStarred, Direction: "positive", Size: "medium", Score: 80, Stock: lowScore},
			ActWaitWatch, BuyWait, nil, []string{"mixed:", "PreBell score 52/100"}},
		{"starred, signal hold out of zone", AdviceInputs{Relation: RelStarred, Direction: "positive", Size: "medium", Score: 80, Stock: hold},
			ActWaitWatch, BuyWait, nil, []string{"14% above the buy zone"}},
		{"market, positive", AdviceInputs{Relation: RelMarket, Direction: "positive", Size: "medium", Score: 55, Stock: hold},
			ActWaitWatch, BuyWait, []string{"an idea to research"}, nil},

		// ---- buy verdict: Not now triggers ----
		{"very stretched and below 200-DMA", AdviceInputs{Relation: RelStarred, Direction: "positive", Size: "small", Score: 60, Stock: stretchedDown},
			ActWaitWatch, BuyNotNow, nil, []string{"P/E very stretched while below the 200-DMA"}},
		{"very stretched vs sector, trend down, no DMA", AdviceInputs{Relation: RelHeld, Stock: Snapshot{PE: f(125), SectorPE: f(18), Trend: "down", Signal: "hold"}},
			ActHold, BuyNotNow, nil, nil},
		{"no data at all", AdviceInputs{Relation: RelStarred}, ActWaitWatch, BuyWait, nil, []string{"not enough data"}},
	}
	for _, c := range cases {
		got := Advise(c.in)
		if got.Action != c.action || got.Buy != c.buy {
			t.Errorf("%s: got %s / %s, want %s / %s (%s | %s)", c.name, got.Action, got.Buy, c.action, c.buy, got.Reason, got.BuyReason)
			continue
		}
		for _, w := range c.reasonHas {
			if !strings.Contains(got.Reason, w) {
				t.Errorf("%s: reason %q lacks %q", c.name, got.Reason, w)
			}
		}
		for _, w := range c.buyReasonHas {
			if !strings.Contains(got.BuyReason, w) {
				t.Errorf("%s: buy reason %q lacks %q", c.name, got.BuyReason, w)
			}
		}
		if got.Held != (c.in.Relation == RelHeld) {
			t.Errorf("%s: held %v", c.name, got.Held)
		}
	}
}

// The two answers can never contradict, whatever the inputs.
func TestAdviseNeverContradicts(t *testing.T) {
	stocks := []Snapshot{goodStock(), {}, with(goodStock(), func(s *Snapshot) { s.Signal = "avoid" }),
		with(goodStock(), func(s *Snapshot) { s.Signal = "wait" }), with(goodStock(), func(s *Snapshot) { s.PE = f(60); s.Price = f(80) }),
		with(goodStock(), func(s *Snapshot) { s.ScoreTotal = f(40) })}
	positions := []Position{{}, {PnLPct: f(50), WeightPct: f(3)}, {PnLPct: f(-20), WeightPct: f(25)}}
	n := 0
	for _, rel := range []string{RelHeld, RelStarred, RelMarket} {
		for _, dir := range []string{"", "positive", "negative", "neutral", "mixed"} {
			for _, size := range []string{"", "small", "medium", "large"} {
				for score := 0; score <= 95; score += 5 {
					for _, st := range stocks {
						for _, pos := range positions {
							a := Advise(AdviceInputs{Relation: rel, Direction: dir, Size: size, Score: score, Stock: st, Position: pos})
							n++
							bad := false
							switch a.Action {
							case ActReviewReduce, ActAvoidForNow:
								bad = a.Buy != BuyNotNow
							case ActAddOnDips, ActConsiderBuy:
								bad = a.Buy != BuyYes
							case ActBookProfit:
								bad = a.Buy == BuyYes
							}
							held := rel == RelHeld
							switch a.Action {
							case ActHold, ActAddOnDips, ActBookProfit, ActReviewReduce:
								bad = bad || !held
							default:
								bad = bad || held
							}
							if (score < 40 || size == "small" || (dir != "positive" && dir != "negative")) && a.Action != ActHold && a.Action != ActWaitWatch {
								bad = true // low confidence / no direction / small move is always the calm option
							}
							if bad {
								t.Fatalf("%s %s %s %d %+v %+v → %s / %s", rel, dir, size, score, st, pos, a.Action, a.Buy)
							}
							if a.Reason == "" || a.BuyReason == "" || len(a.Lines()) < 2 {
								t.Fatalf("empty reason: %+v", a)
							}
						}
					}
				}
			}
		}
	}
	if n < 10000 {
		t.Fatal(n)
	}
}

func TestStockCheckAndLines(t *testing.T) {
	pine := Snapshot{ScoreTotal: f(39.4), Quality: f(13.87), Value: f(18.73), Growth: f(79.34), Momentum: f(53.59), Signal: "avoid",
		BuyLow: f(60.43), BuyHigh: f(71.09), Price: f(173.41), High52: f(254.06), Low52: f(134.73), DMA200: f(167.38), PE: f(124.54), SectorPE: f(18.49)}
	want := "PreBell score 39/100 (strong growth 79, weak quality 14) · Signal Avoid, buy zone ₹60.43–₹71.09 · ₹173.41 (32% below 52w high) · " +
		"above 200-DMA · P/E 125 vs sector 18 → well above sector"
	if got := StockCheck(pine); got != want {
		t.Fatalf("stock check\n%s\nwant\n%s", got, want)
	}
	lt := Snapshot{ScoreTotal: f(53.17), Quality: f(52), Value: f(27), Growth: f(62), Momentum: f(77), Signal: "wait", BuyLow: f(2239.55),
		BuyHigh: f(2634.76), Price: f(4130), High52: f(4440), Low52: f(3288), DMA200: f(3953.68), PE: f(31.8), PE5y: f(36.81)}
	want = "PreBell score 53/100 (strong momentum 77, weak value 27) · Signal Wait, buy zone ₹2,240–₹2,635 · ₹4,130 (7% below 52w high) · " +
		"above 200-DMA · P/E 32 vs 5y median 37 → cheaper than usual"
	if got := StockCheck(lt); got != want {
		t.Fatalf("stock check\n%s\nwant\n%s", got, want)
	}
	if StockCheck(Snapshot{}) != "" || StockCheck(Snapshot{Price: f(100), High52: f(101)}) != "₹100.00 (near 52w high)" ||
		StockCheck(Snapshot{Price: f(100), High52: f(200), Low52: f(98)}) != "₹100.00 (near 52w low)" {
		t.Fatal("stock check edge cases")
	}
	a := Advise(AdviceInputs{Symbol: "PINELABS", Relation: RelHeld, Direction: "negative", Size: "small", Score: 43, Stock: pine,
		Watch: "Monitor company disclosures for the appeal status."})
	lines := a.Lines()
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "What to do: HOLD — the hit is small (<1%), confidence 43/100 and signal Avoid — no action needed yet; watch: monitor") ||
		lines[1] != "Stock check: "+StockCheck(pine) || lines[2] != "Good time to buy more: Not now — signal Avoid" {
		t.Fatalf("lines %q", lines)
	}
	s := Advise(AdviceInputs{Relation: RelStarred, Stock: Snapshot{}})
	if l := s.Lines(); len(l) != 2 || !strings.HasPrefix(l[1], "Good time to buy: Wait") {
		t.Fatalf("starred lines %q", l)
	}
}

func TestInsertAdvice(t *testing.T) {
	add := []string{"What to do: HOLD", "Good time to buy: Wait"}
	got := InsertAdvice([]string{"h", "Impact: x", "Confidence: 50/100 — y", "summary"}, add)
	if strings.Join(got, "|") != "h|Impact: x|Confidence: 50/100 — y|What to do: HOLD|Good time to buy: Wait|summary" {
		t.Fatal(got)
	}
	got = InsertAdvice([]string{"h", "Impact: x", "summary"}, add)
	if strings.Join(got, "|") != "h|Impact: x|What to do: HOLD|Good time to buy: Wait|summary" {
		t.Fatal(got)
	}
	got = InsertAdvice([]string{"h", "body", "You hold X · NSE filing, 1 Dec 18:00 IST"}, add)
	if strings.Join(got, "|") != "h|What to do: HOLD|Good time to buy: Wait|body|You hold X · NSE filing, 1 Dec 18:00 IST" {
		t.Fatal(got)
	}
	al := Alert{Message: "old", Payload: map[string]any{"title": "X · News", "lines": []string{"h", "Impact: x"}}}.WithAdvice(&Advice{Action: ActHold, Buy: BuyWait})
	if al.Message != "X · News\nh\nImpact: x\nWhat to do: HOLD\nGood time to buy: Wait" {
		t.Fatalf("%q", al.Message)
	}
}
