package agent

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

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"prebell/api/internal/llm"
)

// fakeGeminiAPI fakes Google's Interactions API (streamed) + the Google News RSS search behind the
// web_search function. Stream 1 = thought + text + get_quote call; stream 2 = web_search call (the
// RSS feed answers); stream 3 = final answer.
type fakeGeminiAPI struct {
	mu      sync.Mutex
	streams []map[string]any // POST /v1beta/interactions bodies
	paths   []string
	search  []string // RSS queries
}

const fakeNewsRSS = `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>t</title>
<item><title>Phase Five Testx won a big order - Livemint</title><link>https://news.google.com/rss/articles/p5</link>
<pubDate>Tue, 01 Dec 2026 09:30:00 GMT</pubDate><source url="https://www.livemint.com">Livemint</source></item>
</channel></rss>`

func geminiSSE(w http.ResponseWriter, events ...map[string]any) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, e := range events {
		b, _ := json.Marshal(e)
		fmt.Fprintf(w, "event: %s\r\ndata: %s\r\n\r\n", e["event_type"], b)
	}
	fmt.Fprint(w, "event: done\ndata: [DONE]\n\n")
}

func sStart(i int, step map[string]any) map[string]any {
	return map[string]any{"event_type": "step.start", "index": i, "step": step}
}
func sDelta(i int, d map[string]any) map[string]any {
	return map[string]any{"event_type": "step.delta", "index": i, "delta": d}
}
func sStop(i int) map[string]any { return map[string]any{"event_type": "step.stop", "index": i} }
func sDone(status string) map[string]any {
	return map[string]any{"event_type": "interaction.completed", "interaction": map[string]any{"status": status, "model": llm.DefaultGeminiChat,
		"usage": map[string]any{"total_input_tokens": 1000, "total_output_tokens": 20}}}
}

func (f *fakeGeminiAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/rss") {
		f.mu.Lock()
		f.search = append(f.search, r.URL.Query().Get("q"))
		f.mu.Unlock()
		_, _ = fmt.Fprint(w, fakeNewsRSS)
		return
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.mu.Lock()
	f.paths = append(f.paths, r.URL.Path)
	f.streams = append(f.streams, body)
	n := len(f.streams)
	f.mu.Unlock()
	switch n {
	case 1:
		geminiSSE(w,
			sStart(0, map[string]any{"type": "thought"}), sDelta(0, map[string]any{"type": "thought_signature", "signature": "c2lnLTE="}), sStop(0),
			sStart(1, map[string]any{"type": "model_output"}),
			sDelta(1, map[string]any{"type": "text", "text": "Let me "}), sDelta(1, map[string]any{"type": "text", "text": "check the price."}), sStop(1),
			sStart(2, map[string]any{"type": "function_call", "id": "call_q1", "name": "get_quote", "arguments": map[string]any{}}),
			sDelta(2, map[string]any{"type": "arguments_delta", "arguments": `{"symbols":["P5TESTX"]}`}), sStop(2),
			sDone("requires_action"))
	case 2:
		geminiSSE(w,
			sStart(0, map[string]any{"type": "function_call", "id": "fc-web-1", "name": "web_search", "arguments": map[string]any{}}),
			sDelta(0, map[string]any{"type": "arguments_delta", "arguments": `{"query":"P5TESTX news"}`}), sStop(0),
			sDone("requires_action"))
	default:
		geminiSSE(w,
			sStart(0, map[string]any{"type": "model_output"}),
			sDelta(0, map[string]any{"type": "text", "text": "P5TESTX closed at ₹105 (27 Nov 2026), "}),
			sDelta(0, map[string]any{"type": "text", "text": "up 5%."}), sStop(0),
			sDone("completed"))
	}
}

