package premarket

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"prebell/api/internal/jobrun"
	"prebell/api/internal/llm"
	"prebell/api/internal/telegram"
)

func day(s string) time.Time {
	t, _ := time.Parse("2006-01-02", s)
	return t
}

func levelByKey(ls []Level, k string) (float64, bool) {
	for _, l := range ls {
		if l.Key == k {
			return l.Value, true
		}
	}
	return 0, false
}

// Levels are computed from the bars, never from the model.
func TestComputeLevelsFromPrices(t *testing.T) {
	var bars []Bar
	for i := 0; i < 25; i++ { // flat 24,000 market with a ±100 range ...
		bars = append(bars, Bar{Date: day("2026-11-01").AddDate(0, 0, i), High: 24100, Low: 23900, Close: 24000})
	}
	bars[10].High = 24900 // ... one spike 15 sessions ago (inside 20d, outside 5d)
	bars[len(bars)-1] = Bar{Date: day("2026-12-03"), High: 24300, Low: 24000, Close: 24210}
	ls := ComputeLevels(bars)
	p := (24300.0 + 24000 + 24210) / 3 // 24170
	want := map[string]float64{
		"pivot": r2(p), "r1": r2(2*p - 24000), "s1": r2(2*p - 24300), "r2": r2(p + 300), "s2": r2(p - 300),
		"prev_high": 24300, "prev_low": 24000, "high_5d": 24300, "low_5d": 23900, "high_20d": 24900, "low_20d": 23900,
	}
	for k, v := range want {
		got, ok := levelByKey(ls, k)
		if !ok || got != v {
			t.Errorf("%s = %v (ok %v), want %v", k, got, ok, v)
		}
	}
	for i := 1; i < len(ls); i++ {
		if ls[i].Value < ls[i-1].Value {
			t.Fatal("levels not sorted")
		}
	}
	// close-only source: high/low fall back to the close
	ls = ComputeLevels([]Bar{{Close: 100}, {Close: 102}, {Close: 101}})
	if v, _ := levelByKey(ls, "prev_high"); v != 101 {
		t.Fatalf("close-only prev_high %v", v)
	}
	if ComputeLevels(nil) != nil {
		t.Fatal("no bars → no levels")
	}

	tr := Trend("NIFTY50", "Nifty 50", bars)
	if tr.LastClose != 24210 || tr.Change1D == nil || *tr.Change1D != r2((24210.0/24000-1)*100) || tr.SMA20 == nil || tr.LastDate != "2026-12-03" {
		t.Fatalf("trend %+v", tr)
	}
}

func testPack() *Pack {
	return &Pack{
		TradeDate: "2026-12-04",
		Global:    []GlobalCue{{Symbol: "GIFTNIFTY", Label: "GIFT Nifty", Close: 24300, ChangePct: ptr(0.42), Date: "2026-12-04"}, {Symbol: "INR=X", Label: "USD/INR", Close: 84.12, Date: "2026-12-03"}},
		Indices:   []IndexTrend{{Code: "NIFTY50", Name: "Nifty 50", LastClose: 24210, LastDate: "2026-12-03", Change1D: ptr(0.88), Trend: "up"}},
		NiftyLevels: []Level{{"s2", "S2", 23870}, {"s1", "S1", 24040}, {"pivot", "P", 24170}, {"r1", "R1", 24340}, {"r2", "R2", 24470},
			{"low_5d", "5d low", 23900}, {"high_20d", "20d high", 24900}},
		Sectors: &SectorMoves{Date: "2026-12-03", Best: []SectorMove{{Sector: "Information Technology", AvgChangePct: 1.2}},
			Worst: []SectorMove{{Sector: "Financial Services", AvgChangePct: -0.8}}},
		News: []NewsRef{
			{Ref: "filing:45", Title: "Infosys wins $1.5 bn deal", Symbols: []string{"INFY"}, Sectors: []string{"Information Technology"}, URL: "https://example.com/a"},
			{Ref: "news:123", Title: "HDFC Bank Q3 NII up 8%", Symbols: []string{"HDFCBANK"}},
		},
		Events: []Event{{Symbol: "ITC", Name: "ITC Ltd", Kind: "ex_date", Text: "Ex-date today: dividend"}},
	}
}

