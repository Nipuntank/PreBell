package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"prebell/api/internal/chat"
	"prebell/api/internal/llm"
)

// sse writes one Anthropic streaming event.
func sse(w io.Writer, typ string, v map[string]any) {
	v["type"] = typ
	b, _ := json.Marshal(v)
	fmt.Fprintf(w, "event: %s\ndata: %s\n\n", typ, b)
}

func msgStart(w io.Writer, id string) {
	sse(w, "message_start", map[string]any{"message": map[string]any{"id": id, "type": "message", "role": "assistant",
		"model": llm.ModelChat, "content": []any{}, "stop_reason": nil, "usage": map[string]any{"input_tokens": 1000, "output_tokens": 1}}})
}

func textBlock(w io.Writer, idx int, parts ...string) {
	sse(w, "content_block_start", map[string]any{"index": idx, "content_block": map[string]any{"type": "text", "text": ""}})
	for _, p := range parts {
		sse(w, "content_block_delta", map[string]any{"index": idx, "delta": map[string]any{"type": "text_delta", "text": p}})
	}
	sse(w, "content_block_stop", map[string]any{"index": idx})
}

func msgEnd(w io.Writer, stop string, out int, searches int) {
	sse(w, "message_delta", map[string]any{"delta": map[string]any{"stop_reason": stop, "stop_sequence": nil},
		"usage": map[string]any{"output_tokens": out, "server_tool_use": map[string]any{"web_search_requests": searches, "web_fetch_requests": 0}}})
	sse(w, "message_stop", map[string]any{})
}

// fakeAnthropic: turn 1 = text + tool_use(get_quote P5TESTX); turn 2 = web search + cited answer.
type fakeAnthropic struct {
	mu       sync.Mutex
	requests []map[string]any
	headers  []http.Header
}

func (f *fakeAnthropic) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/v1/messages" {
		http.NotFound(w, r)
		return
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.mu.Lock()
	f.requests = append(f.requests, body)
	f.headers = append(f.headers, r.Header.Clone())
	n := len(f.requests)
	f.mu.Unlock()
	w.Header().Set("Content-Type", "text/event-stream")
	switch n {
	case 1:
		msgStart(w, "msg_1")
		textBlock(w, 0, "Let me ", "check the price.")
		sse(w, "content_block_start", map[string]any{"index": 1, "content_block": map[string]any{"type": "tool_use", "id": "toolu_1", "name": "get_quote", "input": map[string]any{}}})
		sse(w, "content_block_delta", map[string]any{"index": 1, "delta": map[string]any{"type": "input_json_delta", "partial_json": `{"symbols":`}})
		sse(w, "content_block_delta", map[string]any{"index": 1, "delta": map[string]any{"type": "input_json_delta", "partial_json": `["P5TESTX"]}`}})
		sse(w, "content_block_stop", map[string]any{"index": 1})
		msgEnd(w, "tool_use", 40, 0)
	default:
		msgStart(w, "msg_2")
		sse(w, "content_block_start", map[string]any{"index": 0, "content_block": map[string]any{"type": "server_tool_use", "id": "srvtoolu_1", "name": "web_search", "input": map[string]any{}}})
		sse(w, "content_block_delta", map[string]any{"index": 0, "delta": map[string]any{"type": "input_json_delta", "partial_json": `{"query":"P5TESTX news"}`}})
		sse(w, "content_block_stop", map[string]any{"index": 0})
		sse(w, "content_block_start", map[string]any{"index": 1, "content_block": map[string]any{"type": "web_search_tool_result", "tool_use_id": "srvtoolu_1",
			"content": []any{map[string]any{"type": "web_search_result", "url": "https://www.livemint.com/p5testx-order", "title": "Phase Five Testx wins big order", "encrypted_content": "x", "page_age": "1 day"}}}})
		sse(w, "content_block_stop", map[string]any{"index": 1})
		textBlock(w, 2, "P5TESTX closed at ₹105 (27 Nov 2026), ", "up 5%.")
		msgEnd(w, "end_turn", 60, 1)
	}
}

func newFakeAgent(t *testing.T, db Querier) (*Agent, *fakeAnthropic) {
	fa := &fakeAnthropic{}
	srv := httptest.NewServer(fa)
	t.Cleanup(srv.Close)
	c := llm.NewWithOptions(db, option.WithBaseURL(srv.URL), option.WithAPIKey("test-key"), option.WithMaxRetries(0))
	a := New(db, c, ist())
	a.Now = func() time.Time { return time.Date(2026, 12, 1, 10, 0, 0, 0, ist()) }
	return a, fa
}