func newFakeGeminiAgent(t *testing.T, db Querier) (*Agent, *fakeGeminiAPI) {
	t.Setenv("GEMINI_RPM", "1000")
	for _, k := range []string{"GEMINI_MODEL_FAST", "GEMINI_MODEL_CHAT", "GEMINI_WEB_SEARCH", "GEMINI_NO_FALLBACK"} {
		t.Setenv(k, "")
	}
	fa := &fakeGeminiAPI{}
	srv := httptest.NewServer(fa)
	t.Cleanup(srv.Close)
	c, err := llm.NewGemini(db, llm.GeminiConfig{APIKey: "fake-test-key", BaseURL: srv.URL + "/",
		SearchURL: func(q string) string { return srv.URL + "/rss?q=" + url.QueryEscape(q) }})
	if err != nil {
		t.Fatal(err)
	}
	a := New(db, c, ist())
	a.Now = func() time.Time { return time.Date(2026, 12, 1, 10, 0, 0, 0, ist()) }
	return a, fa
}

func TestRunToolLoopWithFakeGemini(t *testing.T) {
	tx := testTx(t)
	f := seed(t, tx)
	a, fa := newFakeGeminiAgent(t, tx)
	var events []Event
	res, err := a.Run(context.Background(), RunRequest{UserID: f.A, Channel: "web", Text: "How is P5TESTX doing?"}, func(e Event) { events = append(events, e) })
	if err != nil {
		t.Fatal(err)
	}
	if len(fa.streams) != 3 || len(fa.search) != 1 || fa.search[0] != "P5TESTX news" {
		t.Fatalf("streams=%d search=%v paths=%v", len(fa.streams), fa.search, fa.paths)
	}
	if fa.paths[0] != "/v1beta/interactions" || fa.streams[0]["model"] != llm.DefaultGeminiChat || fa.streams[0]["stream"] != true ||
		fa.streams[0]["store"] != false {
		t.Fatalf("chat request = %s %v", fa.paths[0], fa.streams[0]["model"])
	}
	// request shape: function tools incl. web_search, system prompt
	r1 := fa.streams[0]
	tools, _ := json.Marshal(r1["tools"])
	for _, want := range []string{`"get_portfolio"`, `"add_alert"`, `"web_search"`, `"parameters"`, `"type":"function"`} {
		if !strings.Contains(string(tools), want) {
			t.Fatalf("tools lack %s: %.400s", want, tools)
		}
	}
	sys, _ := r1["system_instruction"].(string)
	if !strings.Contains(sys, "Numbers come only from tool results") || !strings.Contains(sys, "Channel: web chat") {
		t.Fatalf("system = %.300s", sys)
	}
	// request 2 replays the model steps (with the thought signature) + the DB tool result
	c2, _ := json.Marshal(fa.streams[1]["input"])
	for _, want := range []string{`"type":"function_result"`, `"call_id":"call_q1"`, `\"price\":105`, `"signature":"c2lnLTE="`,
		`"arguments":{"symbols":["P5TESTX"]}`, `"text":"Let me check the price."`} {
		if !strings.Contains(string(c2), want) {
			t.Fatalf("request 2 input lacks %s: %s", want, c2)
		}
	}
	c3, _ := json.Marshal(fa.streams[2]["input"])
	if !strings.Contains(string(c3), "won a big order") || !strings.Contains(string(c3), `"call_id":"fc-web-1"`) {
		t.Fatalf("request 3 lacks the search digest: %s", c3)
	}

	if !strings.Contains(res.Text, "Let me check the price.") || !strings.Contains(res.Text, "₹105 (27 Nov 2026)") {
		t.Fatalf("text = %q", res.Text)
	}
	if len(res.Tools) != 2 || res.Tools[0].Name != "get_quote" || res.Tools[0].Summary != "P5TESTX" || res.Tools[1].Name != "web_search" ||
		res.Tools[1].Label != "Searching the web" || res.Tools[1].Summary != "1 results" {
		t.Fatalf("tools = %+v", res.Tools)
	}
	if len(res.Sources) != 1 || res.Sources[0].URL != "https://news.google.com/rss/articles/p5" ||
		res.Sources[0].Title != "Phase Five Testx won a big order — Livemint" {
		t.Fatalf("sources = %+v", res.Sources)
	}
	if res.Usage.WebSearches != 1 || res.Usage.TokensOut != 60 || res.Usage.CostUSD != 0 {
		t.Fatalf("usage = %+v", res.Usage)
	}
	var seq []string
	for _, e := range events {
		seq = append(seq, e.Name)
	}
	s := strings.Join(seq, ",")
	if !strings.HasPrefix(s, "session,delta,delta,tool,tool,tool,tool,delta,delta") || !strings.HasSuffix(s, "sources,done") {
		t.Fatalf("events = %s", s)
	}
	// persistence + usage (chat row with tokens + search row with web_searches = 1, both free) + the
	// daily web-search counter
	ctx := context.Background()
	var nMsgs, chatRows int
	_ = tx.QueryRow(ctx, `select count(*) from chat_message where session_id = $1 and user_id = $2`, res.SessionID, f.A).Scan(&nMsgs)
	_ = tx.QueryRow(ctx, `select count(*) from ai_usage where user_id = $1 and purpose = 'chat' and model = $2 and cost_estimate_usd = 0`,
		f.A, llm.DefaultGeminiChat).Scan(&chatRows)
	used, err := a.SearchesToday(ctx, f.A)
	if err != nil || nMsgs != 2 || chatRows != 2 || used != 1 {
		t.Fatalf("messages=%d chatRows=%d searches=%d err=%v", nMsgs, chatRows, used, err)
	}
	// second turn replays history as user_input / model_output steps
	if _, err := a.Run(ctx, RunRequest{UserID: f.A, Channel: "telegram", SessionID: res.SessionID, Text: "and now?"}, nil); err != nil {
		t.Fatal(err)
	}
	msgs := fa.streams[3]["input"].([]any)
	if len(msgs) != 3 || msgs[0].(map[string]any)["type"] != "user_input" || msgs[1].(map[string]any)["type"] != "model_output" {
		t.Fatalf("history = %v", msgs)
	}
}

