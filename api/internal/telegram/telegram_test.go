package telegram

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"unicode/utf16"

	"github.com/shopspring/decimal"
)

func TestEscape(t *testing.T) {
	got := Escape(`M&M <b>"up"</b> > 5%`)
	want := `M&amp;M &lt;b&gt;"up"&lt;/b&gt; &gt; 5%`
	if got != want {
		t.Fatalf("Escape = %q, want %q", got, want)
	}
	if StripTags("<b>A &amp; B</b>") != "A & B" {
		t.Fatal("StripTags")
	}
}

func units(s string) int { return len(utf16.Encode([]rune(s))) }

func TestSplit4096(t *testing.T) {
	if p := Split("short", MaxMessageLen); len(p) != 1 || p[0] != "short" {
		t.Fatalf("short: %v", p)
	}
	// 300 lines of 30 chars ≈ 9,300 → 3 parts, each ≤ 4096, cut on line boundaries, nothing lost
	var lines []string
	for i := 0; i < 300; i++ {
		lines = append(lines, strings.Repeat("x", 29))
	}
	text := strings.Join(lines, "\n")
	parts := Split(text, MaxMessageLen)
	if len(parts) != 3 {
		t.Fatalf("parts = %d", len(parts))
	}
	total := 0
	for _, p := range parts {
		if units(p) > MaxMessageLen {
			t.Fatalf("part too long: %d", units(p))
		}
		if strings.HasPrefix(p, "\n") || strings.HasSuffix(p, "\n") {
			t.Fatal("part not trimmed at a line break")
		}
		total += len(strings.Split(p, "\n"))
	}
	if total != 300 {
		t.Fatalf("lines after split = %d", total)
	}
	// emoji count as 2 UTF-16 units each; one long word with no spaces → hard cut, valid UTF-8
	emoji := strings.Repeat("📈", 3000) // 6000 units
	ep := Split(emoji, MaxMessageLen)
	if len(ep) != 2 || units(ep[0]) > MaxMessageLen || ep[0]+ep[1] != emoji {
		t.Fatalf("emoji split: %d parts, first %d units", len(ep), units(ep[0]))
	}
	// never cut inside a tag
	tagged := strings.Repeat("a", 4090) + " <b>bold</b>"
	tp := Split(tagged, MaxMessageLen)
	for _, p := range tp {
		if strings.Count(p, "<") != strings.Count(p, ">") {
			t.Fatalf("cut inside a tag: %q", p[len(p)-10:])
		}
	}
}

func TestFormatAlertAndKeyboard(t *testing.T) {
	cfg := Config{AppBaseURL: "https://app.example.com"}
	p, _ := json.Marshal(Payload{Title: "INFY ▲ +5.20% today", Lines: []string{"Price ₹1,234 < target & more"},
		Buttons: StockButtons("INFY", true), URL: "/company/INFY"})
	text, kb := FormatAlert(cfg, "critical", "fallback", p)
	if !strings.HasPrefix(text, "🚨 <b>INFY ▲ +5.20% today</b>\n\n") || !strings.Contains(text, "&lt; target &amp; more") {
		t.Fatalf("text = %q", text)
	}
	if kb == nil || len(kb.InlineKeyboard) != 2 {
		t.Fatalf("keyboard rows = %+v", kb)
	}
	flat := []InlineKeyboardButton{}
	for _, r := range kb.InlineKeyboard {
		flat = append(flat, r...)
	}
	if flat[0].CallbackData != "more:INFY" || flat[1].URL != "https://app.example.com/company/INFY" ||
		flat[2].CallbackData != "mute:INFY" || flat[3].CallbackData != "unstar:INFY" {
		t.Fatalf("buttons = %+v", flat)
	}
	// localhost website → URL buttons dropped (Telegram rejects them)
	_, kb2 := FormatAlert(Config{AppBaseURL: "http://localhost:4200"}, "normal", "x", p)
	for _, r := range kb2.InlineKeyboard {
		for _, b := range r {
			if b.URL != "" {
				t.Fatal("localhost URL button kept")
			}
		}
	}
	// Phase 5 style: open:SYM → company page link
	kb4 := Keyboard(cfg, []Button{{Text: "Open", Action: "open:tcs"}, {Text: "Full analysis", Action: "report:TCS"}}, "")
	if kb4.InlineKeyboard[0][0].URL != "https://app.example.com/company/TCS" || kb4.InlineKeyboard[0][1].CallbackData != "report:TCS" {
		t.Fatalf("open/report = %+v", kb4)
	}
	// message fallback when payload is empty
	text3, kb3 := FormatAlert(cfg, "normal", "Job failed\nbhavcopy: timeout <5s>", []byte(`{}`))
	if text3 != "🔔 <b>Job failed</b>\n\nbhavcopy: timeout &lt;5s&gt;" || kb3 != nil {
		t.Fatalf("fallback = %q %v", text3, kb3)
	}
}

func TestParseAction(t *testing.T) {
	cases := map[string][2]string{
		"more:infy":         {"more", "INFY"},
		"mute:M&M":          {"mute", "M&M"},
		"unstar:tatamotors": {"unstar", "TATAMOTORS"},
		"url:/company/INFY": {"url", "/company/INFY"},
		"garbage":           {"garbage", ""},
		"report:tcs":        {"report", "TCS"},
	}
	for in, want := range cases {
		k, a := ParseAction(in)
		if k != want[0] || a != want[1] {
			t.Errorf("ParseAction(%q) = %q,%q want %v", in, k, a, want)
		}
	}
}

