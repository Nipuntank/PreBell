package configuration

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"prebell/api/internal/agent"
	"prebell/api/internal/alerts"
	"prebell/api/internal/auth"
	"prebell/api/internal/httpx"
	"prebell/api/internal/llm"
	"prebell/api/internal/modules"
	telegramapi "prebell/api/internal/modules/telegram"
	"prebell/api/internal/telegram"
)

// ---- AI provider choice: analytics_config['ai_provider'] = {"provider": "gemini", "by": "<user id>"} ----

const providerKey = "ai_provider"

var syncOnce sync.Once

// startProviderSync loads the saved choice at startup and re-reads it every 2 minutes, so every API
// instance follows a switch made on another one. Without a database (route tests) it does nothing.
func startProviderSync(d *modules.Deps) {
	if d.Pool == nil {
		return
	}
	syncOnce.Do(func() {
		load := func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			p, err := loadProvider(ctx, d)
			if err != nil {
				slog.Warn("configuration: load ai provider", "err", err)
				return
			}
			if p != llm.ProviderOverride() {
				llm.SetProviderOverride(p)
				slog.Info("configuration: ai provider choice", "provider", p, "active", llm.ActiveProvider())
			}
		}
		load()
		go func() {
			for range time.Tick(2 * time.Minute) {
				load()
			}
		}()
	})
}

func loadProvider(ctx context.Context, d *modules.Deps) (llm.Provider, error) {
	var raw []byte
	err := d.Pool.QueryRow(ctx, `select value from analytics_config where key = $1`, providerKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var v struct {
		Provider string `json:"provider"`
	}
	_ = json.Unmarshal(raw, &v)
	return llm.ParseProvider(v.Provider), nil
}

type providerReq struct {
	Provider string `json:"provider"` // gemini | claude | auto
}

func (s *handlers) putProvider(w http.ResponseWriter, r *http.Request) {
	u := auth.FromContext(r.Context())
	if !s.Cfg.CanConfigure(u.Email) {
		httpx.WriteError(w, http.StatusForbidden, "Only the server's configuration admins (CONFIG_ADMIN_EMAILS) can switch the AI provider.")
		return
	}
	var in providerReq
	if err := httpx.ReadJSON(r, &in); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "bad JSON")
		return
	}
	ctx := r.Context()
	choice := strings.ToLower(strings.TrimSpace(in.Provider))
	if choice == "auto" || choice == "" {
		if _, err := s.Pool.Exec(ctx, `delete from analytics_config where key = $1`, providerKey); err != nil {
			httpx.Fail(w, err)
			return
		}
		llm.SetProviderOverride("")
	} else {
		p := llm.ParseProvider(choice)
		if p == "" {
			httpx.WriteError(w, http.StatusBadRequest, `provider must be "gemini", "claude" or "auto"`)
			return
		}
		if !llm.KeySet(p) {
			httpx.WriteError(w, http.StatusBadRequest, keyVar(p)+" is not set on the server, so "+label(p)+" cannot be used. Add it to api/.env and restart the API.")
			return
		}
		val, _ := json.Marshal(map[string]string{"provider": string(p), "by": u.ID.String()})
		if _, err := s.Pool.Exec(ctx, `insert into analytics_config (key, value, updated_at) values ($1, $2, now())
			on conflict (key) do update set value = excluded.value, updated_at = now()`, providerKey, val); err != nil {
			httpx.Fail(w, err)
			return
		}
		llm.SetProviderOverride(p)
	}
	agent.Shared() // rebuild the chat agent on the new provider now rather than on the next message
	slog.Info("configuration: ai provider switched", "choice", choice, "active", llm.ActiveProvider(), "by", u.ID)
	httpx.WriteJSON(w, http.StatusOK, s.aiView(ctx, u))
}

// ---- GET /configuration ----

func (s *handlers) get(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := auth.FromContext(ctx)
	tg, err := s.telegramView(r, r.URL.Query().Get("refresh") == "1")
	if err != nil {
		httpx.NotFoundOrFail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"canConfigure": s.Cfg.CanConfigure(u.Email),
		"adminsSet":    len(s.Cfg.ConfigAdmins) > 0,
		"telegram":     tg,
		"ai":           s.aiView(ctx, u),
		"market":       s.marketView(ctx),
		"email":        s.emailView(),
	})
}

