package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func clearAIEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"AI_PROVIDER", "ANTHROPIC_API_KEY", "GEMINI_API_KEY", "GEMINI_MODEL_FAST", "GEMINI_MODEL_CHAT",
		"GEMINI_BASE_URL", "GEMINI_DAILY_CAP_NEWS", "GEMINI_DAILY_CAP_SIGNAL_EXPLAIN", "GEMINI_WEB_SEARCH", "GEMINI_NO_FALLBACK"} {
		t.Setenv(k, "")
	}
	t.Setenv("GEMINI_RPM", "1000")
}

func TestProviderSelection(t *testing.T) {
	cases := []struct {
		provider, claude, gemini string
		want                     Provider
	}{
		{"", "", "", ""},
		{"", "ck", "", ProviderClaude},
		{"", "", "gk", ProviderGemini},
		{"", "ck", "gk", ProviderClaude}, // unset: Claude wins when both keys exist
		{"gemini", "ck", "gk", ProviderGemini},
		{"GEMINI", "", "gk", ProviderGemini},
		{"gemini", "ck", "", ""}, // explicit choice without its key = not configured
		{"claude", "", "gk", ""},
		{"claude", "ck", "gk", ProviderClaude},
		{"bogus", "", "gk", ProviderGemini}, // unknown value: chosen by key
	}
	for _, c := range cases {
		clearAIEnv(t)
		t.Setenv("AI_PROVIDER", c.provider)
		t.Setenv("ANTHROPIC_API_KEY", c.claude)
		t.Setenv("GEMINI_API_KEY", c.gemini)
		if got := ActiveProvider(); got != c.want {
			t.Errorf("AI_PROVIDER=%q claude=%q gemini=%q: got %q want %q", c.provider, c.claude, c.gemini, got, c.want)
		}
		if Configured() != (c.want != "") {
			t.Errorf("Configured() mismatch for %+v", c)
		}
		cl, err := New(nil)
		if c.want == "" {
			if !errors.Is(err, ErrNotConfigured) {
				t.Errorf("%+v: want ErrNotConfigured, got %v", c, err)
			}
			continue
		}
		if err != nil || cl.Provider() != c.want {
			t.Errorf("%+v: New = %v, %v", c, cl.Provider(), err)
		}
	}
}

func TestGeminiModelMapping(t *testing.T) {
	clearAIEnv(t)
	m := GeminiModelsFromEnv()
	if m.Fast != DefaultGeminiFast || m.Chat != DefaultGeminiChat {
		t.Fatalf("defaults = %+v", m)
	}
	t.Setenv("GEMINI_MODEL_FAST", "gemini-x-lite")
	t.Setenv("GEMINI_MODEL_CHAT", "gemini-x-pro")
	m = GeminiModelsFromEnv()
	if m.resolve(ModelFast) != "gemini-x-lite" || m.resolve(ModelChat) != "gemini-x-pro" ||
		m.resolve("gemini-custom") != "gemini-custom" || m.resolve("claude-opus-5-5") != "gemini-x-pro" {
		t.Fatalf("resolve = %+v", m)
	}
	if Cost(Usage{Model: "gemini-x-pro", TokensIn: 1e6, TokensOut: 1e6, WebSearches: 3}) != 0 {
		t.Fatal("gemini free tier must cost 0")
	}
}

// fakeGemini is a fake Interactions API: records requests and answers with the queued handlers
// (the last one repeats).
type fakeGemini struct {
	mu       sync.Mutex
	paths    []string
	keys     []string
	revs     []string
	bodies   []map[string]any
	handlers []func(w http.ResponseWriter, body map[string]any)
}

func (f *fakeGemini) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var b map[string]any
	_ = json.NewDecoder(r.Body).Decode(&b)
	f.mu.Lock()
	f.paths = append(f.paths, r.URL.Path)
	f.keys = append(f.keys, r.Header.Get("x-goog-api-key"))
	f.revs = append(f.revs, r.Header.Get("Api-Revision"))
	f.bodies = append(f.bodies, b)
	h := f.handlers[min(len(f.paths), len(f.handlers))-1]
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	h(w, b)
}

