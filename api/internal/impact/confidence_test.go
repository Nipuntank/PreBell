package impact

import (
	"testing"
)

func fp(f float64) *float64 { return &f }

func TestConfidenceScore(t *testing.T) {
	cases := []struct {
		name string
		in   ScoreInputs
		want int
		why  string
	}{
		{"bare medium", ScoreInputs{Kind: ScoreImpact, AIConfidence: "medium", Direction: "negative"}, 55, "AI: medium"},
		{"low, aggregator", ScoreInputs{Kind: ScoreImpact, AIConfidence: "low", Direction: "positive", Source: SourceAggregator, SourceLabel: "scanx.trade"},
			31, "AI: low · scanx.trade (minor outlet) −4"},
		{"filing + corroboration + agreeing signal", ScoreInputs{Kind: ScoreImpact, AIConfidence: "medium", Direction: "positive",
			Source: SourceExchange, SourceLabel: "NSE filing", Corroborating: 2, Signal: "accumulate"},
			81, "AI: medium · NSE filing +10 · 2 more sources +8 · signal Accumulate agrees +8"},
		{"corroboration caps at +12, contradiction at −16", ScoreInputs{Kind: ScoreImpact, AIConfidence: "high", Direction: "negative",
			Corroborating: 5, Contradicting: 3}, 71, "AI: high · 3 opposite calls −16 · 5 more sources +12"},
		{"signal disagrees, wait counts half", ScoreInputs{Kind: ScoreImpact, AIConfidence: "medium", Direction: "positive", Signal: "wait"},
			51, "AI: medium · signal Wait disagrees −4"},
		{"neutral call takes no direction points", ScoreInputs{Kind: ScorePick, AIConfidence: "medium", Direction: "mixed", Signal: "buy",
			ScoreTotal: fp(90)}, 55, "AI: medium"},
		{"impact ignores score_daily", ScoreInputs{Kind: ScoreImpact, AIConfidence: "medium", Direction: "positive", ScoreTotal: fp(90)}, 55, "AI: medium"},
		{"pick uses score_daily ±6", ScoreInputs{Kind: ScorePick, AIConfidence: "high", Direction: "negative", ScoreTotal: fp(20), Signal: "avoid"},
			89, "AI: high · signal Avoid agrees +8 · PreBell score 20/100 +6"},
		{"track record needs 10 samples", ScoreInputs{Kind: ScoreImpact, AIConfidence: "medium", Direction: "positive", HitN: 9, HitCorrect: 9}, 55, "AI: medium"},
		{"track record shrunk", ScoreInputs{Kind: ScoreImpact, AIConfidence: "medium", Direction: "positive", HitN: 40, HitCorrect: 30, HitLabel: "order win calls"},
			65, "AI: medium · order win calls right 75% (n=40) +10"}, // (30+10)/(40+20) = 0.667 → +10
		{"bad track record, capped", ScoreInputs{Kind: ScoreImpact, AIConfidence: "medium", Direction: "positive", HitN: 1000, HitCorrect: 0},
			43, "AI: medium · past calls right 0% (n=1000) −12"},
		{"signal kind: score ±12", ScoreInputs{Kind: ScoreSignal, Direction: "positive", ScoreTotal: fp(80), Signal: "buy"},
			62, "rule-based signal · PreBell score 80/100 +12"},
		{"clamped high", ScoreInputs{Kind: ScorePick, AIConfidence: "high", Direction: "positive", Source: SourceExchange, Corroborating: 3,
			Signal: "buy", ScoreTotal: fp(100), HitN: 100, HitCorrect: 100}, 95, ""},
		{"clamped low", ScoreInputs{Kind: ScoreImpact, AIConfidence: "low", Direction: "positive", Source: SourceWeb, Contradicting: 2,
			Signal: "avoid", HitN: 100, HitCorrect: 0}, 5, ""},
	}
	for _, c := range cases {
		got := ConfidenceScore(c.in)
		if got.Value != c.want || (c.why != "" && got.Why != c.why) {
			t.Errorf("%s: got %d %q, want %d %q", c.name, got.Value, got.Why, c.want, c.why)
		}
		if got.Parts[0].Points == 0 {
			t.Errorf("%s: base part missing: %+v", c.name, got.Parts)
		}
	}
	s := ConfidenceScore(ScoreInputs{Kind: ScoreImpact, AIConfidence: "medium", Direction: "positive", Source: SourceMajor, SourceLabel: "Moneycontrol"})
	if s.Line() != "Confidence: 59/100 — AI: medium · Moneycontrol +4" {
		t.Fatalf("line %q", s.Line())
	}
}

func TestSourceClassAndDirections(t *testing.T) {
	cases := [][4]string{
		{"filing", "NSE", "", SourceExchange + "|NSE filing"},
		{"news", "moneycontrol", "", SourceMajor + "|Moneycontrol"},
		{"news", "google_news", "CNBC TV18", SourceMajor + "|CNBC TV18"},
		{"news", "google_news", "scanx.trade", SourceAggregator + "|scanx.trade"},
		{"news", "google_news", "Moneycontrol.com", SourceMajor + "|Moneycontrol.com"},
		{"news", "google_news", "https://www.fintechbiznews.com/", SourceAggregator + "|fintechbiznews.com"},
		{"news", "google_news", "", SourceAggregator + "|Google News"},
		{"news", "web_search", "", SourceWeb + "|web search"},
		{"news", "odd", "", "|"},
	}
	for _, c := range cases {
		cl, l := SourceClass(c[0], c[1], c[2])
		if cl+"|"+l != c[3] {
			t.Errorf("SourceClass(%q,%q,%q) = %s|%s", c[0], c[1], c[2], cl, l)
		}
	}
	if SignalDirection("accumulate") != "positive" || SignalDirection("wait") != "negative" || SignalDirection("hold") != "neutral" ||
		CallDirection("buy") != "positive" || CallDirection("watch") != "neutral" || CallDirection("avoid") != "negative" {
		t.Fatal("directions")
	}
}
