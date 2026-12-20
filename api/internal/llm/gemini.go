package llm

// Gemini provider — Google AI Studio (free tier) through the Interactions API.
//
// Google no longer serves models:generateContent to new API keys (404 with an empty body, or "This
// model … is no longer available to new users … use the Interactions API"). New keys call
//
//	POST https://generativelanguage.googleapis.com/v1beta/interactions   (header x-goog-api-key)
//
// with {model, input, system_instruction, tools, response_format, generation_config, store, stream}
// and get back {status, model, steps[], usage}. Steps are typed: thought (opaque signature),
// model_output (content[] text + url_citation annotations), function_call {id, name, arguments},
// google_search_call / google_search_result; we send user_input / model_output / function_result.
//
// This client is stateless (store=false): every request carries the whole conversation, and the
// model's own steps are sent back exactly as received, which is how thought signatures survive a
// function-calling loop without Google keeping our prompts (portfolio data) on its servers.
// Plain net/http + JSON: the official Go SDK (google.golang.org/genai v1.80.0) has an Interactions
// client too, but its generated union types add a lot of code for the few fields used here.
// Same entry points as Claude (Do / DoJSON / Complete); tiers map to model ids via GeminiModels.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// geminiAPIRevision pins the Interactions API schema (steps[] + response_format, May 2026 revision).
const geminiAPIRevision = "2026-05-20"

// GeminiConfig builds a Gemini client explicitly (tests: fake server base URL + dummy key).
type GeminiConfig struct {
	APIKey     string
	BaseURL    string       // "" = https://generativelanguage.googleapis.com/
	HTTPClient *http.Client // nil = 5-minute timeout client
	Models     GeminiModels // zero fields = GeminiModelsFromEnv()
	// SearchURL builds the web-search feed URL for a query ("" fields = Google News RSS, see websearch.go).
	SearchURL func(query string) string
}

type geminiAPI struct {
	base      string
	key       string
	hc        *http.Client
	searchURL func(string) string
}

// NewGemini builds a Gemini-backed client. db may be nil (no usage logging).
func NewGemini(db Execer, cfg GeminiConfig) (*Client, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, ErrNotConfigured
	}
	env := GeminiModelsFromEnv()
	if cfg.Models.Fast == "" {
		cfg.Models.Fast = env.Fast
	}
	if cfg.Models.Chat == "" {
		cfg.Models.Chat = env.Chat
	}
	base := strings.TrimSpace(cfg.BaseURL)
	if base == "" {
		base = "https://generativelanguage.googleapis.com/"
	}
	if !strings.HasSuffix(base, "/") {
		base += "/"
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 5 * time.Minute}
	}
	search := cfg.SearchURL
	if search == nil {
		search = defaultSearchURL
	}
	return &Client{provider: ProviderGemini, gem: &geminiAPI{base: base, key: strings.TrimSpace(cfg.APIKey), hc: hc, searchURL: search},
		gemModels: cfg.Models, db: db}, nil
}

func newGeminiFromEnv(db Execer) (*Client, error) {
	return NewGemini(db, GeminiConfig{APIKey: strings.TrimSpace(os.Getenv("GEMINI_API_KEY")),
		BaseURL: strings.TrimSpace(os.Getenv("GEMINI_BASE_URL"))})
}

// GeminiModel maps a tier (ModelFast / ModelChat) to the Gemini model id in use.
func (c *Client) GeminiModel(tier string) string { return c.gemModels.resolve(tier) }

// ---- request / response shapes ----

// GeminiStep is one Interactions API step. It stays a generic JSON object so model steps (thought
// signatures included) can be sent back exactly as received.
type GeminiStep map[string]any

// UserStep is a user turn.
func UserStep(text string) GeminiStep {
	return GeminiStep{"type": "user_input", "content": []any{map[string]any{"type": "text", "text": text}}}
}

// ModelTextStep is an earlier model answer replayed as history.
func ModelTextStep(text string) GeminiStep {
	return GeminiStep{"type": "model_output", "content": []any{map[string]any{"type": "text", "text": text}}}
}