func (f *fakeGemini) calls() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.paths) }

func interaction(status string, steps ...map[string]any) func(http.ResponseWriter, map[string]any) {
	return func(w http.ResponseWriter, body map[string]any) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": status, "object": "interaction", "model": body["model"], "steps": steps,
			"usage": map[string]any{"total_input_tokens": 120, "total_output_tokens": 30, "total_thought_tokens": 10,
				"total_cached_tokens": 0, "total_tool_use_tokens": 0, "total_tokens": 160},
		})
	}
}

func thought(sig string) map[string]any { return map[string]any{"type": "thought", "signature": sig} }

func output(text string, annotations ...map[string]any) map[string]any {
	c := map[string]any{"type": "text", "text": text}
	if len(annotations) > 0 {
		c["annotations"] = annotations
	}
	return map[string]any{"type": "model_output", "content": []any{c}}
}

func geminiOK(text string) func(http.ResponseWriter, map[string]any) {
	return interaction("completed", thought("c2lnLW9r"), output(text))
}

func geminiErr(code int, errCode, msg string, hdr ...string) func(http.ResponseWriter, map[string]any) {
	return func(w http.ResponseWriter, _ map[string]any) {
		if len(hdr) == 2 {
			w.Header().Set(hdr[0], hdr[1])
		}
		w.WriteHeader(code)
		if errCode == "" && msg == "" {
			return // Google's generateContent 404 had an empty body
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": errCode, "message": msg}})
	}
}

func newFakeGeminiClient(t *testing.T, db Execer, hs ...func(http.ResponseWriter, map[string]any)) (*Client, *fakeGemini) {
	t.Helper()
	clearAIEnv(t)
	f := &fakeGemini{handlers: hs}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c, err := NewGemini(db, GeminiConfig{APIKey: "fake-test-key", BaseURL: srv.URL + "/"})
	if err != nil {
		t.Fatal(err)
	}
	return c, f
}

func resetGeminiState() {
	exhaustedMu.Lock()
	exhausted = map[string]time.Time{}
	exhaustedMu.Unlock()
	memUsedMu.Lock()
	memUsed = map[string]int{}
	memUsedMu.Unlock()
}

func fastRetries(t *testing.T) {
	geminiRetryBase = time.Millisecond
	t.Cleanup(func() { geminiRetryBase = 2 * time.Second })
}

func TestGeminiDoJSONAndUsage(t *testing.T) {
	resetGeminiState()
	ex := &fakeExec{}
	c, f := newFakeGeminiClient(t, ex, geminiOK("```json\n{\"ok\": true}\n```"))
	c.gemModels.Chat = "gemini-chat-test"
	var out struct{ OK bool }
	schema := json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"]}`)
	r, err := c.DoJSON(context.Background(), Call{Model: ModelFast, System: "be brief", User: "x", Purpose: "weekly_summary", MaxTokens: 300, JSONSchema: schema}, &out)
	if err != nil || !out.OK {
		t.Fatalf("DoJSON: %v %+v", err, out)
	}
	if f.paths[0] != "/v1beta/interactions" || f.keys[0] != "fake-test-key" || f.revs[0] != geminiAPIRevision {
		t.Fatalf("path=%s key=%q rev=%q", f.paths[0], f.keys[0], f.revs[0])
	}
	b := f.bodies[0]
	rf := b["response_format"].(map[string]any)
	gc := b["generation_config"].(map[string]any)
	in, _ := json.Marshal(b["input"])
	if b["model"] != DefaultGeminiFast || b["store"] != false || b["stream"] != nil || b["system_instruction"] != "be brief" ||
		rf["mime_type"] != "application/json" || rf["type"] != "text" || rf["schema"] == nil || gc["max_output_tokens"].(float64) < 8192 ||
		string(in) != `[{"content":[{"text":"x","type":"text"}],"type":"user_input"}]` {
		t.Fatalf("request = %v", b)
	}
	if r.Usage.TokensIn != 120 || r.Usage.TokensOut != 40 || r.CostUSD != 0 || r.StopReason != "completed" {
		t.Fatalf("usage = %+v cost %v stop %q", r.Usage, r.CostUSD, r.StopReason)
	}
	if len(ex.args) != 1 || ex.args[0][1] != DefaultGeminiFast || ex.args[0][2] != "weekly_summary" || ex.args[0][7] != "0.0000" {
		t.Fatalf("usage row = %v", ex.args)
	}
	// Complete routes the chat tier to the chat model; JSON mode without a schema sets only the mime type.
	if txt, err := c.Complete(context.Background(), ModelChat, "", "hi", 100); err != nil || !strings.Contains(txt, "ok") {
		t.Fatalf("complete: %q %v", txt, err)
	}
	if f.bodies[1]["model"] != "gemini-chat-test" || f.bodies[1]["response_format"] != nil || f.bodies[1]["system_instruction"] != nil {
		t.Fatalf("complete request = %v", f.bodies[1])
	}
	var anyOut map[string]any
	if _, err := c.DoJSON(context.Background(), Call{Model: ModelFast, User: "x"}, &anyOut); err != nil {
		t.Fatal(err)
	}
	if rf := f.bodies[2]["response_format"].(map[string]any); rf["mime_type"] != "application/json" || rf["schema"] != nil {
		t.Fatalf("json mode = %v", rf)
	}
}

func TestGeminiRetryAndQuota(t *testing.T) {
	resetGeminiState()
	fastRetries(t)
	c, f := newFakeGeminiClient(t, nil, geminiErr(429, "rate_limit_exceeded", "slow down", "Retry-After", "0"), geminiOK("fine"))
	r, err := c.Do(context.Background(), Call{Model: ModelFast, User: "x"})
	if err != nil || r.Text != "fine" || f.calls() != 2 {
		t.Fatalf("retry: %v %q calls=%d", err, r.Text, f.calls())
	}

	// Per-minute 429 that never clears → ErrRateLimited after the attempts.
	c2, f2 := newFakeGeminiClient(t, nil, geminiErr(429, "too_many_requests", "You exceeded your current quota"))
	_, err = c2.Do(context.Background(), Call{Model: ModelFast, User: "x"})
	if !errors.Is(err, ErrRateLimited) || f2.calls() != geminiAttempts {
		t.Fatalf("want ErrRateLimited after %d tries, got %v after %d", geminiAttempts, err, f2.calls())
	}
	if !strings.Contains(UserMessage(err), "rate-limited") {
		t.Fatal("friendly message missing")
	}

	// Per-day quota → no retry, model parked, next call fails fast without a request.
	c3, f3 := newFakeGeminiClient(t, nil, geminiErr(429, "quota_exceeded", "daily quota exceeded"))
	c3.gemModels.Fast = "gemini-quota-test"
	if _, err := c3.Do(context.Background(), Call{Model: ModelFast, User: "x"}); !errors.Is(err, ErrQuotaExhausted) || f3.calls() != 1 {
		t.Fatalf("daily quota: %v calls=%d", err, f3.calls())
	}
	if !QuotaExhausted("gemini-quota-test") {
		t.Fatal("model not parked")
	}
	_, err = c3.Do(context.Background(), Call{Model: ModelFast, User: "x"})
	if !errors.Is(err, ErrQuotaExhausted) || f3.calls() != 1 {
		t.Fatalf("parked model still called: %v calls=%d", err, f3.calls())
	}
	if !strings.Contains(UserMessage(err), "quota") {
		t.Fatalf("message = %q", UserMessage(err))
	}
	// Reset is the next midnight Pacific.
	n := nextPacificMidnight(time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)) // 02:00 PST
	if n.UTC() != time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC) {
		t.Fatalf("reset = %v", n.UTC())
	}
}