func goodModelOut() ModelOut {
	return ModelOut{
		Mood: "Positive", MoodWhy: "GIFT Nifty +0.42%", Drivers: []string{"GIFT Nifty up 0.42%", " ", "FII net buyers"},
		Support: []string{"s1", "S2", "made_up", "r1" /* above close: dropped */}, Resistance: []string{"r1", "high_20d"},
		Sectors: []SectorView{{Sector: "information technology", View: "Positive", Why: "deal wins"}, {Sector: "Space Mining", View: "positive"}},
		Stocks: []ModelStock{
			{Symbol: "infy", Call: "Buy", Why: "$1.5 bn deal", NewsRef: "filing:45"},
			{Symbol: "HDFCBANK", Call: "hold", Why: "NII up 8%", NewsRef: "news:999"}, // invented ref → the pack's own
			{Symbol: "FAKECO", Call: "buy", Why: "not in the pack"},                   // invented ticker → dropped
			{Symbol: "ITC", Call: "avoid", Why: "goes ex-dividend", NewsRef: ""},      // event-only stock
			{Symbol: "INFY", Call: "watch", Why: "duplicate"},
		},
	}
}

func TestFinalizeTrustsOnlyThePack(t *testing.T) {
	o, err := Finalize(goodModelOut(), testPack())
	if err != nil {
		t.Fatal(err)
	}
	if o.Mood != "positive" || len(o.Drivers) != 2 || o.Disclaimer != Disclaimer {
		t.Fatalf("outlook %+v", o)
	}
	if o.Nifty == nil || len(o.Nifty.Support) != 2 || o.Nifty.Support[0].Value != 24040 || o.Nifty.Support[1].Value != 23870 {
		t.Fatalf("support %+v", o.Nifty)
	}
	if len(o.Nifty.Resistance) != 2 || o.Nifty.Resistance[0].Value != 24340 || o.Nifty.Resistance[1].Value != 24900 {
		t.Fatalf("resistance %+v", o.Nifty.Resistance)
	}
	if len(o.Sectors) != 1 || o.Sectors[0].Sector != "Information Technology" || o.Sectors[0].View != "positive" {
		t.Fatalf("sectors %+v", o.Sectors)
	}
	if len(o.Stocks) != 3 {
		t.Fatalf("stocks %+v", o.Stocks)
	}
	if s := o.Stocks[0]; s.Symbol != "INFY" || s.Call != "buy" || s.NewsKind != "filing" || s.NewsID != 45 || s.NewsURL == "" {
		t.Fatalf("INFY %+v", s)
	}
	if s := o.Stocks[1]; s.Call != "watch" || s.NewsRef != "news:123" || s.NewsID != 123 {
		t.Fatalf("HDFCBANK %+v (unknown call → watch, invented ref → pack ref)", s)
	}
	if s := o.Stocks[2]; s.Symbol != "ITC" || s.Call != "avoid" || s.NewsRef != "" || s.Name != "ITC Ltd" {
		t.Fatalf("ITC %+v", s)
	}

	// no usable level keys → the two nearest computed levels on each side
	m := goodModelOut()
	m.Support, m.Resistance = []string{"bogus"}, nil
	o, _ = Finalize(m, testPack())
	if len(o.Nifty.Support) != 2 || o.Nifty.Support[0].Value != 24170 || len(o.Nifty.Resistance) != 2 || o.Nifty.Resistance[0].Value != 24340 {
		t.Fatalf("fallback levels %+v", o.Nifty)
	}

	for _, mut := range []func(*ModelOut){
		func(m *ModelOut) { m.Mood = "euphoric" },
		func(m *ModelOut) { m.Drivers = []string{"  "} },
	} {
		m := goodModelOut()
		mut(&m)
		if _, err := Finalize(m, testPack()); !errors.Is(err, ErrBadOutput) {
			t.Errorf("want ErrBadOutput, got %v", err)
		}
	}
}