// FunctionResultStep answers a function_call step. result is sent as a JSON string.
func FunctionResultStep(callID, name string, result any, isErr bool) GeminiStep {
	s, ok := result.(string)
	if !ok {
		b, _ := json.Marshal(result)
		s = string(b)
	}
	st := GeminiStep{"type": "function_result", "call_id": callID, "name": name, "result": s}
	if isErr {
		st["is_error"] = true
	}
	return st
}

func (s GeminiStep) str(k string) string { v, _ := s[k].(string); return v }

// Type is the step type (thought, model_output, function_call, google_search_call, …).
func (s GeminiStep) Type() string { return s.str("type") }

// Text is the text of a model_output step.
func (s GeminiStep) Text() string {
	if s.Type() != "model_output" {
		return ""
	}
	var sb strings.Builder
	for _, c := range asList(s["content"]) {
		if m, _ := c.(map[string]any); m != nil && m["type"] == "text" {
			t, _ := m["text"].(string)
			sb.WriteString(t)
		}
	}
	return sb.String()
}

// Citations are the url_citation annotations of a model_output step (Google Search grounding).
func (s GeminiStep) Citations() []Source {
	var out []Source
	for _, c := range asList(s["content"]) {
		m, _ := c.(map[string]any)
		for _, a := range asList(m["annotations"]) {
			am, _ := a.(map[string]any)
			if am == nil || am["type"] != "url_citation" {
				continue
			}
			u, _ := am["url"].(string)
			t, _ := am["title"].(string)
			if u != "" {
				out = append(out, Source{URL: u, Title: t})
			}
		}
	}
	return out
}

// FunctionCall returns id, name and arguments of a function_call step.
func (s GeminiStep) FunctionCall() (id, name string, args map[string]any, ok bool) {
	if s.Type() != "function_call" {
		return "", "", nil, false
	}
	args, _ = s["arguments"].(map[string]any)
	if args == nil {
		args = map[string]any{}
	}
	return s.str("id"), s.str("name"), args, true
}

func asList(v any) []any { l, _ := v.([]any); return l }