func TestGeminiModelUnavailableAndFallback(t *testing.T) {
	resetGeminiState()
	fastRetries(t)
	ctx := context.Background()
	// Chat model 404 with an empty body (what generateContent did for new keys) → the fast model answers.
	ex := &fakeExec{}
	c, f := newFakeGeminiClient(t, ex, geminiErr(404, "", ""), geminiOK("from lite"))
	c.gemModels.Chat = "gemini-gone"
	r, err := c.Do(ctx, Call{Model: ModelChat, User: "x", Purpose: "chat"})
	if err != nil || r.Text != "from lite" || f.calls() != 2 || f.bodies[0]["model"] != "gemini-gone" || f.bodies[1]["model"] != DefaultGeminiFast {
		t.Fatalf("fallback: %v %q calls=%d", err, r.Text, f.calls())
	}
	if r.Usage.Model != DefaultGeminiFast || ex.args[0][1] != DefaultGeminiFast {
		t.Fatalf("usage model = %s / %v", r.Usage.Model, ex.args)
	}

	// The fast model itself unavailable → clear message, not "overloaded"; no retries.
	c2, f2 := newFakeGeminiClient(t, nil, geminiErr(404, "not_found",
		"This model models/gemini-2.5-flash is no longer available to new users. Please update your code to use models/gemini-3.5-flash-lite"))
	_, err = c2.Do(ctx, Call{Model: ModelFast, User: "x"})
	if !errors.Is(err, ErrModelUnavailable) || f2.calls() != 1 {
		t.Fatalf("404: %v calls=%d", err, f2.calls())
	}
	if m := UserMessage(err); !strings.Contains(m, "GEMINI_MODEL_CHAT") || strings.Contains(m, "overloaded") {
		t.Fatalf("message = %q", m)
	}
	// Free tier "limit: 0" is permanent for that model, not a rate limit.
	c3, f3 := newFakeGeminiClient(t, nil, geminiErr(429, "too_many_requests", "Rate limit exceeded for model gemini-4-neon (limit: 0 input tokens per minute on Free Tier)."))
	if _, err := c3.Do(ctx, Call{Model: ModelFast, User: "x"}); !errors.Is(err, ErrModelUnavailable) || f3.calls() != 1 {
		t.Fatalf("limit 0: %v calls=%d", err, f3.calls())
	}

	// 503 "high demand" on the chat model → retried, then the fast model; 503 on the fast model too → overloaded.
	c4, f4 := newFakeGeminiClient(t, nil, geminiErr(503, "service_unavailable", "gemini-x is currently experiencing high demand"),
		geminiErr(503, "service_unavailable", "high demand"), geminiErr(503, "service_unavailable", "high demand"), geminiOK("lite ok"))
	c4.gemModels.Chat = "gemini-busy"
	if r, err := c4.Do(ctx, Call{Model: ModelChat, User: "x"}); err != nil || r.Text != "lite ok" || f4.calls() != geminiAttempts+1 {
		t.Fatalf("503 fallback: %v calls=%d", err, f4.calls())
	}
	c5, _ := newFakeGeminiClient(t, nil, geminiErr(503, "service_unavailable", "high demand"))
	_, err = c5.Do(ctx, Call{Model: ModelFast, User: "x"})
	if m := UserMessage(err); !strings.Contains(m, "overloaded") {
		t.Fatalf("503 message = %q (%v)", m, err)
	}
	// key problems
	c6, _ := newFakeGeminiClient(t, nil, geminiErr(401, "authentication", "API key invalid"))
	if _, err := c6.Do(ctx, Call{Model: ModelFast, User: "x"}); !strings.Contains(UserMessage(err), "GEMINI_API_KEY") {
		t.Fatalf("401 message = %q", UserMessage(err))
	}
}