func envSet(k string) bool { return strings.TrimSpace(os.Getenv(k)) != "" }

type envVar struct {
	Name string `json:"name"`
	Set  bool   `json:"set"`
}

func vars(names ...string) []envVar {
	out := make([]envVar, len(names))
	for i, n := range names {
		out[i] = envVar{Name: n, Set: envSet(n)}
	}
	return out
}

// ---- Telegram ----

type botCheck struct {
	OK       bool   `json:"ok"`
	Username string `json:"username,omitempty"`
	Error    string `json:"error,omitempty"`
}

type webhookCheck struct {
	Set            bool       `json:"set"`            // Telegram has a webhook URL for the bot
	Host           string     `json:"host,omitempty"` // host only (the tunnel's public name)
	PendingUpdates int        `json:"pendingUpdates"`
	LastError      string     `json:"lastError,omitempty"`
	LastErrorAt    *time.Time `json:"lastErrorAt,omitempty"`
	Reachable      *bool      `json:"reachable"` // GET <webhook host>/healthz answered 200 (nil = not checked)
	Error          string     `json:"error,omitempty"`
}

type liveCheck struct {
	At      time.Time     `json:"at"`
	Bot     botCheck      `json:"bot"`
	Webhook *webhookCheck `json:"webhook"`
}

var (
	liveMu    sync.Mutex
	liveCache *liveCheck
)

const liveTTL = time.Minute