// GeminiTool is a tool declaration: {"type":"function", name, description, parameters (JSON schema)}
// or a built-in such as {"type":"google_search"}.
type GeminiTool struct {
	Type        string `json:"type"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	Parameters  any    `json:"parameters,omitempty"`
}

// FunctionTool declares a function the model may call.
func FunctionTool(name, description string, parameters any) GeminiTool {
	return GeminiTool{Type: "function", Name: name, Description: description, Parameters: parameters}
}

// GeminiGenerationConfig: max_output_tokens counts thinking tokens too.
type GeminiGenerationConfig struct {
	MaxOutputTokens int64  `json:"max_output_tokens,omitempty"`
	ThinkingLevel   string `json:"thinking_level,omitempty"` // minimal | low | medium | high
}

// GeminiRequest is the body of POST /v1beta/interactions.
type GeminiRequest struct {
	Model             string                  `json:"model"`
	Input             []GeminiStep            `json:"input"`
	SystemInstruction string                  `json:"system_instruction,omitempty"`
	Tools             []GeminiTool            `json:"tools,omitempty"`
	ResponseFormat    map[string]any          `json:"response_format,omitempty"`
	GenerationConfig  *GeminiGenerationConfig `json:"generation_config,omitempty"`
	Store             bool                    `json:"store"` // always false here (stateless)
	Stream            bool                    `json:"stream,omitempty"`
}

// GeminiUsage is the interaction's token usage. total_output_tokens excludes thinking tokens.
type GeminiUsage struct {
	TotalInputTokens   int64 `json:"total_input_tokens"`
	TotalCachedTokens  int64 `json:"total_cached_tokens"`
	TotalOutputTokens  int64 `json:"total_output_tokens"`
	TotalToolUseTokens int64 `json:"total_tool_use_tokens"`
	TotalThoughtTokens int64 `json:"total_thought_tokens"`
}

// GeminiInteraction is one response. Status: completed | requires_action (function calls pending) |
// incomplete (e.g. max tokens) | failed | cancelled.
type GeminiInteraction struct {
	Status string       `json:"status"`
	Model  string       `json:"model"`
	Steps  []GeminiStep `json:"steps"`
	Usage  *GeminiUsage `json:"usage"`
}

// Text joins the model_output text of all steps.
func (it *GeminiInteraction) Text() string {
	var sb strings.Builder
	for _, s := range it.Steps {
		sb.WriteString(s.Text())
	}
	return sb.String()
}

// Calls lists the function_call steps.
func (it *GeminiInteraction) Calls() []GeminiStep {
	var out []GeminiStep
	for _, s := range it.Steps {
		if s.Type() == "function_call" {
			out = append(out, s)
		}
	}
	return out
}

// Sources lists the cited web pages (deduplicated).
func (it *GeminiInteraction) Sources() []Source {
	var out []Source
	seen := map[string]bool{}
	for _, s := range it.Steps {
		for _, c := range s.Citations() {
			if !seen[c.URL] {
				seen[c.URL] = true
				out = append(out, c)
			}
		}
	}
	return out
}

// SearchCount counts google_search_call queries (built-in Google Search grounding).
func (it *GeminiInteraction) SearchCount() int64 {
	var n int64
	for _, s := range it.Steps {
		if s.Type() != "google_search_call" {
			continue
		}
		args, _ := s["arguments"].(map[string]any)
		if q := len(asList(args["queries"])); q > 0 {
			n += int64(q)
		} else {
			n++
		}
	}
	return n
}

// ---- errors ----

// GeminiError is an Interactions API error: {"error": {"code": "not_found", "message": "…"}}.
type GeminiError struct {
	HTTPStatus int
	Code       string // invalid_request | not_found | model_not_found | rate_limit_exceeded | quota_exceeded | too_many_requests | service_unavailable | …
	Message    string
	RetryAfter time.Duration
	daily      bool // a per-day quota (resets at midnight Pacific)
}

func (e *GeminiError) Error() string {
	msg := e.Message
	if msg == "" {
		msg = "(empty response body)"
	}
	return fmt.Sprintf("gemini: HTTP %d %s: %s", e.HTTPStatus, e.Code, msg)
}

// ErrModelUnavailable: the model is not served to this key (404 / "no longer available to new users" /
// free tier limit 0). Not retried; chat-tier calls fall back to the fast model.
var ErrModelUnavailable = errors.New("the Gemini model is not available for this API key")

var codeStatus = map[string]int{
	"invalid_request": 400, "failed_precondition": 400, "parameter_unknown": 400, "authentication": 401,
	"payment_required": 402, "permission_denied": 403, "not_found": 404, "model_not_found": 404,
	"rate_limit_exceeded": 429, "quota_exceeded": 429, "too_many_requests": 429, "api_error": 500,
	"unimplemented": 501, "service_unavailable": 503, "deadline_exceeded": 504,
}

// refusalCodes: generation blocked by policy (api-errors "Generation blocked codes").
var refusalCodes = map[string]bool{"safety": true, "recitation": true, "language": true, "prohibited_content": true,
	"spii": true, "blocklist": true, "content_blocked": true}

func parseGeminiError(status int, hdr http.Header, body []byte) *GeminiError {
	e := &GeminiError{HTTPStatus: status}
	var env struct {
		Error struct {
			Code    json.RawMessage  `json:"code"`
			Message string           `json:"message"`
			Status  string           `json:"status"`
			Details []map[string]any `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &env) == nil {
		e.Message = env.Error.Message
		var code string
		if json.Unmarshal(env.Error.Code, &code) == nil {
			e.Code = code
		} else if env.Error.Status != "" {
			e.Code = strings.ToLower(env.Error.Status)
		}
		for _, d := range env.Error.Details {
			if t, _ := d["@type"].(string); strings.HasSuffix(t, "RetryInfo") {
				if s, _ := d["retryDelay"].(string); s != "" {
					e.RetryAfter, _ = time.ParseDuration(s)
				}
			}
		}
		b, _ := json.Marshal(env.Error.Details)
		s := strings.ToLower(string(b) + " " + e.Message)
		e.daily = strings.Contains(s, "perday") || strings.Contains(s, "per day") || strings.Contains(s, "requests_per_day")
	}
	if e.Code == "" {
		e.Code = strings.ReplaceAll(strings.ToLower(http.StatusText(status)), " ", "_")
	}
	if e.Code == "quota_exceeded" {
		e.daily = true
	}
	if e.HTTPStatus == 0 {
		e.HTTPStatus = codeStatus[e.Code]
	}
	if hdr != nil && e.RetryAfter == 0 {
		if n, err := strconv.Atoi(strings.TrimSpace(hdr.Get("Retry-After"))); err == nil && n > 0 {
			e.RetryAfter = time.Duration(n) * time.Second
		}
	}
	return e
}

