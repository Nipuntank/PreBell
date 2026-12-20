// Package agent is the Phase 5 AI agent: a chat-tier tool loop over the app's own data (tools.go),
// with web search, conversation persistence (chat_session / chat_message), usage + daily web-search
// caps (ai_usage), "Should I invest?" reports, and the chat.Responder used by Telegram (Phase 3) and
// the web chat (SSE). Two providers (internal/llm): Claude — Sonnet 5.5 with Anthropic's server-side
// web_search / web_fetch (this file); Gemini — function calling on the Interactions API with a
// web_search function backed by a Google News search (gemini.go). Same events, sources and persistence.
package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"prebell/api/internal/chat"
	"prebell/api/internal/llm"
)

// AllowedDomains for web search (PROJECT_SCOPE §11.6).
var AllowedDomains = []string{"nseindia.com", "bseindia.com", "economictimes.indiatimes.com", "moneycontrol.com",
	"business-standard.com", "livemint.com", "reuters.com", "sebi.gov.in", "rbi.org.in"}

const (
	DefaultSearchCap     = 20 // web searches per user per IST day
	MaxSearchesPerAnswer = 3
	DefaultMaxIterations = 12
	historyMessages      = 20
)

// Agent wires the model, tools and storage.
type Agent struct {
	DB            Querier
	LLM           *llm.Client // nil = AI not configured
	Loc           *time.Location
	SearchCap     int
	MaxIterations int
	Now           func() time.Time
}

// New builds an agent. llmClient may be nil (AI not configured): every entry point then answers
// llm.NotConfiguredMessage without failing.
func New(db Querier, llmClient *llm.Client, loc *time.Location) *Agent {
	cap := DefaultSearchCap
	if v, err := strconv.Atoi(os.Getenv("AGENT_WEB_SEARCH_DAILY_CAP")); err == nil && v >= 0 {
		cap = v
	}
	return &Agent{DB: db, LLM: llmClient, Loc: loc, SearchCap: cap, MaxIterations: DefaultMaxIterations, Now: time.Now}
}

// Configured reports whether the model is available.
func (a *Agent) Configured() bool { return a != nil && a.LLM != nil }

func (a *Agent) tools() *Tools { return &Tools{DB: a.DB, Loc: a.Loc} }

// ---- events (SSE for web) ----

// Event is one streaming event for the web chat (see docs/agent.md "SSE events").
type Event struct {
	Name string
	Data any
}

// Emit receives events; nil = no streaming (Telegram, reports).
type Emit func(Event)

// Source is one web page an answer used (same shape as llm.Source).
type Source = llm.Source

type ToolCall struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Label   string `json:"label"`
	Summary string `json:"summary,omitempty"`
	Error   bool   `json:"error,omitempty"`
}

// RunRequest is one user turn.
type RunRequest struct {
	UserID    uuid.UUID
	Channel   string // web | telegram
	SessionID int64
	Text      string
	Purpose   string // chat | report
	NoPersist bool   // reports keep their own record
	NoWeb     bool
	MaxTokens int64
}

type RunResult struct {
	SessionID int64      `json:"sessionId"`
	MessageID int64      `json:"messageId"`
	Text      string     `json:"text"`
	Sources   []Source   `json:"sources"`
	Tools     []ToolCall `json:"tools"`
	Usage     UsageView  `json:"usage"`
	Refused   bool       `json:"refused,omitempty"`
}

type UsageView struct {
	TokensIn    int64   `json:"tokensIn"`
	TokensOut   int64   `json:"tokensOut"`
	CostUSD     float64 `json:"costUsd"`
	WebSearches int64   `json:"webSearches"`
}

// ErrSessionNotFound: the session id does not belong to this user.
var ErrSessionNotFound = errors.New("chat session not found")

func (a *Agent) emit(e Emit, name string, data any) {
	if e != nil {
		e(Event{Name: name, Data: data})
	}
}

