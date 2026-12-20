// Package llm is the shared AI client for every phase: Claude (official Anthropic Go SDK) or Google
// Gemini (Google's Interactions API over HTTP, free tier — gemini.go), chosen by AI_PROVIDER (provider.go).
//
//   - New() returns ErrNotConfigured when no provider key is set: callers skip AI work cleanly.
//   - Models: callers pass a tier — ModelFast for cheap/bulk work (news summaries, signal explanations),
//     ModelChat for chat, reports and high-importance impact analysis (PROJECT_SCOPE §18 "Model use").
//     On Claude the tiers ARE the model ids (Haiku 5.5 / Sonnet 5.5); on Gemini they map to
//     GEMINI_MODEL_FAST / GEMINI_MODEL_CHAT (defaults in provider.go).
//   - Sonnet 5.5 requests go through the beta endpoint with server-side refusal fallback
//     (`fallbacks: "default"` + beta server-side-fallback-2026-07-01). Haiku has no server-side fallback.
//   - Every call's usage + estimated cost is logged to ai_usage (user_id null = shared work).
package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

// Model tiers. On Claude these are the exact model ids (no date suffix); on Gemini they are mapped to
// Gemini ids inside this package (GeminiModels.resolve), so callers never change.
const (
	ModelFast = "claude-haiku-5-5"  // Haiku 5.5
	ModelChat = "claude-sonnet-5-5" // Sonnet 5.5
)

// ErrNotConfigured: no AI provider key is set. Features must degrade, never fail.
var ErrNotConfigured = errors.New("AI not configured yet (no GEMINI_API_KEY or ANTHROPIC_API_KEY)")

// NotConfiguredMessage is what users see when AI is off.
const NotConfiguredMessage = "AI not configured yet — the server has no AI key (GEMINI_API_KEY for the free Gemini tier, or ANTHROPIC_API_KEY for Claude). Signals, scores and data pages still work; chat and AI reports switch on when a key is added."

// Execer is the slice of pgx used for usage logging (pool, conn or tx).
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Client wraps the active provider's SDK client plus usage logging.
type Client struct {
	provider  Provider
	api       anthropic.Client // Claude
	gem       *geminiAPI       // Gemini
	gemModels GeminiModels
	db        Execer // may be nil (tests)
}

// Configured reports whether any provider is configured (AI_PROVIDER + its key, or any key).
func Configured() bool { return ActiveProvider() != "" }

// New builds a client for the active provider (AI_PROVIDER / ANTHROPIC_API_KEY / GEMINI_API_KEY).
// Claude: ANTHROPIC_API_KEY (and ANTHROPIC_BASE_URL if set, via the SDK); extra options (e.g.
// option.WithBaseURL for a fake server) apply last and force the Claude provider.
// Gemini: GEMINI_API_KEY, GEMINI_MODEL_* overrides, optional GEMINI_BASE_URL.
// db may be nil (no usage logging).
func New(db Execer, opts ...option.RequestOption) (*Client, error) {
	if len(opts) == 0 && ActiveProvider() == ProviderGemini {
		return newGeminiFromEnv(db)
	}
	key := strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY"))
	if len(opts) == 0 && ActiveProvider() != ProviderClaude {
		return nil, ErrNotConfigured
	}
	base := []option.RequestOption{option.WithRequestTimeout(5 * time.Minute), option.WithMaxRetries(2)}
	if key != "" {
		base = append(base, option.WithAPIKey(key))
	}
	return &Client{provider: ProviderClaude, api: anthropic.NewClient(append(base, opts...)...), db: db}, nil
}

// NewWithOptions builds a client with explicit options only (tests: fake server + dummy key).
func NewWithOptions(db Execer, opts ...option.RequestOption) *Client {
	return &Client{provider: ProviderClaude, api: anthropic.NewClient(opts...), db: db}
}

// API exposes the Anthropic SDK client for advanced use (streaming tool loops in internal/agent).
// Only meaningful when Provider() == ProviderClaude.
func (c *Client) API() *anthropic.Client { return &c.api }

// Provider is the backend this client talks to.
func (c *Client) Provider() Provider {
	if c == nil {
		return ""
	}
	return c.provider
}

// ChatModel / FastModel are the real model ids behind the tiers (for logs and the report row).
func (c *Client) ChatModel() string { return c.ModelID(ModelChat) }
func (c *Client) FastModel() string { return c.ModelID(ModelFast) }

// ModelID is the real model id behind a tier on this client's provider.
func (c *Client) ModelID(tier string) string {
	if c != nil && c.provider == ProviderGemini {
		return c.gemModels.resolve(tier)
	}
	return tier
}

// ---- pricing ($ per million tokens) ----

type price struct{ in, out, cacheRead, cacheWrite float64 }