const fakeRSS = `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>t</title>
<item><title>Infosys wins $2bn deal from US bank - Livemint</title><link>https://news.google.com/rss/articles/infy1</link>
<pubDate>Tue, 01 Dec 2026 09:30:00 GMT</pubDate><source url="https://www.livemint.com">Livemint</source></item>
<item><title>Infosys shares rise 3% on deal win - The Economic Times</title><link>https://news.google.com/rss/articles/infy2</link>
<pubDate>Wed, 02 Dec 2026 05:00:00 GMT</pubDate><source url="https://economictimes.indiatimes.com">The Economic Times</source></item>
</channel></rss>`

func TestGeminiDailyCapAndWebSearch(t *testing.T) {
	resetGeminiState()
	var queries []string
	rss := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.Query().Get("q"))
		_, _ = fmt.Fprint(w, fakeRSS)
	}))
	t.Cleanup(rss.Close)
	call := map[string]any{"type": "function_call", "id": "call_1", "name": "web_search", "arguments": map[string]any{"query": "Infosys deal"}}
	c, f := newFakeGeminiClient(t, nil, geminiOK("x"),
		interaction("requires_action", thought("c2lnLTE="), call),
		geminiOK("Infosys won a $2bn deal (1 Dec 2026, Livemint)."))
	c.gem.searchURL = func(q string) string { return rss.URL + "/rss?q=" + url.QueryEscape(q) }
	t.Setenv("GEMINI_DAILY_CAP_SIGNAL_EXPLAIN", "1")
	ctx := context.Background()
	if left, capped := c.DailyCallsLeft(ctx, "signal_explain"); !capped || left != 1 {
		t.Fatalf("left=%d capped=%v", left, capped)
	}
	if _, err := c.Do(ctx, Call{Model: ModelFast, User: "x", Purpose: "signal_explain"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Do(ctx, Call{Model: ModelFast, User: "x", Purpose: "signal_explain"}); !errors.Is(err, ErrDailyCap) {
		t.Fatalf("want ErrDailyCap, got %v", err)
	}
	if _, capped := c.DailyCallsLeft(ctx, "chat"); capped {
		t.Fatal("chat must not be capped")
	}
	if _, capped := NewWithOptions(nil).DailyCallsLeft(ctx, "signal_explain"); capped {
		t.Fatal("claude must not be capped")
	}

	// WebSearch: the model calls web_search → Google News RSS → function_result → final answer.
	r, err := c.Do(ctx, Call{Model: ModelChat, User: "infosys deal news", WebSearch: true, Purpose: "premarket"})
	if err != nil {
		t.Fatal(err)
	}
	n := len(f.bodies)
	first, second := f.bodies[n-2], f.bodies[n-1]
	tools, _ := json.Marshal(first["tools"])
	in2, _ := json.Marshal(second["input"])
	if !strings.Contains(string(tools), `"name":"web_search"`) || len(queries) != 1 || queries[0] != "Infosys deal" {
		t.Fatalf("tools=%s queries=%v", tools, queries)
	}
	for _, want := range []string{`"type":"user_input"`, `"signature":"c2lnLTE="`, `"type":"function_call"`, `"call_id":"call_1"`,
		`"type":"function_result"`, `Infosys wins $2bn deal from US bank`, `https://news.google.com/rss/articles/infy1`} {
		if !strings.Contains(string(in2), want) {
			t.Fatalf("second request lacks %s: %s", want, in2)
		}
	}
	if len(r.Sources) != 2 || r.Sources[0].URL != "https://news.google.com/rss/articles/infy2" ||
		r.Sources[0].Title != "Infosys shares rise 3% on deal win — The Economic Times" || r.Usage.WebSearches != 1 || !strings.Contains(r.Text, "$2bn") {
		t.Fatalf("search result = %+v", r)
	}

	// GEMINI_WEB_SEARCH=google: built-in grounding; sources from url_citation annotations.
	t.Setenv("GEMINI_WEB_SEARCH", "google")
	g, gf := newFakeGeminiClient(t, nil, interaction("completed",
		map[string]any{"type": "google_search_call", "id": "s1", "arguments": map[string]any{"queries": []any{"infosys deal"}}},
		map[string]any{"type": "google_search_result", "call_id": "s1", "result": []any{map[string]any{"search_suggestions": "<div/>"}}},
		output("Infy won an order.", map[string]any{"type": "url_citation", "url": "https://www.livemint.com/infy", "title": "livemint.com", "start_index": 0, "end_index": 10})))
	t.Setenv("GEMINI_WEB_SEARCH", "google") // newFakeGeminiClient cleared it
	r, err = g.Do(ctx, Call{Model: ModelChat, User: "infosys", WebSearch: true})
	gt, _ := json.Marshal(gf.bodies[0]["tools"])
	if err != nil || string(gt) != `[{"type":"google_search"}]` || len(r.Sources) != 1 || r.Sources[0].Title != "livemint.com" || r.Usage.WebSearches != 1 {
		t.Fatalf("grounding: %v tools=%s res=%+v", err, gt, r)
	}
}

func TestGeminiNewsSearchDigest(t *testing.T) {
	clearAIEnv(t)
	rss := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = fmt.Fprint(w, fakeRSS) }))
	t.Cleanup(rss.Close)
	ex := &fakeExec{}
	c, err := NewGemini(ex, GeminiConfig{APIKey: "k", SearchURL: func(string) string { return rss.URL }})
	if err != nil {
		t.Fatal(err)
	}
	digest, srcs, u, err := c.GeminiWebSearch(context.Background(), nil, "chat", "infosys", "")
	if err != nil || len(srcs) != 2 || u.WebSearches != 1 || len(ex.args) != 1 || ex.args[0][5] != int64(1) {
		t.Fatalf("%v srcs=%v usage=%+v rows=%v", err, srcs, u, ex.args)
	}
	if !strings.HasPrefix(digest, "1. Infosys shares rise 3% on deal win (The Economic Times, 2 Dec 2026 10:30 IST)") {
		t.Fatalf("digest = %q", digest)
	}
}

