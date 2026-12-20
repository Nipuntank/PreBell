package broker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// Holding is one broker demat holding (normalised across brokers).
type Holding struct {
	Symbol   string
	ISIN     string
	Exchange string
	Qty      decimal.Decimal
	AvgPrice decimal.Decimal
	LTP      *decimal.Decimal
}

// Tokens is what we keep (encrypted) after the user logs in on the broker's own page.
type Tokens struct {
	AccessToken  string    `json:"accessToken"`
	RefreshToken string    `json:"refreshToken,omitempty"`
	FeedToken    string    `json:"feedToken,omitempty"`
	ObtainedAt   time.Time `json:"obtainedAt"`
}

// HoldingsClient is the read-only surface a broker connector exposes.
type HoldingsClient interface {
	Holdings(ctx context.Context, t Tokens) ([]Holding, error)
}

var ErrNotConfigured = errors.New("Angel One is not configured on this server (ANGEL_API_KEY missing)")
var ErrTokenExpired = errors.New("broker session expired — reconnect")

// AngelConfig comes from env (api/.env). The publisher login needs only the API key; the user logs in on
// Angel One's page and is redirected back with auth/refresh/feed tokens. Passwords never reach us.
type AngelConfig struct {
	APIKey      string
	RedirectURL string // where Angel One sends the user back (the web app's /accounts/angel/callback)
	BaseURL     string // default https://apiconnect.angelone.in
	LoginURL    string // default https://smartapi.angelone.in/publisher-login
}

func (c AngelConfig) Configured() bool { return c.APIKey != "" }

// LoginURL is the broker-hosted login page; state is echoed back on redirect (CSRF check).
func (c AngelConfig) AuthURL(state string) string {
	base := c.LoginURL
	if base == "" {
		base = "https://smartapi.angelone.in/publisher-login"
	}
	v := url.Values{"api_key": {c.APIKey}, "state": {state}}
	return base + "?" + v.Encode()
}

// AngelClient calls SmartAPI's read-only portfolio endpoint.
type AngelClient struct {
	Cfg  AngelConfig
	HTTP *http.Client
}

func (a *AngelClient) Holdings(ctx context.Context, t Tokens) ([]Holding, error) {
	if !a.Cfg.Configured() {
		return nil, ErrNotConfigured
	}
	base := a.Cfg.BaseURL
	if base == "" {
		base = "https://apiconnect.angelone.in"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/rest/secure/angelbroking/portfolio/v1/getAllHolding", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+t.AccessToken)
	req.Header.Set("X-PrivateKey", a.Cfg.APIKey)
	req.Header.Set("X-UserType", "USER")
	req.Header.Set("X-SourceID", "WEB")
	req.Header.Set("X-ClientLocalIP", "127.0.0.1")
	req.Header.Set("X-ClientPublicIP", "127.0.0.1")
	req.Header.Set("X-MACAddress", "00:00:00:00:00:00")
	req.Header.Set("Accept", "application/json")
	hc := a.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 5<<20))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, ErrTokenExpired
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("angel holdings: HTTP %d", resp.StatusCode)
	}
	return ParseAngelHoldings(body)
}

// ParseAngelHoldings decodes SmartAPI getAllHolding / getHolding responses.
func ParseAngelHoldings(body []byte) ([]Holding, error) {
	var env struct {
		Status    bool            `json:"status"`
		Message   string          `json:"message"`
		ErrorCode string          `json:"errorcode"`
		Data      json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("angel holdings: bad JSON")
	}
	if !env.Status {
		if strings.HasPrefix(env.ErrorCode, "AG8001") || strings.Contains(strings.ToLower(env.Message), "token") {
			return nil, ErrTokenExpired
		}
		return nil, fmt.Errorf("angel holdings: %s", env.Message)
	}
	type row struct {
		TradingSymbol     string          `json:"tradingsymbol"`
		Exchange          string          `json:"exchange"`
		ISIN              string          `json:"isin"`
		Quantity          json.Number     `json:"quantity"`
		T1Quantity        json.Number     `json:"t1quantity"`
		AveragePrice      json.Number     `json:"averageprice"`
		LTP               json.Number     `json:"ltp"`
	}
	var rows []row
	// getAllHolding: {"holdings":[...], "totalholding":{...}}; getHolding: [...]
	var wrapped struct {
		Holdings []row `json:"holdings"`
	}
	if len(env.Data) > 0 && env.Data[0] == '{' {
		if err := json.Unmarshal(env.Data, &wrapped); err != nil {
			return nil, fmt.Errorf("angel holdings: bad data")
		}
		rows = wrapped.Holdings
	} else if len(env.Data) > 0 && string(env.Data) != "null" {
		if err := json.Unmarshal(env.Data, &rows); err != nil {
			return nil, fmt.Errorf("angel holdings: bad data")
		}
	}
	num := func(n json.Number) decimal.Decimal {
		d, err := decimal.NewFromString(string(n))
		if err != nil {
			return decimal.Zero
		}
		return d
	}
	out := make([]Holding, 0, len(rows))
	for _, r := range rows {
		qty := num(r.Quantity).Add(num(r.T1Quantity))
		if !qty.IsPositive() {
			continue
		}
		h := Holding{
			Symbol:   strings.TrimSuffix(strings.TrimSuffix(r.TradingSymbol, "-EQ"), "-BE"),
			ISIN:     strings.ToUpper(strings.TrimSpace(r.ISIN)),
			Exchange: r.Exchange,
			Qty:      qty,
			AvgPrice: num(r.AveragePrice),
		}
		if l := num(r.LTP); l.IsPositive() {
			h.LTP = &l
		}
		out = append(out, h)
	}
	return out, nil
}