var prices = map[string]price{
	ModelFast: {in: 0.10, out: 0.50, cacheRead: 0.01, cacheWrite: 0.125},
	ModelChat: {in: 2.00, out: 10.00, cacheRead: 0.10, cacheWrite: 2.50},
}

// WebSearchUSD is the per-search fee for the web_search server tool ($10 / 1,000).
const WebSearchUSD = 0.01

// Usage is one billed call (or a whole tool loop, summed).
type Usage struct {
	UserID      *uuid.UUID
	Model       string
	Purpose     string // news_summary | impact | chat | report | signal_explain | ...
	TokensIn    int64  // uncached input tokens
	TokensOut   int64
	CacheRead   int64
	CacheWrite  int64
	WebSearches int64
	WebFetches  int64
}

func (u *Usage) Add(o Usage) {
	u.TokensIn += o.TokensIn
	u.TokensOut += o.TokensOut
	u.CacheRead += o.CacheRead
	u.CacheWrite += o.CacheWrite
	u.WebSearches += o.WebSearches
	u.WebFetches += o.WebFetches
}

// Cost estimates the USD cost of a usage record (unknown model => Sonnet prices, the safe side).
// Gemini models cost 0: this app uses Google AI Studio's free tier (no billing account), where input,
// output and the free search grounding are "Free of charge". On a paid Gemini key this underestimates.
func Cost(u Usage) float64 {
	if IsGeminiModel(u.Model) {
		return 0
	}
	p, ok := prices[u.Model]
	if !ok {
		p = prices[ModelChat]
	}
	c := (float64(u.TokensIn)*p.in + float64(u.TokensOut)*p.out + float64(u.CacheRead)*p.cacheRead +
		float64(u.CacheWrite)*p.cacheWrite) / 1e6
	return c + float64(u.WebSearches)*WebSearchUSD
}

// UsageFromBeta converts SDK usage.
func UsageFromBeta(model string, u anthropic.BetaUsage) Usage {
	return Usage{Model: model, TokensIn: u.InputTokens, TokensOut: u.OutputTokens,
		CacheRead: u.CacheReadInputTokens, CacheWrite: u.CacheCreationInputTokens,
		WebSearches: u.ServerToolUse.WebSearchRequests, WebFetches: u.ServerToolUse.WebFetchRequests}
}

// LogUsage writes one ai_usage row (best effort; errors are returned for tests but callers may ignore).
func (c *Client) LogUsage(ctx context.Context, u Usage) error {
	if c == nil || c.db == nil {
		return nil
	}
	return LogUsage(ctx, c.db, u)
}

// LogUsage writes one ai_usage row with any Execer.
func LogUsage(ctx context.Context, db Execer, u Usage) error {
	var uid any
	if u.UserID != nil {
		uid = *u.UserID
	}
	_, err := db.Exec(ctx, `insert into ai_usage (usage_date, user_id, model, purpose, tokens_in, tokens_out,
		web_searches, web_fetches, cost_estimate_usd)
		values ((now() at time zone 'Asia/Kolkata')::date, $1, $2, $3, $4, $5, $6, $7, $8)`,
		uid, u.Model, u.Purpose, u.TokensIn+u.CacheRead+u.CacheWrite, u.TokensOut, u.WebSearches, u.WebFetches,
		fmt.Sprintf("%.4f", Cost(u)))
	return err
}

// ---- request building ----

// IsChatModel: Sonnet-tier calls get server-side refusal fallback.
func IsChatModel(model string) bool { return model == ModelChat }

// ApplyDefaults sets fallback (Sonnet 5.5) on a beta request. Effort is the caller's choice.
func ApplyDefaults(p *anthropic.BetaMessageNewParams) {
	if IsChatModel(string(p.Model)) {
		p.Fallbacks = anthropic.BetaFallbacksParamOfDefault()
		p.Betas = appendBeta(p.Betas, anthropic.AnthropicBetaServerSideFallback2026_07_01)
	}
}

func appendBeta(bs []anthropic.AnthropicBeta, b anthropic.AnthropicBeta) []anthropic.AnthropicBeta {
	for _, x := range bs {
		if x == b {
			return bs
		}
	}
	return append(bs, b)
}

// Call is a simple one-shot completion.
type Call struct {
	UserID    *uuid.UUID
	Purpose   string
	Model     string
	System    string
	User      string
	MaxTokens int64
	Effort    string // low | medium | high ("" = model default; Claude only)

	// Optional. JSONSchema asks for structured JSON output matching this schema (Claude: output_config
	// format; Gemini: response_format {mime_type: application/json, schema}).
	JSONSchema json.RawMessage
	// Optional. WebSearch lets the model search the web (Claude: web_search server tool, max 3 uses;
	// Gemini: a web_search function over Google News, max 3 uses, or Google Search grounding with
	// GEMINI_WEB_SEARCH=google — see websearch.go).
	// Sources come back in Result.Sources.
	WebSearch bool
}