func TestGeminiSearchCapAndErrors(t *testing.T) {
	a, fa := newFakeGeminiAgent(t, &noDB{})
	a.SearchCap = 0
	fa.mu.Lock()
	fa.streams = []map[string]any{{}, {}} // next stream request is "turn 3" (plain answer)
	fa.mu.Unlock()
	if _, err := a.Run(context.Background(), RunRequest{UserID: uuid.New(), Text: "news?", NoPersist: true}, nil); err != nil {
		t.Fatal(err)
	}
	tools, _ := json.Marshal(fa.streams[2]["tools"])
	if strings.Contains(string(tools), `"web_search"`) {
		t.Fatal("web_search offered after the daily cap")
	}
	if !strings.Contains(fmt.Sprint(fa.streams[2]["system_instruction"]), "daily cap is used up") {
		t.Fatal("cap note missing from system prompt")
	}
	// friendly messages for free-tier errors
	if !strings.Contains(userError(fmt.Errorf("x: %w", llm.ErrQuotaExhausted)), "quota") ||
		!strings.Contains(userError(llm.ErrRateLimited), "rate-limited") {
		t.Fatal("userError lacks free-tier messages")
	}
}

// noDB is a Querier for DB-less loop tests: counters scan as 0, everything else fails (tools answer
// "internal error"); Exec calls (ai_usage rows) are recorded.
type noDB struct {
	mu    sync.Mutex
	execs [][]any
}

type noRow struct{}

func (noRow) Scan(dest ...any) error {
	for _, d := range dest {
		p, ok := d.(*int)
		if !ok {
			return errors.New("no db")
		}
		*p = 0
	}
	return nil
}

func (n *noDB) Exec(_ context.Context, _ string, args ...any) (pgconn.CommandTag, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.execs = append(n.execs, args)
	return pgconn.CommandTag{}, nil
}
func (n *noDB) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, errors.New("no db")
}
func (n *noDB) QueryRow(context.Context, string, ...any) pgx.Row { return noRow{} }