// retry tuning (vars so tests run fast).
var (
	geminiRetryBase = 2 * time.Second
	geminiRetryMax  = 30 * time.Second
)

const geminiAttempts = 3

// classifyGemini turns an API error into ErrModelUnavailable / ErrQuotaExhausted / ErrRateLimited /
// ErrRefused (wrapping the original) and says whether (and after how long) to retry.
func classifyGemini(model string, err error, grounding bool) (error, time.Duration, bool) {
	var ge *GeminiError
	if !errors.As(err, &ge) {
		return err, 0, false
	}
	msg := strings.ToLower(ge.Message)
	switch {
	case ge.HTTPStatus == 404 || ge.Code == "model_not_found":
		return fmt.Errorf("%w: %s (%w)", ErrModelUnavailable, model, err), 0, false
	case ge.HTTPStatus == 429 && (strings.Contains(msg, "limit: 0") || strings.Contains(msg, "limit 0")):
		return fmt.Errorf("%w: %s (%w)", ErrModelUnavailable, model, err), 0, false
	case ge.HTTPStatus == 429 && ge.daily:
		if !grounding { // a grounding quota must not park the whole model
			markExhausted(model, time.Now())
		}
		return fmt.Errorf("%w (%w)", ErrQuotaExhausted, err), 0, false
	case ge.HTTPStatus == 429:
		return fmt.Errorf("%w (%w)", ErrRateLimited, err), ge.RetryAfter, true
	case ge.HTTPStatus >= 500 && ge.HTTPStatus != 501:
		return err, 0, true
	case refusalCodes[ge.Code]:
		return fmt.Errorf("%w (%w)", ErrRefused, err), 0, false
	}
	return err, 0, false
}

func backoff(attempt int, hint time.Duration) time.Duration {
	d := hint
	if d <= 0 {
		d = geminiRetryBase << attempt
	}
	if d > geminiRetryMax {
		d = geminiRetryMax
	}
	return d
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// BulkMaxWait bounds how long a capped bulk call (news impact, headline matching, signal explanations)
// waits for a rate-limit slot before giving up for this run.
var BulkMaxWait = 20 * time.Second

// geminiBefore enforces the parked-quota state and the per-model rate limiter.
func geminiBefore(ctx context.Context, model string, maxWait time.Duration) error {
	if QuotaExhausted(model) {
		return ErrQuotaExhausted
	}
	return geminiLimiter.Wait(ctx, model, maxWait)
}

// ---- transport ----

func (g *geminiAPI) post(ctx context.Context, req GeminiRequest) (*http.Response, error) {
	req.Store = false
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, g.base+"v1beta/interactions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("x-goog-api-key", g.key)
	hr.Header.Set("Api-Revision", geminiAPIRevision)
	if req.Stream {
		hr.Header.Set("Accept", "text/event-stream")
	}
	resp, err := g.hc.Do(hr)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		return nil, parseGeminiError(resp.StatusCode, resp.Header, b)
	}
	return resp, nil
}

func hasGoogleSearch(req GeminiRequest) bool {
	for _, t := range req.Tools {
		if t.Type == "google_search" {
			return true
		}
	}
	return false
}

// modelChain: the requested model, then the fast model as a fallback for other models (Google's free
// tier answers 503 "high demand" or 404 for many non-Lite models; Flash-Lite keeps working).
func (c *Client) modelChain(model string) []string {
	if fast := c.gemModels.Fast; fast != "" && fast != model && os.Getenv("GEMINI_NO_FALLBACK") == "" {
		return []string{model, fast}
	}
	return []string{model}
}

func fallbackWorthy(err error) bool {
	if errors.Is(err, ErrModelUnavailable) {
		return true
	}
	var ge *GeminiError
	return errors.As(err, &ge) && ge.HTTPStatus >= 500 && ge.HTTPStatus != 501
}