// sampleStream is the documented SSE shape (thought + text + function call + usage).
const sampleStream = `event: interaction.created
data: {"interaction":{"object":"interaction","model":"gemini-3.5-flash-lite"},"event_type":"interaction.created"}

event: interaction.status_update
data: {"status":"in_progress","event_type":"interaction.status_update"}

event: step.start
data: {"index":0,"step":{"type":"thought"},"event_type":"step.start"}

event: step.delta
data: {"index":0,"delta":{"signature":"c2lnLTE=","type":"thought_signature"},"event_type":"step.delta"}

event: step.stop
data: {"index":0,"event_type":"step.stop"}

event: step.start
data: {"index":1,"step":{"type":"model_output"},"event_type":"step.start"}

event: step.delta
data: {"index":1,"delta":{"text":"Let me ","type":"text"},"event_type":"step.delta"}

event: step.delta
data: {"index":1,"delta":{"text":"check.","type":"text"},"event_type":"step.delta"}

event: step.stop
data: {"index":1,"event_type":"step.stop"}

event: step.start
data: {"index":2,"step":{"id":"call_9","type":"function_call","name":"get_quote","arguments":{}},"event_type":"step.start"}

event: step.delta
data: {"index":2,"delta":{"arguments":"{\"symbols\":[\"P5T","type":"arguments_delta"},"event_type":"step.delta"}

event: step.delta
data: {"index":2,"delta":{"arguments":"ESTX\"]}","type":"arguments_delta"},"event_type":"step.delta"}

event: step.stop
data: {"index":2,"event_type":"step.stop"}

event: interaction.completed
data: {"interaction":{"status":"requires_action","usage":{"total_input_tokens":100,"total_output_tokens":27,"total_thought_tokens":5},"object":"interaction","model":"gemini-3.5-flash-lite"},"event_type":"interaction.completed"}

event: done
data: [DONE]

`

