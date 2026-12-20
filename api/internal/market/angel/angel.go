// Package angel is a minimal Angel One SmartAPI client: TOTP login + market quotes (FULL mode).
//
// Keys come from env (ANGEL_API_KEY, ANGEL_CLIENT_CODE, ANGEL_PIN, ANGEL_TOTP_SECRET). When they are
// empty, Enabled() is false and callers skip — nothing here is called.
package angel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/pquerna/otp/totp"
	"github.com/shopspring/decimal"
)

const (
	DefaultBaseURL = "https://apiconnect.angelone.in"
	loginPath      = "/rest/auth/angelbroking/user/v1/loginByPassword"
	quotePath      = "/rest/secure/angelbroking/market/v1/quote/"
	// MaxTokensPerCall is SmartAPI's limit for one quote request.
	MaxTokensPerCall = 50
)

// Quote is one instrument's market snapshot.
type Quote struct {
	Exchange  string
	Token     string
	Symbol    string
	LTP       decimal.Decimal
	Open      decimal.Decimal
	High      decimal.Decimal
	Low       decimal.Decimal
	PrevClose decimal.Decimal // SmartAPI "close" = previous session close
	Change    decimal.Decimal
	ChangePct decimal.Decimal
	Volume    int64
}

// QuoteClient is what the live-quotes job depends on (the HTTP client or a fake in tests).
type QuoteClient interface {
	// Quotes fetches FULL quotes. tokens: exchange ("NSE"/"BSE") → symbol tokens.
	Quotes(ctx context.Context, tokens map[string][]string) ([]Quote, error)
}

type Config struct {
	APIKey, ClientCode, PIN, TOTPSecret string
	BaseURL                             string
	HTTP                                *http.Client
	Now                                 func() time.Time
}

func ConfigFromEnv() Config {
	return Config{
		APIKey:     os.Getenv("ANGEL_API_KEY"),
		ClientCode: os.Getenv("ANGEL_CLIENT_CODE"),
		PIN:        os.Getenv("ANGEL_PIN"),
		TOTPSecret: os.Getenv("ANGEL_TOTP_SECRET"),
	}
}

// Enabled: all four credentials are present.
func (c Config) Enabled() bool {
	return c.APIKey != "" && c.ClientCode != "" && c.PIN != "" && c.TOTPSecret != ""
}

type Client struct {
	cfg   Config
	mu    sync.Mutex
	jwt   string
	jwtAt time.Time
}

func New(cfg Config) *Client {
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultBaseURL
	}
	if cfg.HTTP == nil {
		cfg.HTTP = &http.Client{Timeout: 20 * time.Second}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Client{cfg: cfg}
}

type envelope struct {
	Status    bool            `json:"status"`
	Message   string          `json:"message"`
	ErrorCode string          `json:"errorcode"`
	Data      json.RawMessage `json:"data"`
}

// ErrAuth means the session token was rejected; the client re-logs in once.
var ErrAuth = errors.New("angel: auth rejected")

func (c *Client) post(ctx context.Context, path, jwt string, body any) (json.RawMessage, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.BaseURL+path, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-UserType", "USER")
	req.Header.Set("X-SourceID", "WEB")
	req.Header.Set("X-ClientLocalIP", "127.0.0.1")
	req.Header.Set("X-ClientPublicIP", "127.0.0.1")
	req.Header.Set("X-MACAddress", "00:00:00:00:00:00")
	req.Header.Set("X-PrivateKey", c.cfg.APIKey)
	if jwt != "" {
		req.Header.Set("Authorization", "Bearer "+jwt)
	}
	resp, err := c.cfg.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("%w: http %d", ErrAuth, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("angel %s: http %d: %.200s", path, resp.StatusCode, raw)
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("angel %s: bad json: %w", path, err)
	}
	if !env.Status {
		// AG8001 invalid token, AG8002 token expired, AG8003 token missing
		if strings.HasPrefix(env.ErrorCode, "AG800") {
			return nil, fmt.Errorf("%w: %s %s", ErrAuth, env.ErrorCode, env.Message)
		}
		return nil, fmt.Errorf("angel %s: %s %s", path, env.ErrorCode, env.Message)
	}
	return env.Data, nil
}

