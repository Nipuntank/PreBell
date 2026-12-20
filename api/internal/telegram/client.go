// Package telegram is the Telegram Bot API client (sendMessage, inline keyboards, callback answers,
// chat actions, webhook + command setup) and the HTML formatting helpers. It has no PreBell
// dependencies; the webhook bot lives in internal/telegram/bot, the alert engine in internal/alerts.
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config comes from the environment. Every field may be empty: features that need one skip cleanly.
type Config struct {
	Token         string // TELEGRAM_BOT_TOKEN (from @BotFather)
	Username      string // TELEGRAM_BOT_USERNAME without '@' (for t.me deep links)
	WebhookSecret string // TELEGRAM_WEBHOOK_SECRET (X-Telegram-Bot-Api-Secret-Token)
	APIBase       string // TELEGRAM_API_BASE (tests point it at a fake server); default https://api.telegram.org
	AdminChatID   string // TELEGRAM_ADMIN_CHAT_ID (job-failure alerts)
	AppBaseURL    string // APP_BASE_URL — website links in messages, e.g. https://app.example.com
	PublicAPIURL  string // PUBLIC_API_URL — where Telegram reaches /telegram/webhook (setup script)
}

func ConfigFromEnv() Config {
	return Config{
		Token:         strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN")),
		Username:      strings.TrimPrefix(strings.TrimSpace(os.Getenv("TELEGRAM_BOT_USERNAME")), "@"),
		WebhookSecret: strings.TrimSpace(os.Getenv("TELEGRAM_WEBHOOK_SECRET")),
		APIBase:       strings.TrimRight(strings.TrimSpace(os.Getenv("TELEGRAM_API_BASE")), "/"),
		AdminChatID:   strings.TrimSpace(os.Getenv("TELEGRAM_ADMIN_CHAT_ID")),
		AppBaseURL:    strings.TrimRight(envOr("APP_BASE_URL", "http://localhost:4200"), "/"),
		PublicAPIURL:  strings.TrimRight(strings.TrimSpace(os.Getenv("PUBLIC_API_URL")), "/"),
	}
}

func envOr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

// Enabled: a bot token is configured (sending works).
func (c Config) Enabled() bool { return c.Token != "" }

// DeepLink is https://t.me/<bot>?start=<code>, or "" without a bot username.
func (c Config) DeepLink(code string) string {
	if c.Username == "" {
		return ""
	}
	return "https://t.me/" + c.Username + "?start=" + url.QueryEscape(code)
}

// WebURL joins the website base with a path ("/company/INFY"). Returns "" when the base is not a
// public https URL — Telegram refuses localhost links in buttons.
func (c Config) WebURL(path string) string {
	if !PublicURL(c.AppBaseURL) {
		return ""
	}
	if strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		return path
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return c.AppBaseURL + path
}

// PublicURL: an http(s) URL whose host is not localhost / 127.x (usable in Telegram buttons).
func PublicURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return false
	}
	h := u.Hostname()
	return h != "localhost" && !strings.HasPrefix(h, "127.") && h != "0.0.0.0"
}

// Client calls the Bot API. The token is in the URL path: never log request URLs or raw errors from net/http.
type Client struct {
	Token   string
	BaseURL string
	HTTP    *http.Client
}

func NewClient(cfg Config) *Client {
	return &Client{Token: cfg.Token, BaseURL: cfg.APIBase, HTTP: &http.Client{Timeout: 20 * time.Second}}
}

// APIError is a Bot API "ok": false answer.
type APIError struct {
	Code        int
	Description string
	RetryAfter  int // seconds, on 429
}

func (e *APIError) Error() string {
	if e.RetryAfter > 0 {
		return fmt.Sprintf("telegram %d: %s (retry after %ds)", e.Code, e.Description, e.RetryAfter)
	}
	return fmt.Sprintf("telegram %d: %s", e.Code, e.Description)
}

// Permanent: retrying will not help (chat not found, bot blocked, bad request).
func (e *APIError) Permanent() bool { return e.Code == 400 || e.Code == 403 || e.Code == 404 }

// IsPermanent reports a non-retryable Bot API error.
func IsPermanent(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Permanent()
}

// RetryAfter returns the server-requested wait for a 429, else 0.
func RetryAfter(err error) time.Duration {
	var ae *APIError
	if errors.As(err, &ae) && ae.RetryAfter > 0 {
		return time.Duration(ae.RetryAfter) * time.Second
	}
	return 0
}

type apiResp struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	ErrorCode   int             `json:"error_code"`
	Description string          `json:"description"`
	Parameters  *struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

