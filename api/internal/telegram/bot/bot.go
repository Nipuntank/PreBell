// Package bot is the Telegram webhook: secret check, update_id dedupe, account linking (/start <code>),
// commands (§10.5), inline-button callbacks and free text → the AI agent (chat.Default).
package bot

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"prebell/api/internal/alerts"
	"prebell/api/internal/briefs"
	"prebell/api/internal/chat"
	"prebell/api/internal/db"
	"prebell/api/internal/market"
	"prebell/api/internal/telegram"
)

// API is the part of *telegram.Client the bot uses (a fake in tests).
type API interface {
	SendLong(ctx context.Context, m telegram.OutMessage) ([]telegram.Message, error)
	AnswerCallbackQuery(ctx context.Context, id, text string) error
	SendChatAction(ctx context.Context, chatID int64, action string) error
	EditMessageReplyMarkup(ctx context.Context, chatID, messageID int64, markup *telegram.InlineKeyboardMarkup) error
}

type Bot struct {
	Cfg       telegram.Config
	TG        API // nil when TELEGRAM_BOT_TOKEN is empty
	Q         *db.Queries
	Loc       *time.Location
	Cal       *market.Calendar
	Briefs    *briefs.Builder
	Responder func() chat.Responder // nil → chat.Default
	Now       func() time.Time
}

// New builds a bot from config; TG stays nil without a token.
func New(cfg telegram.Config, q *db.Queries, loc *time.Location) *Bot {
	b := &Bot{Cfg: cfg, Q: q, Loc: loc, Cal: market.NewCalendar(q, loc), Briefs: &briefs.Builder{Q: q, Loc: loc, Cfg: cfg}}
	if cfg.Enabled() {
		b.TG = telegram.NewClient(cfg)
	}
	return b
}

func (b *Bot) now() time.Time {
	if b.Now != nil {
		return b.Now().In(b.Loc)
	}
	return time.Now().In(b.Loc)
}

func (b *Bot) responder() chat.Responder {
	if b.Responder != nil {
		return b.Responder()
	}
	return chat.Default
}

// LinkCodeTTL: a Connect-Telegram code is valid for 10 minutes and works once.
const LinkCodeTTL = 10 * time.Minute

// NewCode returns a random code usable as a t.me ?start= parameter ([A-Za-z0-9_-], 16 chars).
func NewCode() (string, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// CreateLinkCode replaces the user's unused codes with a fresh one.
func CreateLinkCode(ctx context.Context, q *db.Queries, userID uuid.UUID, now time.Time) (string, time.Time, error) {
	code, err := NewCode()
	if err != nil {
		return "", time.Time{}, err
	}
	exp := now.Add(LinkCodeTTL)
	if err := q.DeleteUnusedLinkCodes(ctx, userID); err != nil {
		return "", time.Time{}, err
	}
	if err := q.CreateLinkCode(ctx, db.CreateLinkCodeParams{Code: code, UserID: userID, ExpiresAt: pgtype.Timestamptz{Time: exp, Valid: true}}); err != nil {
		return "", time.Time{}, err
	}
	return code, exp, nil
}

// ErrBadCode: unknown, expired or already used.
var ErrBadCode = errors.New("invalid or expired code")

// Link consumes a code (single use, unexpired) and links chatID to its user. A chat linked to another
// user moves to this one.
func Link(ctx context.Context, q *db.Queries, code string, chatID int64, now time.Time) (uuid.UUID, error) {
	if code == "" || len(code) > 64 {
		return uuid.Nil, ErrBadCode
	}
	uid, err := q.ConsumeLinkCode(ctx, db.ConsumeLinkCodeParams{Code: code, Now: pgtype.Timestamptz{Time: now, Valid: true}})
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrBadCode
	}
	if err != nil {
		return uuid.Nil, err
	}
	if err := q.ClearChatID(ctx, &chatID); err != nil {
		return uuid.Nil, err
	}
	if _, err := q.SetChatID(ctx, db.SetChatIDParams{UserID: uid, ChatID: &chatID}); err != nil {
		return uuid.Nil, err
	}
	if err := alerts.EnsureDefaults(ctx, q, uid); err != nil {
		return uuid.Nil, err
	}
	return uid, nil
}

