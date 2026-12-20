package bot

// Integration test against the local Postgres and a fake Bot API (httptest) reached through
// TELEGRAM_API_BASE. Runs only with
//
//	PREBELL_PG_TEST=postgresql://postgres:postgres@127.0.0.1:54322/postgres go test -run TestTelegramFlowPG -v ./internal/telegram/bot/
//
// It uses the account dev-p3@example.com (PREBELL_P3_EMAIL) and its Phase 2 portfolio, links a
// throw-away chat id, and unlinks + cleans its rows at the end.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"prebell/api/internal/alerts"
	"prebell/api/internal/chat"
	"prebell/api/internal/db"
	"prebell/api/internal/portfoliodb"
	"prebell/api/internal/telegram"
)

type botCall struct {
	Method string
	Body   map[string]any
}

type fakeBotAPI struct {
	mu    sync.Mutex
	calls []botCall
	next  int64
}

func (f *fakeBotAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/bot"), "/", 2)
	if len(parts) != 2 || parts[0] != "TEST:TOKEN" {
		http.Error(w, `{"ok":false,"error_code":401,"description":"Unauthorized"}`, 401)
		return
	}
	b, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(b, &body)
	f.mu.Lock()
	f.calls = append(f.calls, botCall{parts[1], body})
	f.next++
	id := f.next
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch parts[1] {
	case "sendMessage":
		fmt.Fprintf(w, `{"ok":true,"result":{"message_id":%d,"chat":{"id":1,"type":"private"},"date":0}}`, id)
	default:
		_, _ = io.WriteString(w, `{"ok":true,"result":true}`)
	}
}

func (f *fakeBotAPI) take() []botCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.calls
	f.calls = nil
	return out
}

func lastText(t *testing.T, calls []botCall) string {
	t.Helper()
	for i := len(calls) - 1; i >= 0; i-- {
		if calls[i].Method == "sendMessage" {
			return calls[i].Body["text"].(string)
		}
	}
	t.Fatalf("no sendMessage in %+v", calls)
	return ""
}

type stubResponder struct{ got []chat.Request }

func (s *stubResponder) Reply(_ context.Context, req chat.Request) (chat.Reply, error) {
	s.got = append(s.got, req)
	return chat.Reply{Text: "<b>Stub agent</b>: you asked " + telegram.Escape(req.Text)}, nil
}