func TestReadGeminiStream(t *testing.T) {
	var texts []string
	var steps []string
	it, err := readGeminiStream(strings.NewReader(sampleStream), func(ev GeminiStreamEvent) {
		if ev.Text != "" {
			texts = append(texts, ev.Text)
		}
		if ev.Step != nil {
			steps = append(steps, ev.Step.Type())
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(texts, "|") != "Let me |check." || strings.Join(steps, ",") != "thought,model_output,function_call" {
		t.Fatalf("texts=%v steps=%v", texts, steps)
	}
	if it.Status != "requires_action" || it.Model != "gemini-3.5-flash-lite" || it.Text() != "Let me check." || len(it.Steps) != 3 {
		t.Fatalf("interaction = %+v", it)
	}
	id, name, args, ok := it.Calls()[0].FunctionCall()
	if !ok || id != "call_9" || name != "get_quote" || fmt.Sprint(args["symbols"]) != "[P5TESTX]" || it.Steps[0]["signature"] != "c2lnLTE=" {
		t.Fatalf("call = %s %s %v / %v", id, name, args, it.Steps[0])
	}
	if u := UsageFromGemini(it.Model, it.Usage); u.TokensIn != 100 || u.TokensOut != 32 {
		t.Fatalf("usage = %+v", u)
	}
	// error event mid-stream
	_, err = readGeminiStream(strings.NewReader("event: error\ndata: {\"event_type\":\"error\",\"error\":{\"code\":\"rate_limit_exceeded\",\"message\":\"slow\"}}\n\n"),
		func(GeminiStreamEvent) {})
	var ge *GeminiError
	if !errors.As(err, &ge) || ge.HTTPStatus != 429 {
		t.Fatalf("error event = %v", err)
	}
}

func TestRateLimiterWindow(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	l := &rateLimiter{rpm: 2, hits: map[string][]time.Time{}, now: func() time.Time { return now }}
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if err := l.Wait(ctx, "m", time.Second); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.Wait(ctx, "m", time.Second); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("third call within a minute: %v", err)
	}
	if err := l.Wait(ctx, "other", time.Second); err != nil {
		t.Fatal("limits are per model")
	}
	now = now.Add(61 * time.Second)
	if err := l.Wait(ctx, "m", time.Second); err != nil {
		t.Fatalf("after the window: %v", err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	_ = l.Wait(ctx, "m", 0)
	if err := l.Wait(cctx, "m", 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled wait: %v", err)
	}
}

// The Configuration page's runtime choice wins over AI_PROVIDER, but only while its key is set.
func TestProviderOverride(t *testing.T) {
	t.Cleanup(func() { SetProviderOverride("") })
	cases := []struct {
		override    Provider
		env, ck, gk string
		want        Provider
	}{
		{ProviderClaude, "gemini", "ck", "gk", ProviderClaude},
		{ProviderGemini, "claude", "ck", "gk", ProviderGemini},
		{ProviderClaude, "gemini", "", "gk", ProviderGemini}, // no Claude key: the override is ignored
		{ProviderGemini, "", "ck", "", ProviderClaude},
		{"", "gemini", "ck", "gk", ProviderGemini},
	}
	for _, c := range cases {
		clearAIEnv(t)
		t.Setenv("AI_PROVIDER", c.env)
		t.Setenv("ANTHROPIC_API_KEY", c.ck)
		t.Setenv("GEMINI_API_KEY", c.gk)
		SetProviderOverride(c.override)
		if got := ActiveProvider(); got != c.want {
			t.Errorf("%+v: got %q want %q", c, got, c.want)
		}
		if got := EnvProvider(); c.override == "" && got != c.want {
			t.Errorf("EnvProvider %+v: got %q", c, got)
		}
	}
	if ParseProvider("Anthropic") != ProviderClaude || ParseProvider("google") != ProviderGemini || ParseProvider("x") != "" {
		t.Error("ParseProvider")
	}
}
