package impact

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/google/uuid"

	"prebell/api/internal/llm"
	"prebell/api/internal/news"
)

var ist, _ = time.LoadLocation("Asia/Kolkata")

// fakeCal: weekends + listed dates are holidays.
type fakeCal map[string]bool

func (f fakeCal) IsTradingDay(_ context.Context, t time.Time) (bool, error) {
	t = t.In(ist)
	if t.Weekday() == time.Saturday || t.Weekday() == time.Sunday {
		return false, nil
	}
	return !f[t.Format("2006-01-02")], nil
}

func at(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, ist)
	if err != nil {
		panic(err)
	}
	return t
}

func TestTimingRules(t *testing.T) {
	cal := fakeCal{"2026-12-25": true}
	cases := []struct {
		when      string
		horizon   string
		next      string
		during    bool
		overnight bool
	}{
		{"2026-12-01 11:00", "today", "2026-12-01", true, false},         // Tue, market hours
		{"2026-12-01 09:15", "today", "2026-12-01", true, false},         // open bell
		{"2026-12-01 15:30", "next_session", "2026-12-02", false, false}, // close → evening wrap window
		{"2026-12-01 18:45", "next_session", "2026-12-02", false, true},  // results after hours
		{"2026-12-02 07:10", "next_session", "2026-12-02", false, true},  // pre-market → today's open
		{"2026-12-02 08:45", "next_session", "2026-12-02", false, false}, // after the morning brief
		{"2026-12-05 12:00", "next_session", "2026-12-07", false, true},  // Saturday → Monday
		{"2026-12-24 20:00", "next_session", "2026-12-28", false, true},  // Christmas holiday skipped
	}
	for _, c := range cases {
		s, err := SessionFor(context.Background(), cal, at(c.when), ist)
		if err != nil {
			t.Fatal(err)
		}
		if s.Horizon != c.horizon || s.NextSession.Format("2006-01-02") != c.next || s.DuringMarket != c.during || s.Overnight != c.overnight {
			t.Errorf("%s: got %+v", c.when, s)
		}
	}
	closed := Session{Horizon: "next_session"}
	if CoerceHorizon("today", closed) != "next_session" || CoerceHorizon("weeks", closed) != "weeks" || CoerceHorizon("", closed) != "next_session" {
		t.Fatal("coerce")
	}
}

func goodAnalysis() Analysis {
	return Analysis{Summary: "ITC Hotels: BAT sold its 6.3% stake.", Importance: 3, EventType: "block_deal", Sentiment: "positive",
		Direction: "Positive", Size: "medium", Horizon: "today", Confidence: "medium",
		Why: []string{"Overhang removed: 13.07 crore shares sold", " ", "Franklin bought ₹400 cr"}, AlreadyPricedIn: "Up 9% so far",
		WatchNext: "Lock-in expiry", ActionHint: "review"}
}

func TestValidate(t *testing.T) {
	a := goodAnalysis()
	if err := a.Validate(); err != nil {
		t.Fatal(err)
	}
	if a.Direction != "positive" || len(a.Why) != 2 {
		t.Fatalf("normalised %+v", a)
	}
	for _, mut := range []func(*Analysis){
		func(a *Analysis) { a.Direction = "up" },
		func(a *Analysis) { a.Size = "huge" },
		func(a *Analysis) { a.Horizon = "tomorrow" },
		func(a *Analysis) { a.Confidence = "certain" },
		func(a *Analysis) { a.ActionHint = "buy" },
		func(a *Analysis) { a.Importance = 7 },
		func(a *Analysis) { a.Why = nil },
		func(a *Analysis) { a.Summary = "" },
	} {
		b := goodAnalysis()
		mut(&b)
		if err := b.Validate(); err == nil {
			t.Errorf("invalid analysis accepted: %+v", b)
		}
	}
	b := goodAnalysis()
	b.EventType = "made_up"
	_ = b.Validate()
	if b.EventType != news.EvOther {
		t.Fatal("unknown event type kept")
	}
	var schema map[string]any
	if err := json.Unmarshal(Schema(), &schema); err != nil || schema["additionalProperties"] != false {
		t.Fatalf("schema %v %v", schema, err)
	}
}

func TestSeverity(t *testing.T) {
	cases := []struct {
		ev, size       string
		holder, filing bool
		want           string
	}{
		{news.EvResults, "", true, true, "critical"},        // results filed → critical for holders
		{news.EvResults, "", false, true, "normal"},         // starred: capped at normal
		{news.EvResults, "small", true, true, "critical"},   // critical event stays critical
		{news.EvOrderWin, "large", true, false, "critical"}, // large impact on holding
		{news.EvOrderWin, "large", false, false, "normal"},  // large on starred = normal
		{news.EvOrderWin, "medium", true, false, "normal"},  //
		{news.EvOrderWin, "small", true, false, "digest"},   // small → digest
		{news.EvDividend, "", true, true, "digest"},         // dividend → digest
		{news.EvDividend, "medium", true, true, "normal"},   // unless AI says it matters
		{news.EvRegulatory, "", true, false, "normal"},      // article without AI capped at normal
		{news.EvOther, "", true, false, "digest"},
	}
	for _, c := range cases {
		if got := Severity(c.ev, c.size, c.holder, c.filing); got != c.want {
			t.Errorf("%s/%s holder=%v filing=%v → %s, want %s", c.ev, c.size, c.holder, c.filing, got, c.want)
		}
	}
}