func TestTelegramFlowPG(t *testing.T) {
	dsn := os.Getenv("PREBELL_PG_TEST")
	if dsn == "" {
		t.Skip("PREBELL_PG_TEST not set")
	}
	email := os.Getenv("PREBELL_P3_EMAIL")
	if email == "" {
		email = "dev-p3@example.com"
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	q := db.New(pool)
	var uid uuid.UUID
	if err := pool.QueryRow(ctx, `select id from app_user where email = $1`, email).Scan(&uid); err != nil {
		t.Skipf("test user %s missing: %v", email, err)
	}
	var alreadyLinked bool
	_ = pool.QueryRow(ctx, `select telegram_chat_id is not null from profile where user_id = $1`, uid).Scan(&alreadyLinked)
	if alreadyLinked {
		t.Skipf("%s has a linked Telegram chat: this test links a throw-away chat and unlinks at the end, so it only runs on an unlinked test account", email)
	}
	loc, _ := time.LoadLocation("Asia/Kolkata")
	chatID := int64(7_000_000_000 + rand.IntN(1_000_000))
	cleanup := func() {
		_, _ = pool.Exec(ctx, `update profile set telegram_chat_id = null, telegram_linked_at = null where user_id = $1`, uid)
		_, _ = pool.Exec(ctx, `delete from alert_event where user_id = $1 and dedupe_key like 'p3test:%'`, uid)
		_, _ = pool.Exec(ctx, `delete from alert_rule where user_id = $1 and kind = 'mute'`, uid)
		_, _ = pool.Exec(ctx, `delete from message_log where chat_id = $1`, chatID)
		_, _ = pool.Exec(ctx, `delete from telegram_link_code where user_id = $1`, uid)
	}
	cleanup()
	defer cleanup()

	fake := &fakeBotAPI{}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	t.Setenv("TELEGRAM_BOT_TOKEN", "TEST:TOKEN")
	t.Setenv("TELEGRAM_BOT_USERNAME", "PreBellTestBot")
	t.Setenv("TELEGRAM_WEBHOOK_SECRET", "s3cret")
	t.Setenv("TELEGRAM_API_BASE", srv.URL) // the override under test
	t.Setenv("APP_BASE_URL", "https://app.example.com")
	cfg := telegram.ConfigFromEnv()
	b := New(cfg, q, loc)
	stub := &stubResponder{}
	b.Responder = func() chat.Responder { return stub }
	updateID := int64(9_000_000_000 + rand.IntN(1_000_000))

	post := func(upd map[string]any, secret string) int {
		updateID++
		upd["update_id"] = updateID
		raw, _ := json.Marshal(upd)
		req := httptest.NewRequest(http.MethodPost, "/telegram/webhook", bytes.NewReader(raw))
		req.Header.Set("X-Telegram-Bot-Api-Secret-Token", secret)
		rec := httptest.NewRecorder()
		b.ServeHTTP(rec, req)
		return rec.Code
	}
	msg := func(text string) map[string]any {
		return map[string]any{"message": map[string]any{"message_id": 1, "date": 0, "text": text,
			"chat": map[string]any{"id": chatID, "type": "private"}, "from": map[string]any{"id": chatID, "first_name": "T"}}}
	}

	// 1. unlinked chat → "Not authorised"; wrong secret → 401
	if c := post(msg("/portfolio"), "nope"); c != 401 {
		t.Fatalf("wrong secret: %d", c)
	}
	if c := post(msg("/portfolio"), "s3cret"); c != 200 {
		t.Fatalf("status %d", c)
	}
	if txt := lastText(t, fake.take()); !strings.Contains(txt, "Not authorised") {
		t.Fatalf("unlinked reply: %s", txt)
	}

	// 2. link code → deep link → /start <code> links the chat
	code, exp, err := CreateLinkCode(ctx, q, uid, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if dl := cfg.DeepLink(code); dl != "https://t.me/PreBellTestBot?start="+code || time.Until(exp) > LinkCodeTTL {
		t.Fatalf("deep link %s exp %v", dl, exp)
	}
	post(msg("/start "+code), "s3cret")
	if txt := lastText(t, fake.take()); !strings.Contains(txt, "Connected") {
		t.Fatalf("start reply: %s", txt)
	}
	var linked *int64
	_ = pool.QueryRow(ctx, `select telegram_chat_id from profile where user_id = $1`, uid).Scan(&linked)
	if linked == nil || *linked != chatID {
		t.Fatalf("profile chat id = %v", linked)
	}
	t.Logf("linked %s → chat %d via /start %s", email, chatID, code)

	// 3. the same code again → refused (single use); an expired code → refused
	post(msg("/start "+code), "s3cret")
	if txt := lastText(t, fake.take()); !strings.Contains(txt, "expired or was already used") {
		t.Fatalf("reuse reply: %s", txt)
	}
	code2, _, _ := CreateLinkCode(ctx, q, uid, time.Now())
	_, _ = pool.Exec(ctx, `update telegram_link_code set expires_at = now() - interval '1 second' where code = $1`, code2)
	if _, err := Link(ctx, q, code2, chatID, time.Now()); err != ErrBadCode {
		t.Fatalf("expired code: %v", err)
	}

	// 4. update_id dedupe: deliver the exact same update twice → one reply
	updateID++
	dup := msg("/help")
	dup["update_id"] = updateID
	raw, _ := json.Marshal(dup)
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodPost, "/telegram/webhook", bytes.NewReader(raw))
		req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "s3cret")
		b.ServeHTTP(httptest.NewRecorder(), req)
	}
	if n := len(fake.take()); n != 1 {
		t.Fatalf("duplicate update produced %d calls", n)
	}

	// 5. /portfolio with the real Phase 2 numbers
	ov, err := portfoliodb.BuildOverview(ctx, q, uid, loc)
	if err != nil {
		t.Fatal(err)
	}
	post(msg("/portfolio"), "s3cret")
	pf := lastText(t, fake.take())
	if !strings.Contains(pf, telegram.INR(ov.Totals.Value, 0)) || !strings.Contains(pf, telegram.INR(ov.Totals.Invested, 0)) {
		t.Fatalf("/portfolio = %s\n(want value %s)", pf, telegram.INR(ov.Totals.Value, 0))
	}
	t.Logf("/portfolio reply:\n%s", pf)

	// 6. free text → stub responder (typing indicator first)
	post(msg("Why is my portfolio up today?"), "s3cret")
	calls := fake.take()
	if calls[0].Method != "sendChatAction" || calls[0].Body["action"] != "typing" {
		t.Fatalf("first call %+v", calls[0])
	}
	if txt := lastText(t, calls); !strings.Contains(txt, "Stub agent") || len(stub.got) != 1 || stub.got[0].Channel != "telegram" || stub.got[0].UserID != uid {
		t.Fatalf("agent reply %s / %+v", txt, stub.got)
	}
	// no responder → "not configured"
	b.Responder = func() chat.Responder { return nil }
	post(msg("hello"), "s3cret")
	if txt := lastText(t, fake.take()); !strings.Contains(txt, "not configured") {
		t.Fatalf("nil responder: %s", txt)
	}
	b.Responder = func() chat.Responder { return stub }

	// 7. /quote INFY, /gold, /nifty, /holidays, /starred, /mf answer from real data
	for _, cmd := range []string{"/quote INFY", "/gold", "/nifty", "/market", "/holidays", "/starred", "/mf", "/mute 2h", "/unmute"} {
		post(msg(cmd), "s3cret")
		txt := lastText(t, fake.take())
		t.Logf("%s →\n%s", cmd, txt)
		if strings.Contains(txt, "Unknown command") || txt == "" {
			t.Fatalf("%s: %s", cmd, txt)
		}
	}

	// 8. a queued alert goes out with inline buttons through the engine
	ok, err := alerts.Enqueue(ctx, q, alerts.Event{UserID: uid, Kind: alerts.KindTargetPrice, Severity: "critical", DedupeKey: "p3test:target:INFY",
		Message: "INFY hit your target", Payload: telegram.Payload{Title: "🎯 INFY hit your target ₹1,200.00", Lines: []string{"Price ₹1,201.00"},
			Buttons: telegram.StockButtons("INFY", true), URL: "/company/INFY"}})
	if err != nil || !ok {
		t.Fatalf("enqueue: %v %v", ok, err)
	}
	eng := &alerts.Engine{Q: q, Cfg: cfg, Sender: telegram.NewClient(cfg), Loc: loc, Limiter: alerts.NewLimiter(), Only: []uuid.UUID{uid}} // never another user's queue
	n, st, err := eng.Run(ctx, time.Now())
	if err != nil || n < 1 {
		t.Fatalf("engine: %d %+v %v", n, st, err)
	}
	calls = fake.take()
	var alertCall *botCall
	for i := range calls {
		if strings.Contains(fmt.Sprint(calls[i].Body["text"]), "INFY hit your target") {
			alertCall = &calls[i]
		}
	}
	if alertCall == nil {
		t.Fatalf("alert not sent: %+v", calls)
	}
	kb, _ := json.Marshal(alertCall.Body["reply_markup"])
	if !strings.Contains(string(kb), `"callback_data":"more:INFY"`) || !strings.Contains(string(kb), `"url":"https://app.example.com/company/INFY"`) ||
		!strings.Contains(string(kb), `"callback_data":"mute:INFY"`) {
		t.Fatalf("buttons = %s", kb)
	}
	t.Logf("alert sent: %v\nbuttons: %s", alertCall.Body["text"], kb)
	var status string
	_ = pool.QueryRow(ctx, `select status from alert_event where user_id = $1 and dedupe_key = 'p3test:target:INFY'`, uid).Scan(&status)
	if status != "sent" {
		t.Fatalf("status = %s", status)
	}
	// same dedupe key again → not inserted
	if ok, _ := alerts.Enqueue(ctx, q, alerts.Event{UserID: uid, Kind: "generic", Severity: "normal", DedupeKey: "p3test:target:INFY", Message: "x"}); ok {
		t.Fatal("dedupe failed")
	}

	// 9. callback: Mute INFY 1 day → mute rule; a new INFY alert is then muted, not sent
	cb := map[string]any{"callback_query": map[string]any{"id": "cbq1", "data": "mute:INFY", "from": map[string]any{"id": chatID, "first_name": "T"},
		"message": map[string]any{"message_id": 5, "date": 0, "chat": map[string]any{"id": chatID, "type": "private"}}}}
	post(cb, "s3cret")
	calls = fake.take()
	if len(calls) != 1 || calls[0].Method != "answerCallbackQuery" || !strings.Contains(fmt.Sprint(calls[0].Body["text"]), "Muted INFY") {
		t.Fatalf("callback calls %+v", calls)
	}
	infy := int64(0)
	_ = pool.QueryRow(ctx, `select id from instrument where nse_symbol = 'INFY'`).Scan(&infy)
	_, _ = alerts.Enqueue(ctx, q, alerts.Event{UserID: uid, Kind: alerts.KindPriceMove, Severity: "critical", DedupeKey: "p3test:move:INFY",
		Message: "INFY +6%", InstrumentID: &infy})
	if _, _, err := eng.Run(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	_ = pool.QueryRow(ctx, `select status from alert_event where user_id = $1 and dedupe_key = 'p3test:move:INFY'`, uid).Scan(&status)
	if status != "muted" {
		t.Fatalf("muted symbol status = %s", status)
	}

	// 10. /stop unlinks
	post(msg("/stop"), "s3cret")
	if txt := lastText(t, fake.take()); !strings.Contains(txt, "Disconnected") {
		t.Fatalf("/stop: %s", txt)
	}
	linked = nil
	_ = pool.QueryRow(ctx, `select telegram_chat_id from profile where user_id = $1`, uid).Scan(&linked)
	if linked != nil {
		t.Fatal("still linked after /stop")
	}
}
