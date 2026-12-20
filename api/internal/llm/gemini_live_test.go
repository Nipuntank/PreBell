package llm

// Live check against Google's real Interactions API. Skipped unless GEMINI_LIVE=1 (uses free-tier
// quota: 4–6 requests):
//
//	cd api && GEMINI_LIVE=1 GEMINI_API_KEY=… go test -run TestGeminiLive -v -count=1 ./internal/llm/

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestGeminiLive(t *testing.T) {
	if os.Getenv("GEMINI_LIVE") != "1" || os.Getenv("GEMINI_API_KEY") == "" {
		t.Skip("set GEMINI_LIVE=1 and GEMINI_API_KEY to call the real Gemini API")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	c, err := NewGemini(nil, GeminiConfig{APIKey: os.Getenv("GEMINI_API_KEY")})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("models: fast=%s chat=%s", c.FastModel(), c.ChatModel())

	// 1. structured JSON (impact-style schema)
	var out struct {
		Direction  string `json:"direction"`
		Confidence int    `json:"confidence"`
	}
	schema := json.RawMessage(`{"type":"object","properties":{"direction":{"type":"string","enum":["up","down","flat"]},"confidence":{"type":"integer"}},"required":["direction","confidence"],"additionalProperties":false}`)
	r, err := c.DoJSON(ctx, Call{Model: ModelFast, Purpose: "live_test", System: "You classify Indian market headlines.",
		User: "Headline: Infosys wins a $2bn multi-year deal from a US bank. Likely next-session direction for INFY?", JSONSchema: schema}, &out)
	if err != nil {
		t.Fatalf("DoJSON: %v", err)
	}
	t.Logf("DoJSON: %+v usage=%+v model=%s", out, r.Usage, r.Usage.Model)

	// 2. JSON mode without schema
	var anyOut map[string]any
	if _, err := c.DoJSON(ctx, Call{Model: ModelFast, Purpose: "live_test", User: `Return {"ok": true} as JSON.`}, &anyOut); err != nil {
		t.Fatalf("DoJSON (no schema): %v", err)
	}

	// 3. web search (news-search function loop) + sources
	r, err = c.Do(ctx, Call{Model: ModelChat, Purpose: "live_test", WebSearch: true,
		User: "What is the latest news about Infosys shares? Two sentences with dates."})
	if err != nil {
		t.Fatalf("Do web: %v", err)
	}
	t.Logf("web: %q sources=%d searches=%d", r.Text, len(r.Sources), r.Usage.WebSearches)
	if len(r.Sources) == 0 || r.Usage.WebSearches == 0 || strings.TrimSpace(r.Text) == "" {
		t.Fatalf("web search result = %+v", r)
	}

	// 4. streaming + function calling, then the function result round trip
	req := GeminiRequest{Model: c.ChatModel(), SystemInstruction: "You are a stock assistant. Always use tools for prices.",
		Input: []GeminiStep{UserStep("Price of TCS?")},
		Tools: []GeminiTool{FunctionTool("get_quote", "Latest NSE price", map[string]any{"type": "object",
			"properties": map[string]any{"symbol": map[string]any{"type": "string"}}, "required": []string{"symbol"}})}}
	var calls []GeminiStep
	it, err := c.GeminiStream(ctx, req, func(ev GeminiStreamEvent) {
		if ev.Step.Type() == "function_call" {
			calls = append(calls, ev.Step)
		}
	})
	if err != nil || len(calls) != 1 {
		t.Fatalf("stream 1: %v calls=%v", err, calls)
	}
	id, name, args, _ := calls[0].FunctionCall()
	t.Logf("call %s %s %v status=%s", id, name, args, it.Status)
	req.Input = append(req.Input, it.Steps...)
	req.Input = append(req.Input, FunctionResultStep(id, name, map[string]any{"symbol": "TCS", "price": 3412.5}, false))
	var text strings.Builder
	it, err = c.GeminiStream(ctx, req, func(ev GeminiStreamEvent) { text.WriteString(ev.Text) })
	if err != nil || !strings.Contains(strings.ReplaceAll(text.String(), ",", ""), "3412") {
		t.Fatalf("stream 2: %v %q", err, text.String())
	}
	t.Logf("stream answer: %q usage=%+v", text.String(), UsageFromGemini(it.Model, it.Usage))
}