// Source is one web page a reply used.
type Source struct {
	URL   string `json:"url"`
	Title string `json:"title"`
}

// Result of a one-shot completion.
type Result struct {
	Text       string
	StopReason string
	Usage      Usage
	CostUSD    float64
	Sources    []Source // only with Call.WebSearch
}

// Complete is the minimal helper from docs/contracts.md: one system + one user message → text.
func (c *Client) Complete(ctx context.Context, model, system, user string, maxTokens int64) (string, error) {
	r, err := c.Do(ctx, Call{Model: model, System: system, User: user, MaxTokens: maxTokens, Purpose: "generic"})
	if err != nil {
		return "", err
	}
	return r.Text, nil
}

// Do runs one completion on the active provider and logs its usage.
func (c *Client) Do(ctx context.Context, call Call) (Result, error) {
	return c.do(ctx, call, false)
}

func (c *Client) do(ctx context.Context, call Call, jsonMode bool) (Result, error) {
	if c == nil {
		return Result{}, ErrNotConfigured
	}
	if c.provider == ProviderGemini {
		return c.doGemini(ctx, call, jsonMode)
	}
	if call.MaxTokens == 0 {
		call.MaxTokens = 4000
	}
	p := anthropic.BetaMessageNewParams{
		Model:     anthropic.Model(call.Model),
		MaxTokens: call.MaxTokens,
		Messages:  []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(call.User))},
	}
	if call.System != "" {
		p.System = []anthropic.BetaTextBlockParam{{Text: call.System}}
	}
	if call.Effort != "" {
		p.OutputConfig = anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffort(call.Effort)}
	}
	if len(call.JSONSchema) > 0 {
		p.OutputConfig.Format = anthropic.BetaJSONOutputFormatParam{Schema: call.JSONSchema}
	}
	if call.WebSearch {
		p.Tools = []anthropic.BetaToolUnionParam{{OfWebSearchTool20260209: &anthropic.BetaWebSearchTool20260209Param{
			MaxUses: anthropic.Int(3)}}}
	}
	ApplyDefaults(&p)
	msg, err := c.api.Beta.Messages.New(ctx, p)
	if err != nil {
		return Result{}, err
	}
	u := UsageFromBeta(call.Model, msg.Usage)
	u.UserID, u.Purpose = call.UserID, call.Purpose
	_ = c.LogUsage(ctx, u)
	res := Result{StopReason: string(msg.StopReason), Usage: u, CostUSD: Cost(u)}
	if msg.StopReason == anthropic.BetaStopReasonRefusal {
		return res, ErrRefused
	}
	var sb strings.Builder
	seen := map[string]bool{}
	for _, b := range msg.Content {
		switch v := b.AsAny().(type) {
		case anthropic.BetaTextBlock:
			sb.WriteString(v.Text)
			for _, ct := range v.Citations {
				if ct.URL != "" && !seen[ct.URL] {
					seen[ct.URL] = true
					res.Sources = append(res.Sources, Source{URL: ct.URL, Title: ct.Title})
				}
			}
		case anthropic.BetaWebSearchToolResultBlock:
			for _, r := range v.Content.OfBetaWebSearchResultBlockArray {
				if r.URL != "" && !seen[r.URL] {
					seen[r.URL] = true
					res.Sources = append(res.Sources, Source{URL: r.URL, Title: r.Title})
				}
			}
		}
	}
	res.Text = sb.String()
	return res, nil
}

// ErrRefused: the model (and its fallback) declined.
var ErrRefused = errors.New("the model declined this request")

// DoJSON runs a completion and decodes the first JSON object/array in the reply into out.
func (c *Client) DoJSON(ctx context.Context, call Call, out any) (Result, error) {
	r, err := c.do(ctx, call, true)
	if err != nil {
		return r, err
	}
	return r, DecodeJSON(r.Text, out)
}

// DecodeJSON strips ``` fences / prose around a JSON value and unmarshals it.
func DecodeJSON(text string, out any) error {
	s := strings.TrimSpace(text)
	if i := strings.Index(s, "```"); i >= 0 {
		s = s[i+3:]
		s = strings.TrimPrefix(s, "json")
		if j := strings.Index(s, "```"); j >= 0 {
			s = s[:j]
		}
	}
	s = strings.TrimSpace(s)
	start := strings.IndexAny(s, "{[")
	if start < 0 {
		return fmt.Errorf("llm: no JSON in reply")
	}
	end := strings.LastIndexAny(s, "}]")
	if end < start {
		return fmt.Errorf("llm: unterminated JSON in reply")
	}
	return json.Unmarshal([]byte(s[start:end+1]), out)
}