func TestBuildAlert(t *testing.T) {
	a := goodAnalysis()
	_ = a.Validate()
	id := int64(42)
	al := BuildAlert("news", "BAT exits ITC Hotels", "", "https://example.com/a", "bs", "abc", news.EvBlockDeal, "ITCHOTELS",
		at("2026-12-01 09:40"), ist, Watcher{Holder: true}, &a, &id)
	if al.Kind != "news_impact" || al.Severity != "normal" || al.DedupeKey != "news:abc" {
		t.Fatalf("%+v", al)
	}
	b, _ := json.Marshal(al.Payload)
	for _, want := range []string{`"more:ITCHOTELS"`, `"mute:ITCHOTELS"`, `"url:/news/impact/42"`, `medium (1–3%)`, `You hold ITCHOTELS`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("payload lacks %s: %s", want, b)
		}
	}
	f := BuildAlert("filing", "Financial results for Q2", "", "", "NSE", "NSE:1", news.EvResults, "INFY", at("2026-12-01 18:00"), ist,
		Watcher{Starred: true}, nil, nil)
	if f.Kind != "filing" || f.Severity != "normal" || !strings.Contains(f.Message, "On your review list") {
		t.Fatalf("%+v", f)
	}
}

// ---- fake Anthropic server: checks the request shape and returns a structured reply ----

type captured struct {
	mu     sync.Mutex
	bodies []map[string]any
	betas  []string
}

func fakeAnthropic(t *testing.T, reply string) (*httptest.Server, *captured) {
	c := &captured{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/v1/messages") {
			http.NotFound(w, r)
			return
		}
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		c.mu.Lock()
		c.bodies = append(c.bodies, m)
		c.betas = append(c.betas, r.Header.Get("anthropic-beta"))
		c.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "msg_test", "type": "message", "role": "assistant", "model": m["model"],
			"content":     []map[string]any{{"type": "text", "text": reply}},
			"stop_reason": "end_turn", "stop_sequence": nil,
			"usage": map[string]any{"input_tokens": 1200, "output_tokens": 300},
		})
	}))
	t.Cleanup(srv.Close)
	return srv, c
}

func TestFakeLLMAnalyst(t *testing.T) {
	a := goodAnalysis()
	a.Horizon = "today"
	reply, _ := json.Marshal(a)
	srv, cap := fakeAnthropic(t, string(reply))
	an := &AIAnalyst{C: llm.NewWithOptions(nil, option.WithBaseURL(srv.URL), option.WithAPIKey("test-key"), option.WithMaxRetries(0))}

	// importance 3 → Haiku, no fallback beta
	in := Input{Title: "BAT exits ITC Hotels", EventType: news.EvBlockDeal, Importance: 3, PublishedAt: at("2026-12-01 19:00"),
		Session: Session{Horizon: "next_session", NextSession: at("2026-12-02 00:00")}, Context: Context{Symbol: "ITCHOTELS"}}
	out, model, err := an.Analyse(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if model != llm.ModelFast || out.Horizon != "next_session" { // "today" coerced: market closed at 19:00
		t.Fatalf("model %s horizon %s", model, out.Horizon)
	}
	body := cap.bodies[0]
	oc, _ := body["output_config"].(map[string]any)
	format, _ := oc["format"].(map[string]any)
	if format["type"] != "json_schema" || format["schema"] == nil {
		t.Fatalf("structured output missing: %v", body["output_config"])
	}
	if _, ok := body["fallbacks"]; ok || strings.Contains(cap.betas[0], "server-side-fallback") {
		t.Fatal("Haiku request must not carry the fallback")
	}

	// importance 4 → Sonnet with server-side refusal fallback
	in.Importance = 4
	if _, model, err = an.Analyse(context.Background(), in); err != nil || model != llm.ModelChat {
		t.Fatalf("%s %v", model, err)
	}
	if cap.bodies[1]["fallbacks"] != "default" || !strings.Contains(cap.betas[1], "server-side-fallback-2026-07-01") {
		t.Fatalf("sonnet fallback missing: %v / %s", cap.bodies[1]["fallbacks"], cap.betas[1])
	}

	// invalid JSON from the model is rejected, never stored
	srv2, _ := fakeAnthropic(t, `{"direction":"sideways"}`)
	bad := &AIAnalyst{C: llm.NewWithOptions(nil, option.WithBaseURL(srv2.URL), option.WithAPIKey("k"), option.WithMaxRetries(0))}
	if _, _, err := bad.Analyse(context.Background(), in); err == nil {
		t.Fatal("invalid analysis accepted")
	}
}

func TestResolveAmbiguousFake(t *testing.T) {
	srv, _ := fakeAnthropic(t, `{"ids":[11, 999]}`)
	an := &AIAnalyst{C: llm.NewWithOptions(nil, option.WithBaseURL(srv.URL), option.WithAPIKey("k"), option.WithMaxRetries(0))}
	ids, err := an.ResolveAmbiguous(context.Background(), "Tata Steel arm wins order", []news.Instrument{{ID: 11, Name: "Tata Steel Limited", Symbol: "TATASTEEL"}, {ID: 12, Name: "Tata Power", Symbol: "TATAPOWER"}})
	if err != nil || len(ids) != 1 || ids[0] != 11 {
		t.Fatalf("%v %v (ids outside the candidate list must be dropped)", ids, err)
	}
}

// fakeAnalyst for DB tests.
type fakeAnalyst struct{ calls int }

func (f *fakeAnalyst) Analyse(_ context.Context, in Input) (Analysis, string, error) {
	f.calls++
	a := goodAnalysis()
	a.Size = "large"
	_ = a.Validate()
	a.Horizon = CoerceHorizon(a.Horizon, in.Session)
	return a, "fake-model", nil
}

var _ = uuid.Nil