// liveTelegram asks Telegram who the bot is and where its webhook points, then pings that host's
// /healthz. Cached for a minute (refresh forces it). Errors never include the token.
func liveTelegram(ctx context.Context, cfg telegram.Config, refresh bool) *liveCheck {
	liveMu.Lock()
	defer liveMu.Unlock()
	if !refresh && liveCache != nil && time.Since(liveCache.At) < liveTTL {
		return liveCache
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	c := telegram.NewClient(cfg)
	out := &liveCheck{At: time.Now()}
	if me, err := c.GetMe(ctx); err != nil {
		out.Bot.Error = tgError(err)
	} else {
		out.Bot = botCheck{OK: true, Username: me.Username}
	}
	if out.Bot.OK {
		wh := &webhookCheck{}
		if info, err := c.GetWebhookInfo(ctx); err != nil {
			wh.Error = tgError(err)
		} else {
			wh.Set = info.URL != ""
			wh.PendingUpdates = info.PendingUpdateCount
			wh.LastError = info.LastErrorMessage
			if info.LastErrorDate > 0 {
				t := time.Unix(info.LastErrorDate, 0)
				wh.LastErrorAt = &t
			}
			if pu, err := url.Parse(info.URL); err == nil && pu.Host != "" {
				wh.Host = pu.Host
				ok := probe(ctx, pu.Scheme+"://"+pu.Host+"/healthz")
				wh.Reachable = &ok
			}
		}
		out.Webhook = wh
	}
	liveCache = out
	return out
}

func tgError(err error) string {
	var ae *telegram.APIError
	if errors.As(err, &ae) {
		if ae.Code == 401 || ae.Code == 404 {
			return "Telegram rejected the bot token (TELEGRAM_BOT_TOKEN)."
		}
		return "Telegram answered: " + ae.Description
	}
	return "Could not reach Telegram."
}

func probe(ctx context.Context, u string) bool {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func (s *handlers) telegramView(r *http.Request, refresh bool) (map[string]any, error) {
	ctx := r.Context()
	uid := auth.FromContext(ctx).ID
	lv, err := telegramapi.LinkStatus(r, s.Deps)
	if err != nil {
		return nil, err
	}
	cfg := telegramapi.Bot(s.Deps).Cfg
	out := map[string]any{
		"configured":       cfg.Enabled(),
		"botUsername":      lv.BotUsername,
		"linked":           lv.Linked,
		"linkedAt":         lv.LinkedAt,
		"webhookSecretSet": cfg.WebhookSecret != "",
		"publicApiUrlSet":  cfg.PublicAPIURL != "",
		"adminChatSet":     cfg.AdminChatID != "",
		"adminIsYou":       false,
		"env":              vars("TELEGRAM_BOT_TOKEN", "TELEGRAM_BOT_USERNAME", "TELEGRAM_WEBHOOK_SECRET", "PUBLIC_API_URL", "TELEGRAM_ADMIN_CHAT_ID"),
		"live":             nil,
	}
	// Telegram delivery on/off (notification_channel.enabled) belongs to the connection.
	if err := alerts.EnsureDefaults(ctx, s.Q, uid); err != nil {
		return nil, err
	}
	ch, err := s.Q.GetChannel(ctx, uid)
	if err != nil {
		return nil, err
	}
	out["delivery"] = alerts.SettingsFrom(ch).Enabled
	if cfg.AdminChatID != "" {
		if st, err := s.Q.LinkState(ctx, uid); err == nil && st.TelegramChatID != nil {
			id, perr := strconv.ParseInt(cfg.AdminChatID, 10, 64)
			out["adminIsYou"] = perr == nil && id == *st.TelegramChatID
		}
	}
	if cfg.Enabled() {
		lc := liveTelegram(ctx, cfg, refresh)
		out["live"] = lc
		if lv.BotUsername == "" && lc.Bot.Username != "" {
			out["botUsername"] = lc.Bot.Username
		}
	}
	return out, nil
}

// ---- AI ----

func keyVar(p llm.Provider) string {
	if p == llm.ProviderClaude {
		return "ANTHROPIC_API_KEY"
	}
	return "GEMINI_API_KEY"
}

func label(p llm.Provider) string {
	switch p {
	case llm.ProviderClaude:
		return "Claude"
	case llm.ProviderGemini:
		return "Gemini"
	}
	return ""
}

var purposeLabels = map[string]string{
	"chat": "Chat", "impact": "News impact", "news_match": "Headline matching", "report": "Reports",
	"weekly_summary": "Weekly summary", "premarket": "Pre-market outlook", "signal_explain": "Signal explanations",
	"news_summary": "News summaries", "news_pick": "News picks",
}

func purposeLabel(p string) string {
	if l, ok := purposeLabels[p]; ok {
		return l
	}
	s := strings.ReplaceAll(p, "_", " ")
	if s == "" {
		return p
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

type usageRow struct {
	Purpose string  `json:"purpose"`
	Label   string  `json:"label"`
	Calls   int     `json:"calls"`
	CostUSD float64 `json:"costUsd"`
}

type capRow struct {
	Group string `json:"group"`
	Label string `json:"label"`
	Used  int    `json:"used"`
	Cap   int    `json:"cap"`
}

func (s *handlers) aiView(ctx context.Context, u *auth.User) map[string]any {
	active := llm.ActiveProvider()
	override := llm.ProviderOverride()
	envChoice := llm.ParseProvider(os.Getenv("AI_PROVIDER"))
	source := "auto" // chosen by which key is set
	switch {
	case override != "" && override == active:
		source = "page"
	case envChoice != "" && envChoice == active:
		source = "env"
	}
	gm := llm.GeminiModelsFromEnv()
	gemQuota := []string{}
	for _, m := range []string{gm.Fast, gm.Chat} {
		if llm.QuotaExhausted(m) && !contains(gemQuota, m) {
			gemQuota = append(gemQuota, m)
		}
	}
	providers := []map[string]any{
		{"id": llm.ProviderGemini, "label": "Gemini", "vendor": "Google", "keyVar": "GEMINI_API_KEY",
			"keySet": llm.KeySet(llm.ProviderGemini), "active": active == llm.ProviderGemini,
			"fastModel": gm.Fast, "chatModel": gm.Chat, "quotaExhausted": gemQuota,
			"note": "Free tier: rate-limited, with daily caps on bulk jobs. Google may use prompts to improve its products."},
		{"id": llm.ProviderClaude, "label": "Claude", "vendor": "Anthropic", "keyVar": "ANTHROPIC_API_KEY",
			"keySet": llm.KeySet(llm.ProviderClaude), "active": active == llm.ProviderClaude,
			"fastModel": llm.ModelFast, "chatModel": llm.ModelChat, "quotaExhausted": []string{},
			"note": "Paid per token. Web search in chat is billed per search."},
	}
	out := map[string]any{
		"active":          active,
		"override":        override,
		"envChoice":       envChoice,
		"source":          source,
		"providers":       providers,
		"geminiRpm":       envInt("GEMINI_RPM", llm.DefaultGeminiRPM),
		"usage":           nil,
		"overrideIgnored": override != "" && !llm.KeySet(override), // saved choice ignored: its key is gone
	}
	if s.Pool == nil {
		return out
	}
	rows, err := s.Pool.Query(ctx, `select purpose, count(*)::int, coalesce(sum(cost_estimate_usd), 0)::float8
		from ai_usage where usage_date = (now() at time zone 'Asia/Kolkata')::date group by purpose order by 2 desc, 1`)
	if err != nil {
		slog.Warn("configuration: ai usage", "err", err)
		return out
	}
	defer rows.Close()
	byPurpose := []usageRow{}
	total, cost := 0, 0.0
	for rows.Next() {
		var r usageRow
		if err := rows.Scan(&r.Purpose, &r.Calls, &r.CostUSD); err != nil {
			continue
		}
		r.Label = purposeLabel(r.Purpose)
		byPurpose = append(byPurpose, r)
		total += r.Calls
		cost += r.CostUSD
	}
	rows.Close()
	caps := []capRow{}
	if active == llm.ProviderGemini {
		for _, g := range []struct {
			group, label string
			purposes     []string
		}{
			{"news", "News impact + headline matching", []string{"impact", "news_match"}},
			{"signal_explain", "Signal explanations", []string{"signal_explain"}},
		} {
			limit, _ := llm.DailyCap(g.purposes[0])
			var used int
			_ = s.Pool.QueryRow(ctx, `select count(*)::int from ai_usage where usage_date = (now() at time zone 'Asia/Kolkata')::date
				and model like 'gemini%' and purpose = any($1)`, g.purposes).Scan(&used)
			caps = append(caps, capRow{Group: g.group, Label: g.label, Used: used, Cap: limit})
		}
	}
	searchCap := agent.DefaultSearchCap
	if v, err := strconv.Atoi(os.Getenv("AGENT_WEB_SEARCH_DAILY_CAP")); err == nil && v >= 0 {
		searchCap = v
	}
	var searches int
	_ = s.Pool.QueryRow(ctx, `select coalesce(sum(web_searches), 0)::int from ai_usage
		where user_id = $1 and usage_date = (now() at time zone 'Asia/Kolkata')::date`, u.ID).Scan(&searches)
	out["usage"] = map[string]any{"calls": total, "costUsd": cost, "byPurpose": byPurpose, "caps": caps,
		"searches": map[string]int{"used": searches, "cap": searchCap}}
	return out
}

func envInt(k string, def int) int {
	if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv(k))); err == nil && v > 0 {
		return v
	}
	return def
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// ---- Live market data (Angel One SmartAPI) ----

func (s *handlers) marketView(ctx context.Context) map[string]any {
	env := vars("ANGEL_API_KEY", "ANGEL_CLIENT_CODE", "ANGEL_PIN", "ANGEL_TOTP_SECRET")
	n := 0
	for _, v := range env {
		if v.Set {
			n++
		}
	}
	out := map[string]any{"configured": n == len(env), "partial": n > 0 && n < len(env), "env": env,
		"lastRun": nil, "lastQuoteAt": nil}
	if s.Pool == nil {
		return out
	}
	var status string
	var at time.Time
	var errText *string
	if err := s.Pool.QueryRow(ctx, `select status, started_at, error from job_run where job_name = 'live_quotes'
		order by started_at desc limit 1`).Scan(&status, &at, &errText); err == nil {
		run := map[string]any{"status": status, "at": at}
		if errText != nil && *errText != "" {
			run["error"] = *errText
		}
		out["lastRun"] = run
	}
	var last *time.Time
	if err := s.Pool.QueryRow(ctx, `select max(quoted_at) from quote_latest where source = 'angel'`).Scan(&last); err == nil && last != nil {
		out["lastQuoteAt"] = last
	}
	return out
}

// ---- Email (sign-up and reset codes) ----

func (s *handlers) emailView() map[string]any {
	mode := "mailpit"
	if s.Cfg.SMTPHost != "" {
		mode = "smtp"
	}
	return map[string]any{"mode": mode, "local": s.Cfg.IsLocal(), "from": s.Cfg.MailFrom,
		"env": vars("SMTP_HOST", "SMTP_PORT", "SMTP_USER", "SMTP_PASS", "SMTP_FROM")}
}