// GeminiCreate runs one non-streaming interaction with rate limiting, 429/5xx backoff and the
// fast-model fallback. maxWait > 0 bounds rate-limit waits (bulk jobs).
func (c *Client) GeminiCreate(ctx context.Context, req GeminiRequest, maxWait time.Duration) (*GeminiInteraction, error) {
	chain := c.modelChain(req.Model)
	for i, m := range chain {
		req.Model = m
		it, err := c.geminiCreateOne(ctx, req, maxWait)
		if err == nil {
			if it.Model == "" {
				it.Model = m
			}
			return it, nil
		}
		if i+1 < len(chain) && fallbackWorthy(err) && ctx.Err() == nil {
			slog.Warn("gemini: model failed, falling back", "model", m, "fallback", chain[i+1], "err", err)
			continue
		}
		return nil, err
	}
	return nil, ErrNotConfigured // unreachable
}

func (c *Client) geminiCreateOne(ctx context.Context, req GeminiRequest, maxWait time.Duration) (*GeminiInteraction, error) {
	req.Stream = false
	for attempt := 0; ; attempt++ {
		if err := geminiBefore(ctx, req.Model, maxWait); err != nil {
			return nil, err
		}
		resp, err := c.gem.post(ctx, req)
		if err == nil {
			var it GeminiInteraction
			derr := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&it)
			resp.Body.Close()
			if derr != nil {
				return nil, fmt.Errorf("gemini: bad response: %w", derr)
			}
			return &it, nil
		}
		cerr, hint, retry := classifyGemini(req.Model, err, hasGoogleSearch(req))
		wait := backoff(attempt, hint)
		if !retry || attempt+1 >= geminiAttempts || ctx.Err() != nil || (maxWait > 0 && wait > maxWait) {
			return nil, cerr
		}
		if err := sleepCtx(ctx, wait); err != nil {
			return nil, cerr
		}
	}
}

// GeminiStreamEvent is what GeminiStream reports while the answer streams: a text delta of the
// model's answer, or a step that just completed (function_call steps carry id/name/arguments).
type GeminiStreamEvent struct {
	Text string
	Step GeminiStep
}

// GeminiStream runs one streaming interaction (agent loop) with the same limiter/backoff/fallback and
// returns the assembled interaction (steps rebuilt from step.start/step.delta/step.stop events, so they
// can be sent back in the next request). A failed attempt is retried only if nothing was delivered.
func (c *Client) GeminiStream(ctx context.Context, req GeminiRequest, on func(GeminiStreamEvent)) (*GeminiInteraction, error) {
	req.Stream = true
	chain := c.modelChain(req.Model)
	for i, m := range chain {
		req.Model = m
		delivered := false
		for attempt := 0; ; attempt++ {
			if err := geminiBefore(ctx, m, 0); err != nil {
				return nil, err
			}
			var it *GeminiInteraction
			resp, err := c.gem.post(ctx, req)
			if err == nil {
				it, err = readGeminiStream(resp.Body, func(ev GeminiStreamEvent) { delivered = true; on(ev) })
				resp.Body.Close()
			}
			if err == nil {
				if it.Model == "" {
					it.Model = m
				}
				return it, nil
			}
			cerr, hint, retry := classifyGemini(m, err, hasGoogleSearch(req))
			if delivered || ctx.Err() != nil {
				return nil, cerr
			}
			if !retry || attempt+1 >= geminiAttempts {
				if i+1 < len(chain) && fallbackWorthy(cerr) {
					slog.Warn("gemini: model failed, falling back", "model", m, "fallback", chain[i+1], "err", cerr)
					break
				}
				return nil, cerr
			}
			if err := sleepCtx(ctx, backoff(attempt, hint)); err != nil {
				return nil, cerr
			}
		}
	}
	return nil, ErrNotConfigured // unreachable
}

