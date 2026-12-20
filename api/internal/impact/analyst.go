package impact

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"prebell/api/internal/llm"
	"prebell/api/internal/news"
)

// Analyst is the AI step. Implementations: *AIAnalyst (Claude via internal/llm) and fakes in tests.
type Analyst interface {
	Analyse(ctx context.Context, in Input) (Analysis, string, error) // analysis, model used
}

// Input is one news × company to analyse.
type Input struct {
	Title       string
	Body        string
	Source      string
	IsFiling    bool
	EventType   string // rule-based
	Importance  int    // rule-based
	PublishedAt time.Time
	Session     Session
	Context     Context
}

// ModelFor: Haiku for importance 1–3, Sonnet for 4–5 (§18 Model use).
func ModelFor(importance int) string {
	if importance >= 4 {
		return llm.ModelChat
	}
	return llm.ModelFast
}

// AIAnalyst calls the active AI provider with structured outputs: Claude via output_config.format =
// Schema(); Gemini via responseJsonSchema = Schema() (internal/llm). Both replies go through the same
// Validate + CoerceHorizon.
type AIAnalyst struct {
	C *llm.Client
}

const systemPrompt = `You are a careful Indian equity analyst. For ONE news item or exchange filing about ONE listed company,
estimate its likely price impact for a retail investor who holds or watches the stock.

Rules:
- Use only the facts in the news text and the context JSON. Never invent numbers. Every number you cite comes from them, with its date when known.
- direction: positive / negative / neutral / mixed. size: small (<1% move), medium (1–3%), large (>3%).
- horizon: "today" if the market is open now (the move so far is in the context), "next_session" if it came after 15:30 IST, before the open, or on a holiday; use "weeks" or "long_term" only when the effect clearly plays out later.
- Routine filings (trading-window closures, newspaper ads, duplicate share certificates, AGM notices) are importance 1, neutral, small, low confidence, no_action.
- Dividends, bonus issues and splits are price-neutral adjustments unless the amount is unusual.
- If the stock already moved (move_since_news_pct), say how much of the news looks priced in.
- For quarterly results announced after market hours: the "why" bullets give the key numbers vs last quarter and last year when available.
- why: 2–3 short bullets, each with a number when possible. watch_next: one short line.
- action_hint is for personal use only: no_action / review / consider_adding / consider_trimming. Prefer no_action or review unless the evidence is strong.
- confidence low when the text is a headline only, an opinion piece, or the company link is uncertain.`

// Analyse runs one structured-output request. Sonnet requests carry the server-side refusal fallback
// (llm.ApplyDefaults); usage is logged to ai_usage with purpose "impact".
func (a *AIAnalyst) Analyse(ctx context.Context, in Input) (Analysis, string, error) {
	model := ModelFor(in.Importance)
	cj, _ := json.MarshalIndent(in.Context, "", " ")
	kind := "News article"
	if in.IsFiling {
		kind = "Exchange filing"
	}
	market := "closed (next session reacts)"
	if in.Session.DuringMarket {
		market = "open (react today)"
	}
	user := fmt.Sprintf(`%s from %s, published %s IST. Market at that time: %s. Default horizon by the timing rule: %s.
Rule-based event type: %s (importance %d).

Headline: %s
Text: %s

Company context (JSON):
%s`, kind, in.Source, in.PublishedAt.In(in.Session.NextSession.Location()).Format("2 Jan 2006 15:04"), market, in.Session.Horizon,
		in.EventType, in.Importance, in.Title, nonEmpty(in.Body, "(headline only)"), string(cj))

	var out Analysis
	_, err := a.structured(ctx, model, "impact", systemPrompt, user, Schema(), 2000, &out)
	model = a.C.ModelID(model) // real id stored in news_impact.model (Gemini maps the tier)
	if err != nil {
		return Analysis{}, model, err
	}
	if err := out.Validate(); err != nil {
		return Analysis{}, model, fmt.Errorf("invalid analysis: %w", err)
	}
	out.Horizon = CoerceHorizon(out.Horizon, in.Session)
	return out, model, nil
}