func TestRunToolLoopWithFakeAnthropic(t *testing.T) {
	tx := testTx(t)
	f := seed(t, tx)
	a, fa := newFakeAgent(t, tx)
	var events []Event
	res, err := a.Run(context.Background(), RunRequest{UserID: f.A, Channel: "web", Text: "How is P5TESTX doing?"}, func(e Event) { events = append(events, e) })
	if err != nil {
		t.Fatal(err)
	}
	if len(fa.requests) != 2 {
		t.Fatalf("requests = %d", len(fa.requests))
	}
	// request shape: model, fallback, tools, web search config
	r1 := fa.requests[0]
	if r1["model"] != llm.ModelChat || r1["fallbacks"] != "default" || r1["stream"] != true {
		t.Fatalf("request 1: model=%v fallbacks=%v stream=%v", r1["model"], r1["fallbacks"], r1["stream"])
	}
	if !strings.Contains(fa.headers[0].Get("anthropic-beta"), "server-side-fallback-2026-07-01") {
		t.Fatalf("beta header = %q", fa.headers[0].Get("anthropic-beta"))
	}
	var ws map[string]any
	names := map[string]bool{}
	for _, tl := range r1["tools"].([]any) {
		m := tl.(map[string]any)
		names[m["name"].(string)] = true
		if m["type"] == "web_search_20260209" {
			ws = m
		}
	}
	if ws == nil || ws["max_uses"].(float64) != 3 || ws["user_location"].(map[string]any)["country"] != "IN" || len(ws["allowed_domains"].([]any)) != 9 {
		t.Fatalf("web search tool = %v", ws)
	}
	if !names["web_fetch"] || !names["get_portfolio"] || !names["add_alert"] {
		t.Fatalf("tools = %v", names)
	}
	sys := r1["system"].([]any)
	if !strings.Contains(sys[0].(map[string]any)["text"].(string), "Numbers come only from tool results") || sys[0].(map[string]any)["cache_control"] == nil {
		t.Fatal("system prompt / cache_control missing")
	}
	// request 2 carries the tool result (user-scoped data from the DB)
	b2, _ := json.Marshal(fa.requests[1]["messages"])
	if !strings.Contains(string(b2), `tool_result`) || !strings.Contains(string(b2), `\"price\":105`) {
		t.Fatalf("request 2 lacks tool result: %s", b2)
	}

	if !strings.Contains(res.Text, "Let me check the price.") || !strings.Contains(res.Text, "₹105 (27 Nov 2026)") {
		t.Fatalf("text = %q", res.Text)
	}
	if len(res.Tools) != 2 || res.Tools[0].Name != "get_quote" || res.Tools[0].Summary != "P5TESTX" || res.Tools[1].Name != "web_search" {
		t.Fatalf("tools = %+v", res.Tools)
	}
	if len(res.Sources) != 1 || res.Sources[0].URL != "https://www.livemint.com/p5testx-order" {
		t.Fatalf("sources = %+v", res.Sources)
	}
	if res.Usage.WebSearches != 1 || res.Usage.TokensOut != 100 || res.Usage.CostUSD <= 0.01 {
		t.Fatalf("usage = %+v", res.Usage)
	}
	// event order
	var seq []string
	for _, e := range events {
		seq = append(seq, e.Name)
	}
	s := strings.Join(seq, ",")
	if !strings.HasPrefix(s, "session,delta,delta,tool,tool") || !strings.HasSuffix(s, "sources,done") {
		t.Fatalf("events = %s", s)
	}
	// persistence + usage + saved web find (A holds P5TESTX)
	ctx := context.Background()
	var nMsgs, searches int
	_ = tx.QueryRow(ctx, `select count(*) from chat_message where session_id = $1 and user_id = $2`, res.SessionID, f.A).Scan(&nMsgs)
	_ = tx.QueryRow(ctx, `select coalesce(sum(web_searches),0) from ai_usage where user_id = $1 and purpose = 'chat'`, f.A).Scan(&searches)
	if nMsgs != 2 || searches != 1 {
		t.Fatalf("messages=%d searches=%d", nMsgs, searches)
	}
	var saved int
	_ = tx.QueryRow(ctx, `select count(*) from news_item n join news_company c on c.news_id = n.id where n.source = 'web_search' and c.instrument_id = $1`, f.X).Scan(&saved)
	if saved != 1 {
		t.Fatalf("web find saved = %d", saved)
	}
	// second turn in the same session replays history as text
	fa2 := fa
	fa2.requests = nil
	if _, err := a.Run(ctx, RunRequest{UserID: f.A, Channel: "web", SessionID: res.SessionID, Text: "and now?"}, nil); err != nil {
		t.Fatal(err)
	}
	msgs := fa2.requests[0]["messages"].([]any)
	if len(msgs) != 3 || msgs[0].(map[string]any)["role"] != "user" || msgs[1].(map[string]any)["role"] != "assistant" {
		t.Fatalf("history = %v", msgs)
	}
	// B cannot use A's session
	if _, err := a.Run(ctx, RunRequest{UserID: f.B, Channel: "web", SessionID: res.SessionID, Text: "hi"}, nil); err != ErrSessionNotFound {
		t.Fatalf("B on A's session: %v", err)
	}
}