// readGeminiStream parses the SSE stream (event: …\ndata: {json}\n\n … data: [DONE]).
func readGeminiStream(r io.Reader, on func(GeminiStreamEvent)) (*GeminiInteraction, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	it := &GeminiInteraction{}
	steps := map[int]GeminiStep{}
	args := map[int]*strings.Builder{}
	var order []int
	completed := false
	finish := func(idx int) {
		st := steps[idx]
		if st == nil {
			return
		}
		if b := args[idx]; b != nil && b.Len() > 0 {
			var a map[string]any
			if json.Unmarshal([]byte(b.String()), &a) == nil {
				st["arguments"] = a
			}
		}
		if st.Type() == "function_call" {
			if _, ok := st["arguments"].(map[string]any); !ok {
				st["arguments"] = map[string]any{}
			}
		}
		on(GeminiStreamEvent{Step: st})
	}
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" {
			continue
		}
		if data == "[DONE]" {
			break
		}
		var ev struct {
			EventType   string             `json:"event_type"`
			Index       int                `json:"index"`
			Step        GeminiStep         `json:"step"`
			Delta       map[string]any     `json:"delta"`
			Interaction *GeminiInteraction `json:"interaction"`
			Status      string             `json:"status"`
			Error       *struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			return nil, fmt.Errorf("gemini: bad stream event: %w", err)
		}
		switch ev.EventType {
		case "step.start":
			st := ev.Step
			if st == nil {
				st = GeminiStep{}
			}
			if _, seen := steps[ev.Index]; !seen {
				order = append(order, ev.Index)
			}
			steps[ev.Index] = st
		case "step.delta":
			st := steps[ev.Index]
			if st == nil {
				st = GeminiStep{}
				steps[ev.Index] = st
				order = append(order, ev.Index)
			}
			applyDelta(st, ev.Delta, ev.Index, args, on)
		case "step.stop":
			finish(ev.Index)
		case "interaction.created", "interaction.completed":
			if ev.Interaction != nil {
				if ev.Interaction.Model != "" {
					it.Model = ev.Interaction.Model
				}
				if ev.Interaction.Status != "" {
					it.Status = ev.Interaction.Status
				}
				if ev.Interaction.Usage != nil {
					it.Usage = ev.Interaction.Usage
				}
			}
			completed = completed || ev.EventType == "interaction.completed"
		case "interaction.status_update":
			if ev.Status != "" {
				it.Status = ev.Status
			}
		case "error":
			e := &GeminiError{Code: "api_error"}
			if ev.Error != nil {
				e = parseGeminiError(0, nil, []byte(fmt.Sprintf(`{"error":{"code":%q,"message":%q}}`, ev.Error.Code, ev.Error.Message)))
			}
			if e.HTTPStatus == 0 {
				e.HTTPStatus = 500
			}
			return nil, e
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if !completed && len(order) == 0 {
		return nil, &GeminiError{HTTPStatus: 502, Code: "api_error", Message: "stream ended without a response"}
	}
	for _, i := range order {
		it.Steps = append(it.Steps, steps[i])
	}
	return it, nil
}

// applyDelta merges one step.delta into its step.
func applyDelta(st GeminiStep, d map[string]any, idx int, args map[int]*strings.Builder, on func(GeminiStreamEvent)) {
	typ, _ := d["type"].(string)
	switch typ {
	case "text":
		t, _ := d["text"].(string)
		if st["type"] == nil {
			st["type"] = "model_output"
		}
		content := asList(st["content"])
		var last map[string]any
		if n := len(content); n > 0 {
			last, _ = content[n-1].(map[string]any)
		}
		if last == nil || last["type"] != "text" {
			last = map[string]any{"type": "text", "text": ""}
			content = append(content, last)
		}
		prev, _ := last["text"].(string)
		last["text"] = prev + t
		if a := asList(d["annotations"]); len(a) > 0 {
			last["annotations"] = append(asList(last["annotations"]), a...)
		}
		st["content"] = content
		if t != "" && st.Type() == "model_output" {
			on(GeminiStreamEvent{Text: t})
		}
	case "text_annotation_delta":
		content := asList(st["content"])
		if n := len(content); n > 0 {
			if last, _ := content[n-1].(map[string]any); last != nil {
				last["annotations"] = append(asList(last["annotations"]), asList(d["annotations"])...)
			}
		}
	case "thought_signature":
		st["signature"] = d["signature"]
	case "thought_summary":
		// summaries are off by default; not shown or replayed
	case "arguments_delta":
		s, _ := d["arguments"].(string)
		b := args[idx]
		if b == nil {
			b = &strings.Builder{}
			args[idx] = b
		}
		b.WriteString(s)
	default:
		for k, v := range d {
			if k != "type" {
				st[k] = v
			}
		}
	}
}