// Run executes one user turn (persisting both sides unless NoPersist).
func (a *Agent) Run(ctx context.Context, req RunRequest, emit Emit) (*RunResult, error) {
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return nil, errors.New("empty message")
	}
	if utf8.RuneCountInString(text) > 4000 {
		return nil, errors.New("message too long (max 4000 characters)")
	}
	if req.Channel == "" {
		req.Channel = "web"
	}
	if req.Purpose == "" {
		req.Purpose = "chat"
	}
	res := &RunResult{Sources: []Source{}, Tools: []ToolCall{}}

	var history []histTurn
	if !req.NoPersist {
		sid, err := a.ensureSession(ctx, req.UserID, req.Channel, req.SessionID, text)
		if err != nil {
			return nil, err
		}
		res.SessionID = sid
		a.emit(emit, "session", map[string]any{"sessionId": sid})
		if a.Configured() {
			if history, err = a.loadHistory(ctx, req.UserID, sid); err != nil {
				return nil, err
			}
		}
		if _, err := a.saveMessage(ctx, sid, req.UserID, "user", map[string]any{"text": text}, 0, 0); err != nil {
			return nil, err
		}
	}

	if !a.Configured() {
		res.Text = llm.NotConfiguredMessage
		a.emit(emit, "delta", map[string]any{"text": res.Text})
		if !req.NoPersist {
			id, err := a.saveMessage(ctx, res.SessionID, req.UserID, "assistant", map[string]any{"text": res.Text, "notConfigured": true}, 0, 0)
			if err != nil {
				return nil, err
			}
			res.MessageID = id
		}
		a.emit(emit, "done", res)
		return res, nil
	}

	if err := a.loop(ctx, req, history, text, res, emit); err != nil {
		a.emit(emit, "error", map[string]any{"message": userError(err)})
		if !req.NoPersist && res.SessionID != 0 {
			_, _ = a.saveMessage(context.WithoutCancel(ctx), res.SessionID, req.UserID, "assistant",
				map[string]any{"text": "⚠ " + userError(err), "error": true, "tools": res.Tools}, res.Usage.TokensIn, res.Usage.TokensOut)
		}
		return res, err
	}
	if !req.NoPersist {
		content := map[string]any{"text": res.Text, "tools": res.Tools, "sources": res.Sources, "costUsd": res.Usage.CostUSD}
		id, err := a.saveMessage(ctx, res.SessionID, req.UserID, "assistant", content, res.Usage.TokensIn, res.Usage.TokensOut)
		if err != nil {
			return nil, err
		}
		res.MessageID = id
	}
	a.emit(emit, "done", res)
	return res, nil
}

func userError(err error) string {
	if m := llm.UserMessage(err); m != "" { // Gemini + provider-neutral (quota, rate limit) errors
		return m
	}
	var apiErr *anthropic.Error
	switch {
	case errors.As(err, &apiErr):
		switch apiErr.StatusCode {
		case 429:
			return "The AI service is rate-limited right now — please try again in a minute."
		case 401, 403:
			return "The AI key was rejected — check ANTHROPIC_API_KEY."
		case 529, 500, 502, 503:
			return "The AI service is overloaded — please try again shortly."
		}
		return fmt.Sprintf("AI request failed (%d).", apiErr.StatusCode)
	case errors.Is(err, context.DeadlineExceeded):
		return "The answer took too long and was stopped."
	case errors.Is(err, context.Canceled):
		return "Stopped."
	}
	return "Something went wrong while answering."
}

func (a *Agent) toolParams(webBudget int64) []anthropic.BetaToolUnionParam {
	out := make([]anthropic.BetaToolUnionParam, 0, len(ToolDefs)+2)
	for _, d := range ToolDefs {
		props := d.Props
		if props == nil {
			props = map[string]any{}
		}
		tp := anthropic.BetaToolParam{
			Name:                d.Name,
			Description:         anthropic.String(d.Description),
			InputSchema:         anthropic.BetaToolInputSchemaParam{Properties: props, Required: d.Required},
			EagerInputStreaming: anthropic.Bool(true),
		}
		out = append(out, anthropic.BetaToolUnionParam{OfTool: &tp})
	}
	if webBudget > 0 {
		out = append(out,
			anthropic.BetaToolUnionParam{OfWebSearchTool20260209: &anthropic.BetaWebSearchTool20260209Param{
				MaxUses:        anthropic.Int(webBudget),
				AllowedDomains: AllowedDomains,
				UserLocation: anthropic.BetaUserLocationParam{Country: anthropic.String("IN"), Timezone: anthropic.String("Asia/Kolkata"),
					City: anthropic.String("Mumbai"), Region: anthropic.String("Maharashtra")},
			}},
			anthropic.BetaToolUnionParam{OfWebFetchTool20260209: &anthropic.BetaWebFetchTool20260209Param{
				MaxUses:          anthropic.Int(3),
				AllowedDomains:   AllowedDomains,
				MaxContentTokens: anthropic.Int(20000),
			}},
		)
	}
	return out
}