// Login performs client code + PIN + TOTP login and caches the JWT (valid for the trading day).
func (c *Client) Login(ctx context.Context) error {
	code, err := totp.GenerateCode(c.cfg.TOTPSecret, c.cfg.Now())
	if err != nil {
		return fmt.Errorf("angel totp: %w", err)
	}
	data, err := c.post(ctx, loginPath, "", map[string]string{
		"clientcode": c.cfg.ClientCode, "password": c.cfg.PIN, "totp": code,
	})
	if err != nil {
		return fmt.Errorf("angel login: %w", err)
	}
	var d struct {
		JWTToken string `json:"jwtToken"`
	}
	if err := json.Unmarshal(data, &d); err != nil || d.JWTToken == "" {
		return fmt.Errorf("angel login: no jwtToken in response")
	}
	c.mu.Lock()
	c.jwt, c.jwtAt = strings.TrimPrefix(d.JWTToken, "Bearer "), c.cfg.Now()
	c.mu.Unlock()
	return nil
}

func (c *Client) token(ctx context.Context) (string, error) {
	c.mu.Lock()
	jwt, at := c.jwt, c.jwtAt
	c.mu.Unlock()
	// Sessions end at midnight; refresh after 6 hours to be safe.
	if jwt == "" || c.cfg.Now().Sub(at) > 6*time.Hour {
		if err := c.Login(ctx); err != nil {
			return "", err
		}
		c.mu.Lock()
		jwt = c.jwt
		c.mu.Unlock()
	}
	return jwt, nil
}

type fetched struct {
	Exchange      string          `json:"exchange"`
	TradingSymbol string          `json:"tradingSymbol"`
	SymbolToken   string          `json:"symbolToken"`
	LTP           decimal.Decimal `json:"ltp"`
	Open          decimal.Decimal `json:"open"`
	High          decimal.Decimal `json:"high"`
	Low           decimal.Decimal `json:"low"`
	Close         decimal.Decimal `json:"close"`
	NetChange     decimal.Decimal `json:"netChange"`
	PercentChange decimal.Decimal `json:"percentChange"`
	TradeVolume   int64           `json:"tradeVolume"`
}

// Quotes fetches FULL-mode quotes in batches of MaxTokensPerCall, re-logging in once on auth errors.
func (c *Client) Quotes(ctx context.Context, tokens map[string][]string) ([]Quote, error) {
	var out []Quote
	for _, batch := range Batches(tokens, MaxTokensPerCall) {
		q, err := c.quoteBatch(ctx, batch)
		if errors.Is(err, ErrAuth) {
			c.mu.Lock()
			c.jwt = ""
			c.mu.Unlock()
			q, err = c.quoteBatch(ctx, batch)
		}
		if err != nil {
			return out, err
		}
		out = append(out, q...)
	}
	return out, nil
}

func (c *Client) quoteBatch(ctx context.Context, batch map[string][]string) ([]Quote, error) {
	jwt, err := c.token(ctx)
	if err != nil {
		return nil, err
	}
	data, err := c.post(ctx, quotePath, jwt, map[string]any{"mode": "FULL", "exchangeTokens": batch})
	if err != nil {
		return nil, err
	}
	var d struct {
		Fetched []fetched `json:"fetched"`
	}
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, fmt.Errorf("angel quote: %w", err)
	}
	out := make([]Quote, 0, len(d.Fetched))
	for _, f := range d.Fetched {
		out = append(out, Quote{
			Exchange: f.Exchange, Token: f.SymbolToken, Symbol: f.TradingSymbol, LTP: f.LTP,
			Open: f.Open, High: f.High, Low: f.Low, PrevClose: f.Close,
			Change: f.NetChange, ChangePct: f.PercentChange, Volume: f.TradeVolume,
		})
	}
	return out, nil
}

// Batches splits exchange→tokens into request-sized maps (at most n tokens in total per map).
func Batches(tokens map[string][]string, n int) []map[string][]string {
	var out []map[string][]string
	cur, count := map[string][]string{}, 0
	for _, ex := range []string{"NSE", "BSE", "NFO", "MCX"} {
		for _, t := range tokens[ex] {
			if count == n {
				out = append(out, cur)
				cur, count = map[string][]string{}, 0
			}
			cur[ex] = append(cur[ex], t)
			count++
		}
	}
	if count > 0 {
		out = append(out, cur)
	}
	return out
}

// SplitToken parses instrument.angel_token: "3045" (NSE) or "BSE:99919000".
func SplitToken(s string) (exchange, token string) {
	if ex, tok, ok := strings.Cut(s, ":"); ok {
		return ex, tok
	}
	return "NSE", s
}