// TestGeminiLoopWithoutDB runs the whole Gemini loop (stream → tool → web_search → answer) without
// Postgres, so it also runs where the DB tests skip.
func TestGeminiLoopWithoutDB(t *testing.T) {
	db := &noDB{}
	a, fa := newFakeGeminiAgent(t, db)
	var events []string
	res, err := a.Run(context.Background(), RunRequest{UserID: uuid.New(), Text: "How is P5TESTX doing?", NoPersist: true},
		func(e Event) { events = append(events, e.Name) })
	if err != nil {
		t.Fatal(err)
	}
	if len(fa.streams) != 3 || len(fa.search) != 1 {
		t.Fatalf("streams=%d search=%d", len(fa.streams), len(fa.search))
	}
	c2, _ := json.Marshal(fa.streams[1]["input"])
	if !strings.Contains(string(c2), `"type":"function_result"`) || !strings.Contains(string(c2), `\"error\":\"internal error while reading data\"`) ||
		!strings.Contains(string(c2), `"is_error":true`) || !strings.Contains(string(c2), `"signature":"c2lnLTE="`) || !strings.Contains(string(c2), `"type":"model_output"`) {
		t.Fatalf("request 2 contents: %s", c2)
	}
	if res.Text != "Let me check the price.\n\nP5TESTX closed at ₹105 (27 Nov 2026), up 5%." {
		t.Fatalf("text = %q", res.Text)
	}
	if len(res.Tools) != 2 || !res.Tools[0].Error || res.Tools[1].Name != "web_search" || res.Tools[1].Error {
		t.Fatalf("tools = %+v", res.Tools)
	}
	if len(res.Sources) != 1 || res.Usage.WebSearches != 1 || res.Usage.CostUSD != 0 {
		t.Fatalf("sources=%+v usage=%+v", res.Sources, res.Usage)
	}
	if s := strings.Join(events, ","); s != "delta,delta,tool,tool,tool,tool,delta,delta,sources,done" {
		t.Fatalf("events = %s", s)
	}
	// ai_usage rows: one for the web search (web_searches = 1, no tokens), one for the chat loop.
	var models []string
	searches := int64(0)
	for _, e := range db.execs {
		models = append(models, fmt.Sprint(e[1], "/", e[2]))
		searches += e[5].(int64)
	}
	if len(db.execs) != 2 || searches != 1 || strings.Join(models, " ") != llm.DefaultGeminiChat+"/chat "+llm.DefaultGeminiChat+"/chat" {
		t.Fatalf("usage rows = %v", db.execs)
	}
}

// TestClaudeLoopWithoutDB keeps the Claude path covered where the DB tests skip (shared finishRun).
func TestClaudeLoopWithoutDB(t *testing.T) {
	db := &noDB{}
	a, fa := newFakeAgent(t, db)
	var events []string
	res, err := a.Run(context.Background(), RunRequest{UserID: uuid.New(), Text: "How is P5TESTX doing?", NoPersist: true},
		func(e Event) { events = append(events, e.Name) })
	if err != nil {
		t.Fatal(err)
	}
	if len(fa.requests) != 2 || fa.requests[0]["model"] != llm.ModelChat || fa.requests[0]["fallbacks"] != "default" {
		t.Fatalf("requests = %d", len(fa.requests))
	}
	if !strings.Contains(res.Text, "Let me check the price.") || len(res.Tools) != 2 || len(res.Sources) != 1 ||
		res.Sources[0].URL != "https://www.livemint.com/p5testx-order" || res.Usage.WebSearches != 1 || res.Usage.CostUSD <= 0.01 {
		t.Fatalf("res = %+v", res)
	}
	if s := strings.Join(events, ","); !strings.HasPrefix(s, "delta,delta,tool,tool") || !strings.HasSuffix(s, "sources,done") {
		t.Fatalf("events = %s", s)
	}
	if len(db.execs) != 1 || db.execs[0][1] != llm.ModelChat || db.execs[0][2] != "chat" {
		t.Fatalf("usage rows = %v", db.execs)
	}
}