// SearchesToday returns web searches used today (IST) by the user.
func (a *Agent) SearchesToday(ctx context.Context, userID uuid.UUID) (int, error) {
	var n int
	err := a.DB.QueryRow(ctx, `select coalesce(sum(web_searches), 0)::int from ai_usage
		where user_id = $1 and usage_date = (now() at time zone 'Asia/Kolkata')::date`, userID).Scan(&n)
	return n, err
}

func (a *Agent) loop(ctx context.Context, req RunRequest, history []histTurn, text string,
	res *RunResult, emit Emit) error {
	now := a.Now().In(a.Loc)
	var risk string
	_ = a.DB.QueryRow(ctx, `select risk_level from profile where user_id = $1`, req.UserID).Scan(&risk)

	webBudget := int64(0)
	extra := ""
	if !req.NoWeb {
		used, err := a.SearchesToday(ctx, req.UserID)
		if err != nil {
			return err
		}
		left := a.SearchCap - used
		switch {
		case left <= 0:
			extra = " Web search is OFF for the rest of today (the user's daily cap is used up) — answer from the database and say so if relevant."
		case left < MaxSearchesPerAnswer:
			webBudget = int64(left)
		default:
			webBudget = MaxSearchesPerAnswer
		}
	} else {
		extra = " Web search is not available for this task."
	}
	if a.LLM.Provider() == llm.ProviderGemini {
		return a.loopGemini(ctx, req, history, text, res, emit, now, risk, webBudget, extra)
	}

	msgs := append(anthropicHistory(history), anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(text)))
	maxTok := req.MaxTokens
	if maxTok == 0 {
		maxTok = 16000
	}
	params := anthropic.BetaMessageNewParams{
		Model:     anthropic.Model(llm.ModelChat),
		MaxTokens: maxTok,
		System: []anthropic.BetaTextBlockParam{
			{Text: SystemPrompt, CacheControl: anthropic.NewBetaCacheControlEphemeralParam()},
			{Text: UserContext(now, risk, req.Channel) + extra},
		},
		Tools:        a.toolParams(webBudget),
		OutputConfig: anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffort("medium")},
	}
	llm.ApplyDefaults(&params)

	total := llm.Usage{Model: llm.ModelChat, Purpose: req.Purpose, UserID: &req.UserID}
	defer func() {
		if total.TokensIn+total.TokensOut > 0 {
			_ = a.LLM.LogUsage(context.WithoutCancel(ctx), total)
		}
	}()
	var parts []string
	seenSrc := map[string]bool{}
	toolIdx := map[string]int{}
	var webResults []Source

	maxIter := a.MaxIterations
	if maxIter <= 0 {
		maxIter = DefaultMaxIterations
	}
	for iter := 0; iter < maxIter; iter++ {
		params.Messages = msgs
		stream := a.LLM.API().Beta.Messages.NewStreaming(ctx, params)
		msg := anthropic.BetaMessage{}
		var cur strings.Builder
		for stream.Next() {
			ev := stream.Current()
			if err := msg.Accumulate(ev); err != nil {
				stream.Close()
				return err
			}
			switch ev.Type {
			case "content_block_start":
				cb := ev.ContentBlock
				if cb.Type == "tool_use" || cb.Type == "server_tool_use" {
					tc := ToolCall{ID: cb.ID, Name: cb.Name, Label: ToolLabel(cb.Name)}
					toolIdx[cb.ID] = len(res.Tools)
					res.Tools = append(res.Tools, tc)
					a.emit(emit, "tool", map[string]any{"id": tc.ID, "name": tc.Name, "label": tc.Label, "status": "start"})
				}
			case "content_block_delta":
				if ev.Delta.Type == "text_delta" && ev.Delta.Text != "" {
					cur.WriteString(ev.Delta.Text)
					a.emit(emit, "delta", map[string]any{"text": ev.Delta.Text})
				}
			}
		}
		if err := stream.Err(); err != nil {
			stream.Close()
			return err
		}
		stream.Close()
		u := llm.UsageFromBeta(llm.ModelChat, msg.Usage)
		total.Add(u)
		if t := strings.TrimSpace(cur.String()); t != "" {
			parts = append(parts, t)
		}
		msgs = append(msgs, msg.ToParam())

		// server tool results + citations → sources
		var toolResults []anthropic.BetaContentBlockParamUnion
		for _, b := range msg.Content {
			switch v := b.AsAny().(type) {
			case anthropic.BetaWebSearchToolResultBlock:
				summary := ""
				if v.Content.ErrorCode != "" {
					summary = "web search unavailable: " + string(v.Content.ErrorCode)
				} else {
					summary = fmt.Sprintf("%d results", len(v.Content.OfBetaWebSearchResultBlockArray))
					for _, r := range v.Content.OfBetaWebSearchResultBlockArray {
						webResults = append(webResults, Source{URL: r.URL, Title: r.Title})
					}
				}
				a.finishTool(res, toolIdx, v.ToolUseID, summary, v.Content.ErrorCode != "", emit)
			case anthropic.BetaWebFetchToolResultBlock:
				a.finishTool(res, toolIdx, v.ToolUseID, "page read", false, emit)
			case anthropic.BetaTextBlock:
				for _, c := range v.Citations {
					if c.URL != "" && !seenSrc[c.URL] {
						seenSrc[c.URL] = true
						res.Sources = append(res.Sources, Source{URL: c.URL, Title: c.Title})
					}
				}
			case anthropic.BetaToolUseBlock:
				if msg.StopReason != anthropic.BetaStopReasonToolUse {
					continue
				}
				out, err := a.tools().Exec(ctx, req.UserID, v.Name, json.RawMessage(v.JSON.Input.Raw()))
				isErr := false
				var body string
				if err != nil {
					isErr = true
					var te ToolError
					if errors.As(err, &te) {
						body = te.Msg
					} else {
						slog.Error("agent tool failed", "tool", v.Name, "err", err)
						body = "internal error while reading data"
					}
				} else {
					bs, _ := json.Marshal(out)
					body = string(bs)
				}
				a.finishTool(res, toolIdx, v.ID, toolSummary(v.Name, v.JSON.Input.Raw(), isErr), isErr, emit)
				toolResults = append(toolResults, anthropic.NewBetaToolResultBlock(v.ID, body, isErr))
			}
		}

		switch msg.StopReason {
		case anthropic.BetaStopReasonToolUse:
			if len(toolResults) == 0 {
				return errors.New("model asked for tools but sent none")
			}
			msgs = append(msgs, anthropic.NewBetaUserMessage(toolResults...))
			continue
		case anthropic.BetaStopReasonPauseTurn:
			continue // server tool loop paused; re-send as is
		case anthropic.BetaStopReasonRefusal:
			res.Refused = true
			parts = append(parts, "I can't help with that request.")
		case anthropic.BetaStopReasonMaxTokens:
			parts = append(parts, "_(answer cut off at the length limit)_")
		}
		break
	}
	a.finishRun(ctx, req, res, parts, webResults, seenSrc, total, llm.Usage{}, emit)
	return nil
}

