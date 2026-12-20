package bot

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"prebell/api/internal/telegram"
)

func TestParseCommand(t *testing.T) {
	cases := map[string][2]string{
		"/quote INFY":            {"quote", "INFY"},
		"/quote@MyStockBot infy": {"quote", "infy"},
		"/START abc_DEF-1":       {"start", "abc_DEF-1"},
		"/portfolio":             {"portfolio", ""},
		"/mute   2h ":            {"mute", "2h"},
	}
	for in, want := range cases {
		c, a := ParseCommand(in)
		if c != want[0] || a != want[1] {
			t.Errorf("ParseCommand(%q) = %q,%q", in, c, a)
		}
	}
}

func TestParseMute(t *testing.T) {
	ok := map[string]time.Duration{"": 2 * time.Hour, "2h": 2 * time.Hour, "30m": 30 * time.Minute, "1d": 24 * time.Hour, "3": 3 * time.Hour}
	for in, want := range ok {
		if d, good := ParseMute(in); !good || d != want {
			t.Errorf("ParseMute(%q) = %v %v", in, d, good)
		}
	}
	for _, bad := range []string{"8d", "0h", "abc", "-1h"} {
		if _, good := ParseMute(bad); good {
			t.Errorf("ParseMute(%q) should fail", bad)
		}
	}
}

func TestNewCode(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		c, err := NewCode()
		if err != nil || len(c) != 16 || strings.Trim(c, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-") != "" || seen[c] {
			t.Fatalf("code %q err %v", c, err)
		}
		seen[c] = true
	}
}

func TestDropButton(t *testing.T) {
	m := &telegram.InlineKeyboardMarkup{InlineKeyboard: [][]telegram.InlineKeyboardButton{
		{{Text: "Full analysis", CallbackData: "more:INFY"}, {Text: "Unstar", CallbackData: "unstar:INFY"}},
		{{Text: "Mute", CallbackData: "mute:INFY"}},
	}}
	out := DropButton(m, "unstar:INFY")
	if len(out.InlineKeyboard) != 2 || len(out.InlineKeyboard[0]) != 1 || out.InlineKeyboard[0][0].CallbackData != "more:INFY" {
		t.Fatalf("DropButton = %+v", out)
	}
}

type nopAPI struct{}

func (nopAPI) SendLong(context.Context, telegram.OutMessage) ([]telegram.Message, error) {
	return nil, nil
}
func (nopAPI) AnswerCallbackQuery(context.Context, string, string) error { return nil }
func (nopAPI) SendChatAction(context.Context, int64, string) error       { return nil }
func (nopAPI) EditMessageReplyMarkup(context.Context, int64, int64, *telegram.InlineKeyboardMarkup) error {
	return nil
}

func TestWebhookSecret(t *testing.T) {
	// not configured → 503 (no secret) — never processes updates
	b := &Bot{Cfg: telegram.Config{Token: "x"}, TG: nopAPI{}}
	rec := httptest.NewRecorder()
	b.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/telegram/webhook", strings.NewReader(`{"update_id":1}`)))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no secret: %d", rec.Code)
	}
	b.Cfg.WebhookSecret = "s3cret"
	for _, hdr := range []string{"", "wrong", "s3cret2"} {
		rec = httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/telegram/webhook", strings.NewReader(`{"update_id":1}`))
		if hdr != "" {
			req.Header.Set("X-Telegram-Bot-Api-Secret-Token", hdr)
		}
		b.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("secret %q: %d", hdr, rec.Code)
		}
	}
	// right secret but junk body → 400 (before any DB work)
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/telegram/webhook", strings.NewReader(`not json`))
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "s3cret")
	b.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad body: %d", rec.Code)
	}
	// no token → 503 even with a secret
	b2 := &Bot{Cfg: telegram.Config{WebhookSecret: "s3cret"}}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/telegram/webhook", strings.NewReader(`{"update_id":1}`))
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "s3cret")
	b2.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no token: %d", rec.Code)
	}
}

func TestAgentText(t *testing.T) {
	// the agent's own Sources block gets the 📚 header, nothing is added twice
	in := "Answer\n\n<b>Sources</b>\n• <a href=\"https://a.com/x\">A</a>"
	if got := AgentText(in, []string{"https://a.com/x"}); got != "Answer\n\n📚 <b>Sources</b>\n• <a href=\"https://a.com/x\">A</a>" {
		t.Fatalf("got %q", got)
	}
	// unlisted sources become short links; ones already in the text are skipped
	got := AgentText("See https://b.com/y", []string{"https://b.com/y", "https://www.livemint.com/z?a=1&b=2"})
	if got != "See https://b.com/y\n\n📚 <b>Sources</b>\n• <a href=\"https://www.livemint.com/z?a=1&amp;b=2\">livemint.com</a>" {
		t.Fatalf("got %q", got)
	}
	if !strings.HasPrefix(helpText(), "🤖 <b>PreBell commands</b>\n<i>Tap a command or type it</i>\n\n/portfolio — ") {
		t.Fatalf("help %q", helpText())
	}
}