// UsageFromGemini converts interaction usage. Thinking tokens count as output.
func UsageFromGemini(model string, u *GeminiUsage) Usage {
	if u == nil {
		return Usage{Model: model}
	}
	in := u.TotalInputTokens + u.TotalToolUseTokens - u.TotalCachedTokens
	if in < 0 {
		in = 0
	}
	return Usage{Model: model, TokensIn: in, CacheRead: u.TotalCachedTokens, TokensOut: u.TotalOutputTokens + u.TotalThoughtTokens}
}

// minGeminiOutput: Gemini counts "thinking" tokens against max_output_tokens, so the small budgets
// tuned for Claude (300–400) could end a reply before it starts. The free tier does not bill, so floor it.
const minGeminiOutput = 8192

// maxSearchesPerCall bounds web searches inside one Do/DoJSON call with WebSearch.
const maxSearchesPerCall = 3

func (c *Client) doGemini(ctx context.Context, call Call, jsonMode bool) (Result, error) {
	if limit, ok := DailyCap(call.Purpose); ok && c.usedToday(ctx, capGroup(call.Purpose)) >= limit {
		return Result{}, ErrDailyCap
	}
	model := c.gemModels.resolve(call.Model)
	maxOut := call.MaxTokens
	if maxOut < minGeminiOutput {
		maxOut = minGeminiOutput
	}
	req := GeminiRequest{Model: model, Input: []GeminiStep{UserStep(call.User)}, SystemInstruction: call.System,
		GenerationConfig: &GeminiGenerationConfig{MaxOutputTokens: maxOut}}
	switch {
	case len(call.JSONSchema) > 0:
		req.ResponseFormat = map[string]any{"type": "text", "mime_type": "application/json", "schema": call.JSONSchema}
	case jsonMode:
		req.ResponseFormat = map[string]any{"type": "text", "mime_type": "application/json"}
	}
	newsSearch := false
	if call.WebSearch {
		if GeminiGoogleSearch() {
			req.Tools = []GeminiTool{{Type: "google_search"}}
		} else {
			newsSearch = true
			req.Tools = []GeminiTool{WebSearchTool()}
		}
	}
	var maxWait time.Duration
	if capGroup(call.Purpose) != "" {
		maxWait = BulkMaxWait
	}

	total := Usage{Model: model, UserID: call.UserID, Purpose: call.Purpose}
	var sources []Source
	seen := map[string]bool{}
	addSrc := func(ss []Source) {
		for _, s := range ss {
			if !seen[s.URL] {
				seen[s.URL] = true
				sources = append(sources, s)
			}
		}
	}
	logged := false
	logUsage := func() {
		if !logged && (total.TokensIn+total.TokensOut+total.WebSearches > 0) {
			logged = true
			_ = c.LogUsage(ctx, total)
		}
	}
	searches := 0
	var it *GeminiInteraction
	for iter := 0; ; iter++ {
		var err error
		it, err = c.GeminiCreate(ctx, req, maxWait)
		if err != nil {
			logUsage()
			return Result{Usage: total, CostUSD: Cost(total), Sources: sources}, err
		}
		total.Model = it.Model
		total.Add(UsageFromGemini(it.Model, it.Usage))
		total.WebSearches += it.SearchCount()
		addSrc(it.Sources())
		calls := it.Calls()
		if !newsSearch || len(calls) == 0 || iter >= maxSearchesPerCall+1 {
			break
		}
		req.Model = it.Model // stay on the model that answered (fallback)
		req.Input = append(req.Input, it.Steps...)
		for _, st := range calls {
			id, name, args, _ := st.FunctionCall()
			if name != WebSearchToolName {
				req.Input = append(req.Input, FunctionResultStep(id, name, map[string]any{"error": "unknown function"}, true))
				continue
			}
			if searches >= maxSearchesPerCall {
				req.Input = append(req.Input, FunctionResultStep(id, name, map[string]any{"error": "search limit reached — answer now"}, true))
				continue
			}
			searches++
			total.WebSearches++
			q, _ := args["query"].(string)
			items, err := c.NewsSearch(ctx, q, 8)
			if err != nil {
				req.Input = append(req.Input, FunctionResultStep(id, name, map[string]any{"error": "search failed: " + err.Error()}, true))
				continue
			}
			addSrc(SearchSources(items))
			req.Input = append(req.Input, FunctionResultStep(id, name, map[string]any{"results": items}, false))
		}
	}
	logUsage()
	countMem(capGroup(call.Purpose))
	res := Result{Usage: total, CostUSD: Cost(total), Sources: sources, StopReason: it.Status, Text: it.Text()}
	if it.Status == "failed" && strings.TrimSpace(res.Text) == "" {
		return res, ErrRefused
	}
	return res, nil
}