// finishRun picks the sources, fills text + usage and stores web finds (shared by both providers).
// extra is usage already logged elsewhere (Gemini's grounded search calls) that the view still shows.
func (a *Agent) finishRun(ctx context.Context, req RunRequest, res *RunResult, parts []string, webResults []Source,
	seenSrc map[string]bool, total, extra llm.Usage, emit Emit) {
	searches := total.WebSearches + extra.WebSearches
	// Sources: cited links first, then any search results the answer linked to.
	for _, s := range webResults {
		if !seenSrc[s.URL] && strings.Contains(strings.Join(parts, "\n"), s.URL) {
			seenSrc[s.URL] = true
			res.Sources = append(res.Sources, s)
		}
	}
	if len(res.Sources) == 0 && searches > 0 {
		for i, s := range webResults {
			if i >= 5 {
				break
			}
			if !seenSrc[s.URL] {
				seenSrc[s.URL] = true
				res.Sources = append(res.Sources, s)
			}
		}
	}
	res.Text = strings.Join(parts, "\n\n")
	if res.Text == "" {
		res.Text = "_(no answer)_"
	}
	res.Usage = UsageView{TokensIn: total.TokensIn + total.CacheRead + total.CacheWrite + extra.TokensIn + extra.CacheRead,
		TokensOut: total.TokensOut + extra.TokensOut, CostUSD: llm.Cost(total) + llm.Cost(extra), WebSearches: searches}
	if len(res.Sources) > 0 {
		a.emit(emit, "sources", map[string]any{"sources": res.Sources})
	}
	if len(webResults) > 0 {
		if err := a.saveWebFinds(context.WithoutCancel(ctx), req.UserID, webResults); err != nil {
			slog.Warn("agent: saving web finds failed", "err", err)
		}
	}
}