func TestParse(t *testing.T) {
	m, err := Parse("Here you go:\n```json\n{\"mood\":\"flat\",\"drivers\":[\"a\"]}\n```")
	if err != nil || m.Mood != "flat" {
		t.Fatalf("fenced: %+v %v", m, err)
	}
	for _, bad := range []string{"", "no json at all", `{"mood": "flat", "drivers": [`, `{"mood": 5}`} {
		if _, err := Parse(bad); !errors.Is(err, ErrBadOutput) {
			t.Errorf("%q: want ErrBadOutput, got %v", bad, err)
		}
	}
}

// fakeLLM answers every request with the given text and records request bodies.
func fakeLLM(t *testing.T, reply string) (*llm.Client, *[]map[string]any) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		bodies = append(bodies, b)
		txt, _ := json.Marshal(reply)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_1","type":"message","role":"assistant","model":"` + Model + `",
			"content":[{"type":"text","text":` + string(txt) + `}],"stop_reason":"end_turn","usage":{"input_tokens":3000,"output_tokens":600}}`))
	}))
	t.Cleanup(srv.Close)
	return llm.NewWithOptions(nil, option.WithBaseURL(srv.URL), option.WithAPIKey("test-key"), option.WithMaxRetries(0)), &bodies
}

func TestGenerateWithFakeModel(t *testing.T) {
	good, _ := json.Marshal(map[string]any{
		"mood": "negative", "mood_why": "GIFT Nifty -0.6%", "drivers": []string{"US tech sold off"},
		"support_levels": []string{"s1"}, "resistance_levels": []string{"pivot"}, "levels_note": "",
		"sectors_to_watch": []any{}, "stocks_to_watch": []map[string]string{{"symbol": "INFY", "call": "watch", "why": "deal", "news_ref": "filing:45"}},
	})
	c, bodies := fakeLLM(t, "```json\n"+string(good)+"\n```")
	o, res, err := Generate(context.Background(), c, testPack())
	if err != nil || o.Mood != "negative" || len(o.Stocks) != 1 || res.Usage.TokensOut != 600 {
		t.Fatalf("generate: %+v %+v %v", o, res, err)
	}
	b := (*bodies)[0]
	if b["model"] != Model || !strings.Contains(b["messages"].([]any)[0].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string), `"nifty_levels"`) {
		t.Fatalf("request %v", b)
	}

	bad, _ := fakeLLM(t, "Sorry, I can't produce JSON today.")
	if _, _, err := Generate(context.Background(), bad, testPack()); err == nil {
		t.Fatal("bad JSON accepted")
	}
	wrong, _ := fakeLLM(t, `{"mood":"ecstatic","drivers":["x"]}`)
	if _, _, err := Generate(context.Background(), wrong, testPack()); !errors.Is(err, ErrBadOutput) {
		t.Fatalf("invalid mood: %v", err)
	}
}

func TestNotConfiguredSkips(t *testing.T) {
	if _, _, err := Generate(context.Background(), nil, testPack()); !errors.Is(err, llm.ErrNotConfigured) {
		t.Fatalf("generate without AI: %v", err)
	}
	ist, _ := time.LoadLocation("Asia/Kolkata")
	j := &Job{Loc: ist, Now: func() time.Time { return time.Date(2026, 12, 4, 8, 40, 0, 0, ist) }}
	st, err := j.Run(context.Background())
	if !errors.Is(err, jobrun.ErrSkipped) || st.Status != "skipped" || !strings.Contains(err.Error(), "AI not configured") {
		t.Fatalf("job without AI: %+v %v", st, err)
	}
	v := View{Status: "ai_not_configured", Message: "AI not configured — x"}
	if s := TelegramText(v); !strings.Contains(s, "AI not configured") {
		t.Fatal(s)
	}
}

func u16len(s string) int { return len(utf16.Encode([]rune(s))) }

func TestRenderTelegramEscapesAndFits(t *testing.T) {
	o, err := Finalize(goodModelOut(), testPack())
	if err != nil {
		t.Fatal(err)
	}
	o.Drivers[0] = "P&L <b>spike</b> & crude < $80"
	note := &PortfolioNote{Text: "In today's stocks to watch: INFY (12%, Buy idea) <script>"}
	s := RenderTelegram(&o, note)
	if !strings.Contains(s, "P&amp;L &lt;b&gt;spike&lt;/b&gt; &amp; crude &lt; $80") || strings.Contains(s, "<script>") {
		t.Fatalf("not escaped:\n%s", s)
	}
	if !strings.HasSuffix(s, "<i>"+Disclaimer+"</i>") || !strings.Contains(s, "Support 24,040 / 23,870") || !strings.Contains(s, "<b>Your portfolio</b>") {
		t.Fatalf("layout:\n%s", s)
	}
	if strings.Count(s, "<b>") != strings.Count(s, "</b>") {
		t.Fatal("unbalanced tags")
	}

	// stock ideas: tone row, call, confidence tag and its drivers
	if len(o.Stocks) > 0 {
		o.Stocks[0].Score, o.Stocks[0].ScoreWhy = 68, "AI: medium · NSE filing +10"
		s = RenderTelegram(&o, nil)
		row := telegram.CallRow(o.Stocks[0].Symbol, o.Stocks[0].Call, "🎯 68/100")
		if !strings.Contains(s, row+" — ") || !strings.Contains(s, "<i>●●●○○ AI: medium · NSE filing +10</i>") {
			t.Fatalf("idea score:\n%s", s)
		}
	}

	// huge model output still fits in one message and keeps the disclaimer
	long := strings.Repeat("very long reason with numbers 12.5% ", 40)
	for i := range o.Stocks {
		o.Stocks[i].Why = long
	}
	for i := 0; i < 5; i++ {
		o.Drivers = append(o.Drivers, long)
	}
	o.Sectors = append(o.Sectors, SectorView{Sector: "A", View: "watch", Why: long}, SectorView{Sector: "B", View: "watch", Why: long})
	s = RenderTelegram(&o, &PortfolioNote{Text: strings.Repeat("x", 5000)})
	if u16len(s) > MaxTelegramLen || !strings.HasSuffix(s, "<i>"+Disclaimer+"</i>") {
		t.Fatalf("length %d", u16len(s))
	}
	// worst case: the hard cut
	o.MoodWhy = strings.Repeat("why ", 3000)
	for i := 0; i < 50; i++ {
		o.Sectors = append(o.Sectors, SectorView{Sector: strings.Repeat("S", 100), View: "watch"})
	}
	s = RenderTelegram(&o, nil)
	if u16len(s) > MaxTelegramLen || !strings.HasSuffix(s, "<i>"+Disclaimer+"</i>") {
		t.Fatalf("hard cut length %d", u16len(s))
	}

	// the engine sends the pre-rendered HTML as-is
	pj, _ := json.Marshal(telegram.Payload{Title: "t", Lines: []string{"x"}, HTML: "<b>hi</b> &amp;"})
	if txt, _ := telegram.FormatAlert(telegram.Config{}, "normal", "fallback", pj); txt != "<b>hi</b> &amp;" {
		t.Fatalf("FormatAlert html: %q", txt)
	}
}

func TestPortfolioNote(t *testing.T) {
	o, _ := Finalize(goodModelOut(), testPack())
	ex := []Exposure{
		{Symbol: "INFY", Sector: "Information Technology", Value: 30000},
		{Symbol: "ITC", Sector: "FMCG", Value: 20000},
		{Symbol: "SBIN", Sector: "Financial Services", Value: 50000},
	}
	n := BuildPortfolioNote(&o, ex)
	if n == nil || !strings.Contains(n.Text, "INFY (30%, Buy idea)") || !strings.Contains(n.Text, "Information Technology 30% (positive)") ||
		!strings.Contains(n.Text, "Results/ex-dates today: ITC") || !strings.Contains(n.Text, "Largest sector: Financial Services at 50%") {
		t.Fatalf("note %+v", n)
	}
	if len(n.Exposed) != 2 {
		t.Fatalf("exposed %+v", n.Exposed)
	}
	if BuildPortfolioNote(&o, nil) != nil {
		t.Fatal("no holdings → no note")
	}
	n = BuildPortfolioNote(&o, []Exposure{{Symbol: "XYZ", Sector: "Metals", Value: 10}})
	if !strings.Contains(n.Text, "None of your stocks") {
		t.Fatal(n.Text)
	}
}