func TestSearchCapRemovesWebTools(t *testing.T) {
	tx := testTx(t)
	f := seed(t, tx)
	a, fa := newFakeAgent(t, tx)
	a.SearchCap = 2
	if _, err := tx.Exec(context.Background(), `insert into ai_usage (usage_date, user_id, model, purpose, web_searches)
		values ((now() at time zone 'Asia/Kolkata')::date, $1, $2, 'chat', 2)`, f.A, llm.ModelChat); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Run(context.Background(), RunRequest{UserID: f.A, Text: "news?"}, nil); err != nil {
		t.Fatal(err)
	}
	for _, tl := range fa.requests[0]["tools"].([]any) {
		if tl.(map[string]any)["name"] == "web_search" {
			t.Fatal("web_search offered after the daily cap")
		}
	}
	if !strings.Contains(fmt.Sprint(fa.requests[0]["system"]), "daily cap is used up") {
		t.Fatal("cap note missing from system prompt")
	}
}

func TestNotConfiguredAndResponder(t *testing.T) {
	tx := testTx(t)
	f := seed(t, tx)
	a := New(tx, nil, ist())
	var events []string
	res, err := a.Run(context.Background(), RunRequest{UserID: f.A, Text: "hello"}, func(e Event) { events = append(events, e.Name) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(res.Text, "AI not configured yet") || strings.Join(events, ",") != "session,delta,done" {
		t.Fatalf("text=%q events=%v", res.Text, events)
	}
	// chat.Responder contract: Default is set by init(); Telegram replies come back converted.
	if chat.Default == nil {
		t.Fatal("chat.Default is nil")
	}
	rep, err := a.Reply(context.Background(), chat.Request{UserID: f.A, Channel: "telegram", Text: "hi"})
	if err != nil || rep.SessionID == 0 || !strings.Contains(rep.Text, "AI not configured yet") {
		t.Fatalf("reply=%+v err=%v", rep, err)
	}
	// Telegram continues the recent session
	rep2, _ := a.Reply(context.Background(), chat.Request{UserID: f.A, Channel: "telegram", Text: "again"})
	if rep2.SessionID != rep.SessionID {
		t.Fatalf("telegram session not continued: %d vs %d", rep2.SessionID, rep.SessionID)
	}
	var _ chat.Responder = a
}

func TestCostAndDecode(t *testing.T) {
	u := llm.Usage{Model: llm.ModelChat, TokensIn: 1_000_000, TokensOut: 100_000, WebSearches: 3}
	if c := llm.Cost(u); c < 3.029 || c > 3.031 { // 2 + 1 + 0.03
		t.Fatalf("sonnet cost = %v", c)
	}
	if c := llm.Cost(llm.Usage{Model: llm.ModelFast, TokensIn: 1_000_000, TokensOut: 1_000_000}); c < 0.599 || c > 0.601 {
		t.Fatalf("haiku cost = %v", c)
	}
	var v struct{ A int }
	if err := llm.DecodeJSON("here:\n```json\n{\"A\": 3}\n```", &v); err != nil || v.A != 3 {
		t.Fatalf("decode: %v %v", err, v)
	}
}