func (a *Agent) finishTool(res *RunResult, idx map[string]int, id, summary string, isErr bool, emit Emit) {
	i, ok := idx[id]
	if !ok {
		return
	}
	res.Tools[i].Summary, res.Tools[i].Error = summary, isErr
	status := "done"
	if isErr {
		status = "error"
	}
	a.emit(emit, "tool", map[string]any{"id": id, "name": res.Tools[i].Name, "label": res.Tools[i].Label, "status": status, "summary": summary})
}

func toolSummary(name, raw string, isErr bool) string {
	var in map[string]any
	_ = json.Unmarshal([]byte(raw), &in)
	var bits []string
	for _, k := range []string{"symbol", "symbols", "query", "target", "scheme", "period", "date", "kind"} {
		if v, ok := in[k]; ok {
			switch x := v.(type) {
			case []any:
				var ss []string
				for _, e := range x {
					ss = append(ss, fmt.Sprint(e))
				}
				bits = append(bits, strings.Join(ss, ", "))
			default:
				bits = append(bits, fmt.Sprint(x))
			}
		}
	}
	s := strings.Join(bits, " · ")
	if isErr {
		s += " (failed)"
	}
	return strings.TrimSpace(s)
}

// ---- persistence ----

func (a *Agent) ensureSession(ctx context.Context, userID uuid.UUID, channel string, sessionID int64, firstText string) (int64, error) {
	if sessionID != 0 {
		var id int64
		err := a.DB.QueryRow(ctx, `update chat_session set updated_at = now() where id = $1 and user_id = $2 returning id`, sessionID, userID).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrSessionNotFound
		}
		return id, err
	}
	if channel == "telegram" { // continue the recent Telegram conversation
		var id int64
		err := a.DB.QueryRow(ctx, `update chat_session set updated_at = now() where id = (
			select id from chat_session where user_id = $1 and channel = 'telegram' and updated_at > now() - interval '6 hours'
			order by updated_at desc limit 1) returning id`, userID).Scan(&id)
		if err == nil {
			return id, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return 0, err
		}
	}
	title := firstText
	if utf8.RuneCountInString(title) > 60 {
		title = string([]rune(title)[:57]) + "…"
	}
	var id int64
	err := a.DB.QueryRow(ctx, `insert into chat_session (user_id, channel, title) values ($1, $2, $3) returning id`, userID, channel, title).Scan(&id)
	return id, err
}

func (a *Agent) saveMessage(ctx context.Context, sessionID int64, userID uuid.UUID, role string, content map[string]any, in, out int64) (int64, error) {
	b, err := json.Marshal(content)
	if err != nil {
		return 0, err
	}
	var id int64
	var tin, tout any
	if in > 0 || out > 0 {
		tin, tout = in, out
	}
	err = a.DB.QueryRow(ctx, `insert into chat_message (session_id, user_id, role, content, tokens_in, tokens_out)
		values ($1, $2, $3, $4, $5, $6) returning id`, sessionID, userID, role, b, tin, tout).Scan(&id)
	if err == nil {
		_, _ = a.DB.Exec(ctx, `update chat_session set updated_at = now() where id = $1`, sessionID)
	}
	return id, err
}

// histTurn is one replayed chat turn (role user | assistant, plain text).
type histTurn struct{ role, text string }

func anthropicHistory(turns []histTurn) []anthropic.BetaMessageParam {
	var out []anthropic.BetaMessageParam
	for _, t := range turns {
		if t.role == "user" {
			out = append(out, anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(t.text)))
		} else {
			out = append(out, anthropic.BetaMessageParam{OfAssistant: &anthropic.BetaAssistantMessageParam{
				Content: []anthropic.BetaContentBlockParamUnion{anthropic.NewBetaTextBlock(t.text)}}})
		}
	}
	return out
}