// Call posts a JSON body to method and decodes result into out (may be nil).
func (c *Client) Call(ctx context.Context, method string, body any, out any) error {
	if c == nil || c.Token == "" {
		return ErrNotConfigured
	}
	base := c.BaseURL
	if base == "" {
		base = "https://api.telegram.org"
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/bot"+c.Token+"/"+method, bytes.NewReader(b))
	if err != nil {
		return errors.New("telegram: bad request")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		// net/http errors embed the URL (and so the token): report only the method.
		return fmt.Errorf("telegram %s: network error", method)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var r apiResp
	if err := json.Unmarshal(raw, &r); err != nil {
		return &APIError{Code: resp.StatusCode, Description: "unreadable response"}
	}
	if !r.OK {
		ae := &APIError{Code: r.ErrorCode, Description: r.Description}
		if ae.Code == 0 {
			ae.Code = resp.StatusCode
		}
		if r.Parameters != nil {
			ae.RetryAfter = r.Parameters.RetryAfter
		}
		return ae
	}
	if out != nil && len(r.Result) > 0 {
		return json.Unmarshal(r.Result, out)
	}
	return nil
}

// ErrNotConfigured: no bot token.
var ErrNotConfigured = errors.New("telegram bot not configured (TELEGRAM_BOT_TOKEN is empty)")

// SendMessage sends HTML text (parse_mode HTML, link previews off).
func (c *Client) SendMessage(ctx context.Context, m OutMessage) (Message, error) {
	body := map[string]any{"chat_id": m.ChatID, "text": m.Text, "parse_mode": "HTML",
		"link_preview_options": map[string]bool{"is_disabled": true}}
	if m.PlainText {
		delete(body, "parse_mode")
	}
	if m.Markup != nil && len(m.Markup.InlineKeyboard) > 0 {
		body["reply_markup"] = m.Markup
	}
	var out Message
	err := c.Call(ctx, "sendMessage", body, &out)
	return out, err
}

// SendLong sends text split at 4,096 characters (one message per part; buttons on the last part).
// When Telegram cannot parse the HTML it resends that part as plain text.
func (c *Client) SendLong(ctx context.Context, m OutMessage) ([]Message, error) {
	parts := Split(m.Text, MaxMessageLen)
	var sent []Message
	for i, p := range parts {
		pm := OutMessage{ChatID: m.ChatID, Text: p, PlainText: m.PlainText}
		if i == len(parts)-1 {
			pm.Markup = m.Markup
		}
		msg, err := c.SendMessage(ctx, pm)
		if err != nil && !pm.PlainText && isParseError(err) {
			pm.Text, pm.PlainText = StripTags(p), true
			msg, err = c.SendMessage(ctx, pm)
		}
		if err != nil {
			return sent, err
		}
		sent = append(sent, msg)
	}
	return sent, nil
}

func isParseError(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Code == 400 && strings.Contains(strings.ToLower(ae.Description), "parse")
}

func (c *Client) EditMessageReplyMarkup(ctx context.Context, chatID int64, messageID int64, markup *InlineKeyboardMarkup) error {
	body := map[string]any{"chat_id": chatID, "message_id": messageID}
	if markup == nil {
		markup = &InlineKeyboardMarkup{InlineKeyboard: [][]InlineKeyboardButton{}}
	}
	body["reply_markup"] = markup
	return c.Call(ctx, "editMessageReplyMarkup", body, nil)
}

func (c *Client) AnswerCallbackQuery(ctx context.Context, id, text string) error {
	body := map[string]any{"callback_query_id": id}
	if text != "" {
		body["text"] = text
	}
	return c.Call(ctx, "answerCallbackQuery", body, nil)
}

// SendChatAction shows "typing…" for ~5 s.
func (c *Client) SendChatAction(ctx context.Context, chatID int64, action string) error {
	return c.Call(ctx, "sendChatAction", map[string]any{"chat_id": chatID, "action": action}, nil)
}

func (c *Client) SetWebhook(ctx context.Context, webhookURL, secret string) error {
	return c.Call(ctx, "setWebhook", map[string]any{"url": webhookURL, "secret_token": secret,
		"allowed_updates": []string{"message", "callback_query"}, "drop_pending_updates": false}, nil)
}

func (c *Client) SetMyCommands(ctx context.Context, cmds []BotCommand) error {
	return c.Call(ctx, "setMyCommands", map[string]any{"commands": cmds}, nil)
}

func (c *Client) GetMe(ctx context.Context) (User, error) {
	var u User
	err := c.Call(ctx, "getMe", map[string]any{}, &u)
	return u, err
}

// ChatIDString formats a chat id for logs.
// WebhookInfo is the subset of getWebhookInfo PreBell shows on the Configuration page.
type WebhookInfo struct {
	URL                  string `json:"url"`
	PendingUpdateCount   int    `json:"pending_update_count"`
	LastErrorDate        int64  `json:"last_error_date"`
	LastErrorMessage     string `json:"last_error_message"`
	MaxConnections       int    `json:"max_connections"`
	HasCustomCertificate bool   `json:"has_custom_certificate"`
}

// GetWebhookInfo reports where Telegram sends updates and its last delivery error.
func (c *Client) GetWebhookInfo(ctx context.Context) (WebhookInfo, error) {
	var w WebhookInfo
	err := c.Call(ctx, "getWebhookInfo", map[string]any{}, &w)
	return w, err
}

func ChatIDString(id int64) string { return strconv.FormatInt(id, 10) }