// structured sends one request with output_config.format (JSON schema) and decodes the reply.
// It reuses the shared client from internal/llm (API(), ApplyDefaults, LogUsage) — Phase 4 does not
// change that package.
func (a *AIAnalyst) structured(ctx context.Context, model, purpose, system, user string, schema json.RawMessage, maxTokens int64, out any) (llm.Usage, error) {
	if a == nil || a.C == nil {
		return llm.Usage{}, llm.ErrNotConfigured
	}
	if a.C.Provider() == llm.ProviderGemini {
		// JSON mode with the schema, then the same decoding as below (DoJSON tolerates fences/prose).
		r, err := a.C.DoJSON(ctx, llm.Call{Model: model, Purpose: purpose, System: system, User: user,
			MaxTokens: maxTokens, JSONSchema: schema}, out)
		return r.Usage, err
	}
	p := anthropic.BetaMessageNewParams{
		Model:     anthropic.Model(model),
		MaxTokens: maxTokens,
		System:    []anthropic.BetaTextBlockParam{{Text: system}},
		Messages:  []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(user))},
		OutputConfig: anthropic.BetaOutputConfigParam{
			Effort: anthropic.BetaOutputConfigEffort("low"),
			Format: anthropic.BetaJSONOutputFormatParam{Schema: schema},
		},
	}
	llm.ApplyDefaults(&p)
	msg, err := a.C.API().Beta.Messages.New(ctx, p)
	if err != nil {
		return llm.Usage{}, err
	}
	u := llm.UsageFromBeta(model, msg.Usage)
	u.Purpose = purpose
	_ = a.C.LogUsage(ctx, u)
	if msg.StopReason == anthropic.BetaStopReasonRefusal {
		return u, llm.ErrRefused
	}
	if msg.StopReason == anthropic.BetaStopReasonMaxTokens {
		return u, fmt.Errorf("reply cut at max_tokens")
	}
	var sb strings.Builder
	for _, b := range msg.Content {
		if t, ok := b.AsAny().(anthropic.BetaTextBlock); ok {
			sb.WriteString(t.Text)
		}
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(sb.String())), out); err != nil {
		return u, llm.DecodeJSON(sb.String(), out)
	}
	return u, nil
}

// ResolveAmbiguous asks Haiku which of the group companies a headline is about ("Tata group stocks
// fall" → usually none). Returns only ids from the candidate list.
func (a *AIAnalyst) ResolveAmbiguous(ctx context.Context, title string, cands []news.Instrument) ([]int64, error) {
	if len(cands) == 0 {
		return nil, nil
	}
	if len(cands) > 40 {
		cands = cands[:40]
	}
	var lines []string
	allowed := map[int64]bool{}
	for _, c := range cands {
		lines = append(lines, fmt.Sprintf("%d: %s (%s)", c.ID, c.Name, c.Symbol))
		allowed[c.ID] = true
	}
	schema := json.RawMessage(`{"type":"object","properties":{"ids":{"type":"array","items":{"type":"integer"}}},"required":["ids"],"additionalProperties":false}`)
	var out struct {
		IDs []int64 `json:"ids"`
	}
	_, err := a.structured(ctx, llm.ModelFast, "news_match", "You tag Indian market headlines with the listed companies they are specifically about. Return an empty list when the headline is about a whole business group, the market, or none of the candidates.",
		"Headline: "+title+"\n\nCandidates (id: name (NSE symbol)):\n"+strings.Join(lines, "\n")+"\n\nWhich candidate ids is this headline specifically about?", schema, 300, &out)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for _, id := range out.IDs {
		if allowed[id] {
			ids = append(ids, id)
		}
	}
	if len(ids) > 3 {
		ids = nil // "group" story after all
	}
	return ids, nil
}

func nonEmpty(s, d string) string {
	if strings.TrimSpace(s) == "" {
		return d
	}
	return s
}