// GeminiWebSearch runs the chat agent's web_search function: a news search (default; no model call) or,
// with GEMINI_WEB_SEARCH=google (paid keys), one grounded Google Search call on the chat model.
// Returns a short digest, its sources and the usage (already logged, web_searches = 1).
func (c *Client) GeminiWebSearch(ctx context.Context, userID *uuid.UUID, purpose, query, guidance string) (string, []Source, Usage, error) {
	if GeminiGoogleSearch() {
		r, err := c.doGemini(ctx, Call{UserID: userID, Purpose: purpose, Model: ModelChat, WebSearch: true, MaxTokens: 2000,
			System: guidance, User: query}, false)
		return r.Text, r.Sources, r.Usage, err
	}
	items, err := c.NewsSearch(ctx, query, 8)
	u := Usage{Model: c.gemModels.Chat, UserID: userID, Purpose: purpose, WebSearches: 1}
	_ = c.LogUsage(ctx, u) // counts towards the user's daily web-search cap
	if err != nil {
		return "", nil, u, err
	}
	return SearchDigest(items), SearchSources(items), u, nil
}

// UserMessage turns provider-neutral AI errors into a short line for users ("" = not one of ours).
func UserMessage(err error) string {
	switch {
	case errors.Is(err, ErrQuotaExhausted):
		return "Today's free AI quota is used up — it resets at midnight Pacific time (about 1:30 pm IST). Data pages still work."
	case errors.Is(err, ErrRateLimited):
		return "The free AI tier is rate-limited right now — please try again in a minute."
	case errors.Is(err, ErrDailyCap):
		return "Today's AI budget for this job is used up — it continues tomorrow."
	case errors.Is(err, ErrModelUnavailable):
		return "The configured Gemini model is not available for this API key — set GEMINI_MODEL_CHAT / GEMINI_MODEL_FAST in api/.env to a model your key can use (e.g. gemini-3.5-flash-lite) and restart."
	case errors.Is(err, ErrRefused):
		return "The AI declined to answer this request."
	}
	var ge *GeminiError
	if errors.As(err, &ge) {
		switch {
		case ge.HTTPStatus == 401 || ge.HTTPStatus == 403 || ge.Code == "authentication" || ge.Code == "permission_denied":
			return "The AI key was rejected — check GEMINI_API_KEY."
		case ge.HTTPStatus == 400 && strings.Contains(strings.ToLower(ge.Message), "api key"):
			return "The AI key was rejected — check GEMINI_API_KEY."
		case ge.HTTPStatus == 400:
			return "The AI service rejected the request (400)."
		case ge.HTTPStatus == 404:
			return "The configured Gemini model is not available for this API key — check GEMINI_MODEL_CHAT / GEMINI_MODEL_FAST."
		case ge.HTTPStatus == 429:
			return "The free AI tier is rate-limited right now — please try again in a minute."
		case ge.HTTPStatus == 503 || ge.HTTPStatus == 500 || ge.HTTPStatus == 502 || ge.HTTPStatus == 504:
			return "The AI service is overloaded — please try again shortly."
		}
		return fmt.Sprintf("AI request failed (%d).", ge.HTTPStatus)
	}
	return ""
}