// loadHistory returns the last messages of a session as plain text turns (tool traffic is not replayed).
func (a *Agent) loadHistory(ctx context.Context, userID uuid.UUID, sessionID int64) ([]histTurn, error) {
	rows, err := a.DB.Query(ctx, `select role, content->>'text', coalesce((content->>'error')::boolean, false) or coalesce((content->>'notConfigured')::boolean, false)
		from (select * from chat_message where session_id = $1 and user_id = $2 order by created_at desc, id desc limit $3) m
		order by created_at, id`, sessionID, userID, historyMessages)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var turns []histTurn
	for rows.Next() {
		var role string
		var text *string
		var skip bool
		if err := rows.Scan(&role, &text, &skip); err != nil {
			return nil, err
		}
		if text == nil || strings.TrimSpace(*text) == "" || skip {
			continue
		}
		turns = append(turns, histTurn{role, *text})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Strict alternation starting with user and ending with assistant (the new user turn follows).
	var out []histTurn
	want := "user"
	for i := 0; i < len(turns); i++ {
		t := turns[i]
		if t.role != want {
			continue
		}
		if t.role == "user" {
			// only keep a user turn that has an assistant answer after it
			if i+1 >= len(turns) || turns[i+1].role != "assistant" {
				continue
			}
			out = append(out, t)
			want = "assistant"
		} else {
			out = append(out, t)
			want = "user"
		}
	}
	return out, nil
}

// saveWebFinds stores web results that mention one of the user's held/starred stocks in news_item
// (source 'web_search') + news_company, so they show on the site and aren't searched again (§11.6).
func (a *Agent) saveWebFinds(ctx context.Context, userID uuid.UUID, results []Source) error {
	rows, err := a.DB.Query(ctx, `select distinct i.id, i.nse_symbol, i.name from instrument i where i.nse_symbol is not null and i.id in (
		select instrument_id from holding where user_id = $1 and qty > 0 and instrument_id is not null
		union select instrument_id from star where user_id = $1 and instrument_id is not null)`, userID)
	if err != nil {
		return err
	}
	type ins struct {
		id         int64
		sym, label string
	}
	var list []ins
	for rows.Next() {
		var x ins
		var name string
		if err := rows.Scan(&x.id, &x.sym, &name); err != nil {
			rows.Close()
			return err
		}
		x.label = MatchName(name)
		list = append(list, x)
	}
	rows.Close()
	if len(list) == 0 {
		return nil
	}
	for _, r := range results {
		if r.URL == "" || r.Title == "" {
			continue
		}
		title := strings.ToLower(r.Title)
		for _, x := range list {
			if !(containsWord(title, strings.ToLower(x.sym)) || (x.label != "" && strings.Contains(title, x.label))) {
				continue
			}
			h := sha256.Sum256([]byte(r.URL))
			var nid int64
			err := a.DB.QueryRow(ctx, `insert into news_item (source, url, url_hash, title, published_at) values ('web_search', $1, $2, $3, now())
				on conflict (url_hash) do update set url_hash = excluded.url_hash returning id`, r.URL, hex.EncodeToString(h[:]), r.Title).Scan(&nid)
			if err != nil {
				return err
			}
			if _, err := a.DB.Exec(ctx, `insert into news_company (news_id, instrument_id, match_method) values ($1, $2, 'dictionary')
				on conflict do nothing`, nid, x.id); err != nil {
				return err
			}
		}
	}
	return nil
}

// MatchName reduces a company name to a distinctive lower-case phrase ("Infosys Limited" → "infosys").
func MatchName(name string) string {
	n := strings.ToLower(name)
	for _, suf := range []string{" limited", " ltd.", " ltd", " (india)", " india", " corporation", " company", " industries"} {
		n = strings.TrimSuffix(n, suf)
	}
	n = strings.TrimSpace(n)
	if len(n) < 5 {
		return ""
	}
	return n
}

func containsWord(s, w string) bool {
	if len(w) < 3 {
		return false
	}
	i := strings.Index(s, w)
	for i >= 0 {
		before := i == 0 || !isAlnum(s[i-1])
		after := i+len(w) >= len(s) || !isAlnum(s[i+len(w)])
		if before && after {
			return true
		}
		j := strings.Index(s[i+1:], w)
		if j < 0 {
			break
		}
		i = i + 1 + j
	}
	return false
}

func isAlnum(c byte) bool { return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' }

// ---- chat.Responder (Telegram + any other channel) ----

// Reply implements chat.Responder. Telegram replies are converted to its HTML subset.
func (a *Agent) Reply(ctx context.Context, req chat.Request) (chat.Reply, error) {
	res, err := a.Run(ctx, RunRequest{UserID: req.UserID, Channel: req.Channel, SessionID: req.SessionID, Text: req.Text}, nil)
	if err != nil && res == nil {
		return chat.Reply{}, err
	}
	out := chat.Reply{SessionID: res.SessionID, Text: res.Text}
	if err != nil {
		out.Text = "⚠ " + userError(err)
	}
	for _, s := range res.Sources {
		out.Sources = append(out.Sources, s.URL)
	}
	if req.Channel == "telegram" {
		out.Text = TelegramHTML(out.Text, res.Sources)
	}
	return out, nil
}

var _ chat.Responder = (*Agent)(nil)