func TestINR(t *testing.T) {
	cases := map[string]string{"1234567.5": "₹12,34,567.50", "999": "₹999.00", "-1000": "−₹1,000.00", "100000": "₹1,00,000.00"}
	for in, want := range cases {
		if got := INR(decimal.RequireFromString(in), 2); got != want {
			t.Errorf("INR(%s) = %s want %s", in, got, want)
		}
	}
	if Pct(decimal.RequireFromString("-1.5")) != "−1.50%" || SignedINR(decimal.NewFromInt(2345), 0) != "+₹2,345" {
		t.Error("Pct/SignedINR")
	}
}

// fakeAPI is a minimal Bot API (httptest) recording calls.
type fakeAPI struct {
	mu    sync.Mutex
	calls []map[string]any
	resp  func(method string, body map[string]any) (int, string)
}

func (f *fakeAPI) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/botTEST:TOKEN/") {
			t.Errorf("path %s", r.URL.Path)
		}
		method := strings.TrimPrefix(r.URL.Path, "/botTEST:TOKEN/")
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		body["_method"] = method
		f.mu.Lock()
		f.calls = append(f.calls, body)
		f.mu.Unlock()
		code, out := 200, `{"ok":true,"result":{"message_id":42,"chat":{"id":1,"type":"private"}}}`
		if f.resp != nil {
			code, out = f.resp(method, body)
		}
		w.WriteHeader(code)
		_, _ = io.WriteString(w, out)
	})
}

func TestClientSendAndErrors(t *testing.T) {
	f := &fakeAPI{}
	srv := httptest.NewServer(f.handler(t))
	defer srv.Close()
	c := &Client{Token: "TEST:TOKEN", BaseURL: srv.URL}
	kb := &InlineKeyboardMarkup{InlineKeyboard: [][]InlineKeyboardButton{{{Text: "Full analysis", CallbackData: "more:INFY"}}}}
	m, err := c.SendMessage(context.Background(), OutMessage{ChatID: 7, Text: "<b>hi</b>", Markup: kb})
	if err != nil || m.MessageID != 42 {
		t.Fatalf("send: %v %+v", err, m)
	}
	call := f.calls[0]
	if call["_method"] != "sendMessage" || call["parse_mode"] != "HTML" || call["chat_id"].(float64) != 7 {
		t.Fatalf("call = %v", call)
	}
	if rm := call["reply_markup"].(map[string]any); len(rm["inline_keyboard"].([]any)) != 1 {
		t.Fatalf("reply_markup = %v", rm)
	}

	// 429 → APIError with retry_after; never leaks the token
	f.resp = func(string, map[string]any) (int, string) {
		return 429, `{"ok":false,"error_code":429,"description":"Too Many Requests: retry after 7","parameters":{"retry_after":7}}`
	}
	_, err = c.SendMessage(context.Background(), OutMessage{ChatID: 7, Text: "x"})
	if RetryAfter(err).Seconds() != 7 || IsPermanent(err) || strings.Contains(err.Error(), "TEST:TOKEN") {
		t.Fatalf("429 err = %v", err)
	}
	// 403 blocked → permanent
	f.resp = func(string, map[string]any) (int, string) {
		return 403, `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`
	}
	_, err = c.SendMessage(context.Background(), OutMessage{ChatID: 7, Text: "x"})
	if !IsPermanent(err) {
		t.Fatalf("403 should be permanent: %v", err)
	}
	// network error: no token in the message
	bad := &Client{Token: "TEST:TOKEN", BaseURL: "http://127.0.0.1:1"}
	if _, err := bad.SendMessage(context.Background(), OutMessage{ChatID: 1, Text: "x"}); err == nil || strings.Contains(err.Error(), "TOKEN") {
		t.Fatalf("network err = %v", err)
	}
	// no token → ErrNotConfigured
	if _, err := (&Client{}).SendMessage(context.Background(), OutMessage{ChatID: 1, Text: "x"}); err != ErrNotConfigured {
		t.Fatalf("no token: %v", err)
	}
}

func TestSendLongSplitsAndFallsBackToPlain(t *testing.T) {
	f := &fakeAPI{}
	f.resp = func(method string, body map[string]any) (int, string) {
		if body["parse_mode"] == "HTML" && strings.Contains(body["text"].(string), "<b>broken") {
			return 400, `{"ok":false,"error_code":400,"description":"Bad Request: can't parse entities: unclosed tag"}`
		}
		return 200, `{"ok":true,"result":{"message_id":1,"chat":{"id":1,"type":"private"}}}`
	}
	srv := httptest.NewServer(f.handler(t))
	defer srv.Close()
	c := &Client{Token: "TEST:TOKEN", BaseURL: srv.URL}
	long := strings.Repeat("line of text\n", 700) // ~9,100 chars → 3 parts
	kb := &InlineKeyboardMarkup{InlineKeyboard: [][]InlineKeyboardButton{{{Text: "x", CallbackData: "more:X"}}}}
	msgs, err := c.SendLong(context.Background(), OutMessage{ChatID: 1, Text: long, Markup: kb})
	if err != nil || len(msgs) != 3 || len(f.calls) != 3 {
		t.Fatalf("SendLong: %v msgs=%d calls=%d", err, len(msgs), len(f.calls))
	}
	if f.calls[0]["reply_markup"] != nil || f.calls[2]["reply_markup"] == nil {
		t.Fatal("buttons must be on the last part only")
	}
	f.calls = nil
	if _, err := c.SendLong(context.Background(), OutMessage{ChatID: 1, Text: "<b>broken &amp; text"}); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 2 || f.calls[1]["parse_mode"] != nil || f.calls[1]["text"] != "broken & text" {
		t.Fatalf("plain fallback calls = %v", f.calls)
	}
}
