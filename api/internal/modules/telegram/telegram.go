package telegram

import (
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"prebell/api/internal/auth"
	"prebell/api/internal/httpx"
	"prebell/api/internal/modules"
	"prebell/api/internal/telegram"
	"prebell/api/internal/telegram/bot"
)

var (
	botOnce sync.Once
	botInst *bot.Bot
)

// Bot is the Telegram bot, built once from TELEGRAM_* env (TG nil without a token). The webhook, the
// settings page and the test message share it.
func Bot(d *modules.Deps) *bot.Bot {
	botOnce.Do(func() { botInst = bot.New(telegram.ConfigFromEnv(), d.Q, d.Cfg.Location) })
	return botInst
}

// LinkView is the caller's Telegram link state (also part of GET /notifications/settings).
type LinkView struct {
	Configured  bool       `json:"configured"`  // bot token set
	BotUsername string     `json:"botUsername"` // for the deep link
	Webhook     bool       `json:"webhook"`     // webhook secret set (two-way chat works)
	Linked      bool       `json:"linked"`
	LinkedAt    *time.Time `json:"linkedAt"`
}

// LinkStatus loads the signed-in user's LinkView.
func LinkStatus(r *http.Request, d *modules.Deps) (LinkView, error) {
	b := Bot(d)
	v := LinkView{Configured: b.Cfg.Enabled(), BotUsername: b.Cfg.Username, Webhook: b.Cfg.WebhookSecret != ""}
	st, err := d.Q.LinkState(r.Context(), auth.FromContext(r.Context()).ID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return v, err
	}
	if st.TelegramChatID != nil {
		v.Linked = true
		if st.TelegramLinkedAt.Valid {
			t := st.TelegramLinkedAt.Time
			v.LinkedAt = &t
		}
	}
	return v, nil
}

func (s *handlers) telegramStatus(w http.ResponseWriter, r *http.Request) {
	v, err := LinkStatus(r, s.Deps)
	if err != nil {
		httpx.NotFoundOrFail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, v)
}

func (s *handlers) linkCode(w http.ResponseWriter, r *http.Request) {
	u := auth.FromContext(r.Context())
	b := Bot(s.Deps)
	code, exp, err := bot.CreateLinkCode(r.Context(), s.Q, u.ID, time.Now())
	if err != nil {
		httpx.NotFoundOrFail(w, err)
		return
	}
	out := map[string]any{"code": code, "expiresAt": exp, "configured": b.Cfg.Enabled(), "botUsername": b.Cfg.Username,
		"command": "/start " + code}
	if dl := b.Cfg.DeepLink(code); dl != "" {
		out["deepLink"] = dl
	} else {
		out["deepLink"] = nil
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *handlers) unlink(w http.ResponseWriter, r *http.Request) {
	u := auth.FromContext(r.Context())
	old, err := s.Q.UnlinkUser(r.Context(), u.ID)
	if err != nil {
		httpx.NotFoundOrFail(w, err)
		return
	}
	b := Bot(s.Deps)
	if old != 0 && b.TG != nil {
		_, _ = b.TG.SendLong(r.Context(), telegram.OutMessage{ChatID: old, Text: "👋 Disconnected from the PreBell website."})
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "wasLinked": old != 0})
}