// ServeHTTP is POST /telegram/webhook (outside /api auth). Always answers 200 for a valid request so
// Telegram doesn't retry; a re-delivered update_id is ignored.
func (b *Bot) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if b.Cfg.WebhookSecret == "" || b.TG == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "telegram not configured"})
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Telegram-Bot-Api-Secret-Token")), []byte(b.Cfg.WebhookSecret)) != 1 {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	var upd telegram.Update
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&upd); err != nil || upd.UpdateID == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad update"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 55*time.Second)
	defer cancel()
	if err := b.HandleUpdate(ctx, upd); err != nil {
		slog.Error("telegram update", "update_id", upd.UpdateID, "err", err)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// session is the linked user behind a chat (nil user = not linked).
type session struct {
	chatID int64
	user   *db.UserByChatIDRow
}

func (s session) uid() pgtype.UUID {
	if s.user == nil {
		return pgtype.UUID{}
	}
	return pgtype.UUID{Bytes: s.user.ID, Valid: true}
}

// HandleUpdate processes one update. Duplicate update_ids return nil without doing anything.
func (b *Bot) HandleUpdate(ctx context.Context, upd telegram.Update) error {
	var chatID int64
	kind := "message"
	msg := upd.Message
	switch {
	case msg != nil:
		chatID = msg.Chat.ID
	case upd.CallbackQuery != nil && upd.CallbackQuery.Message != nil:
		chatID, kind = upd.CallbackQuery.Message.Chat.ID, "callback"
	default:
		// edited messages etc.: record for dedupe, nothing to do
		_, err := b.Q.InsertInbound(ctx, db.InsertInboundParams{Kind: "other", UpdateID: &upd.UpdateID})
		return err
	}
	s := session{chatID: chatID}
	u, err := b.Q.UserByChatID(ctx, &chatID)
	switch {
	case err == nil:
		s.user = &u
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	}
	n, err := b.Q.InsertInbound(ctx, db.InsertInboundParams{UserID: s.uid(), Kind: kind, ChatID: &chatID, UpdateID: &upd.UpdateID})
	if err != nil {
		return err
	}
	if n == 0 {
		return nil // already handled (Telegram re-delivery)
	}
	if kind == "callback" {
		return b.handleCallback(ctx, s, upd.CallbackQuery)
	}
	if msg.Chat.Type != "" && msg.Chat.Type != "private" {
		return b.reply(ctx, s, "This bot works in private chats only.", nil)
	}
	text := strings.TrimSpace(msg.Text)
	if text == "" {
		return nil
	}
	if strings.HasPrefix(text, "/") {
		cmd, arg := ParseCommand(text)
		return b.handleCommand(ctx, s, cmd, arg)
	}
	if s.user == nil {
		return b.notAuthorised(ctx, s)
	}
	return b.askAgent(ctx, s, text)
}

// RunCommand answers "/cmd arg" for a linked chat exactly as if the user had sent it (no inbound
// update is recorded), e.g. to push a preview of a reply.
func (b *Bot) RunCommand(ctx context.Context, chatID int64, text string) error {
	if b.TG == nil {
		return errors.New("telegram not configured")
	}
	u, err := b.Q.UserByChatID(ctx, &chatID)
	if err != nil {
		return err
	}
	cmd, arg := ParseCommand(text)
	return b.handleCommand(ctx, session{chatID: chatID, user: &u}, cmd, arg)
}

// ParseCommand splits "/quote@MyBot infy" → ("quote", "infy").
func ParseCommand(text string) (string, string) {
	head, arg, _ := strings.Cut(strings.TrimSpace(text), " ")
	head = strings.TrimPrefix(head, "/")
	head, _, _ = strings.Cut(head, "@")
	return strings.ToLower(head), strings.TrimSpace(arg)
}

func (b *Bot) notAuthorised(ctx context.Context, s session) error {
	return b.reply(ctx, s, "⛔ Not authorised. Open <b>Settings → Connect Telegram</b> on the PreBell website to link this chat.", nil)
}

// reply sends HTML (split at 4,096) and logs it.
func (b *Bot) reply(ctx context.Context, s session, html string, markup *telegram.InlineKeyboardMarkup) error {
	if err := alerts.Shared.Wait(ctx, s.chatID); err != nil {
		return err
	}
	chatID := s.chatID
	msgs, err := b.TG.SendLong(ctx, telegram.OutMessage{ChatID: chatID, Text: html, Markup: markup})
	status, errText := "sent", (*string)(nil)
	if err != nil {
		status = "failed"
		e := err.Error()
		errText = &e
	}
	var pid *string
	if len(msgs) > 0 {
		v := strconv.FormatInt(msgs[len(msgs)-1].MessageID, 10)
		pid = &v
	}
	_, _ = b.Q.LogMessage(ctx, db.LogMessageParams{UserID: s.uid(), Kind: "reply", Status: status, ChatID: &chatID, ProviderMessageID: pid, Error: errText})
	return err
}

// AgentText tidies an agent answer (already Telegram HTML): the agent's own "Sources" block gets the
// 📚 header, and sources it did not list are added as short links (the site name), at most 5.
func AgentText(out string, sources []string) string {
	const plain = "\n\n<b>Sources</b>\n"
	if strings.Contains(out, plain) {
		return strings.Replace(out, plain, "\n\n📚 <b>Sources</b>\n", 1)
	}
	var links []string
	for _, src := range sources {
		if len(links) == 5 {
			break
		}
		if strings.Contains(out, src) {
			continue
		}
		if l := telegram.Link(src, siteName(src)); l != "" {
			links = append(links, telegram.Bullet(l))
		}
	}
	return telegram.Blocks(out, telegram.Section("📚 <b>Sources</b>", links...))
}

// siteName: "https://www.livemint.com/x" → "livemint.com".
func siteName(u string) string {
	if pu, err := url.Parse(u); err == nil && pu.Host != "" {
		return strings.TrimPrefix(pu.Host, "www.")
	}
	return u
}

// askAgent sends free text (or /more) to chat.Default with a typing indicator.
func (b *Bot) askAgent(ctx context.Context, s session, text string) error {
	r := b.responder()
	if r == nil {
		return b.reply(ctx, s, "🤖 The AI agent is not configured yet. Commands still work — try /portfolio or /quote INFY.", nil)
	}
	_ = b.TG.SendChatAction(ctx, s.chatID, "typing")
	// keep "typing…" alive while the agent works (Telegram shows it ~5 s)
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(4 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-t.C:
				_ = b.TG.SendChatAction(ctx, s.chatID, "typing")
			}
		}
	}()
	actx, cancel := context.WithTimeout(ctx, 50*time.Second)
	rep, err := r.Reply(actx, chat.Request{UserID: s.user.ID, Channel: "telegram", Text: text})
	cancel()
	close(done)
	if err != nil {
		slog.Error("agent reply", "err", err)
		return b.reply(ctx, s, "Sorry — the agent could not answer just now. Please try again in a minute.", nil)
	}
	out := strings.TrimSpace(rep.Text)
	if out == "" {
		out = "(no answer)"
	}
	return b.reply(ctx, s, AgentText(out, rep.Sources), nil)
}
