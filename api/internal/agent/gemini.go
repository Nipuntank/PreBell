package agent

// Gemini chat loop: same contract as the Claude loop in agent.go (SSE events session / delta / tool /
// sources / done, tool labels, persistence, ai_usage) using function calling on Google's Interactions
// API (internal/llm/gemini.go): streamed, stateless — each round sends the whole conversation plus the
// model's previous steps exactly as received (thought signatures), then the function results.
//
// Web search on Gemini: Google Search grounding is not available on the free tier, so the chat model
// gets a `web_search` FUNCTION; executing it runs a Google News search (llm.GeminiWebSearch) and hands
// back a dated digest + the source links (GEMINI_WEB_SEARCH=google uses a grounded call instead). The
// same per-answer (MaxSearchesPerAnswer) and per-user daily (AGENT_WEB_SEARCH_DAILY_CAP) caps apply.
// There is no web_fetch equivalent on Gemini.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"prebell/api/internal/llm"
)

const geminiSearchTool = llm.WebSearchToolName

// geminiTools declares ToolDefs (+ web_search when the budget allows) as Gemini functions.
func geminiTools(web bool) []llm.GeminiTool {
	out := make([]llm.GeminiTool, 0, len(ToolDefs)+1)
	for _, d := range ToolDefs {
		props := d.Props
		if props == nil {
			props = map[string]any{}
		}
		schema := map[string]any{"type": "object", "properties": props}
		if len(d.Required) > 0 {
			schema["required"] = d.Required
		}
		out = append(out, llm.FunctionTool(d.Name, d.Description, schema))
	}
	if web {
		out = append(out, llm.WebSearchTool())
	}
	return out
}

type geminiCall struct {
	id   string // Gemini's call id (ours if it sends none)
	name string
	args map[string]any
}

func (a *Agent) loopGemini(ctx context.Context, req RunRequest, history []histTurn, text string, res *RunResult, emit Emit,
	now time.Time, risk string, webBudget int64, extra string) error {
	model := a.LLM.GeminiModel(llm.ModelChat)
	maxTok := req.MaxTokens
	if maxTok == 0 {
		maxTok = 16000
	}
	greq := llm.GeminiRequest{
		Model:             model,
		SystemInstruction: SystemPrompt + "\n\n" + UserContext(now, risk, req.Channel) + extra,
		Tools:             geminiTools(webBudget > 0),
		GenerationConfig:  &llm.GeminiGenerationConfig{MaxOutputTokens: maxTok},
	}
	for _, t := range history {
		if t.role == "assistant" {
			greq.Input = append(greq.Input, llm.ModelTextStep(t.text))
		} else {
			greq.Input = append(greq.Input, llm.UserStep(t.text))
		}
	}
	greq.Input = append(greq.Input, llm.UserStep(text))

	total := llm.Usage{Model: model, Purpose: req.Purpose, UserID: &req.UserID}
	searchUsage := llm.Usage{Model: model} // logged per search by llm; shown in the view only
	defer func() {
		if total.TokensIn+total.TokensOut > 0 {
			_ = a.LLM.LogUsage(context.WithoutCancel(ctx), total)
		}
	}()
	var parts []string
	seenSrc := map[string]bool{}
	toolIdx := map[string]int{}
	var webResults []Source
	searches := int64(0)

	maxIter := a.MaxIterations
	if maxIter <= 0 {
		maxIter = DefaultMaxIterations
	}
	for iter := 0; iter < maxIter; iter++ {
		var (
			calls []geminiCall
			cur   strings.Builder
		)
		it, err := a.LLM.GeminiStream(ctx, greq, func(ev llm.GeminiStreamEvent) {
			if ev.Text != "" {
				cur.WriteString(ev.Text)
				a.emit(emit, "delta", map[string]any{"text": ev.Text})
			}
			id, name, args, ok := ev.Step.FunctionCall()
			if !ok {
				return
			}
			if id == "" {
				id = fmt.Sprintf("gcall_%d_%d", iter, len(calls))
				ev.Step["id"] = id
			}
			calls = append(calls, geminiCall{id: id, name: name, args: args})
			tc := ToolCall{ID: id, Name: name, Label: ToolLabel(name)}
			toolIdx[id] = len(res.Tools)
			res.Tools = append(res.Tools, tc)
			a.emit(emit, "tool", map[string]any{"id": tc.ID, "name": tc.Name, "label": tc.Label, "status": "start"})
		})
		if errors.Is(err, llm.ErrRefused) {
			res.Refused = true
			parts = append(parts, "I can't help with that request.")
			break
		}
		if err != nil {
			return err
		}
		greq.Model = it.Model // stay on the model that answered (fast-model fallback)
		total.Model = it.Model
		searchUsage.Model = it.Model
		total.Add(llm.UsageFromGemini(it.Model, it.Usage))
		if t := strings.TrimSpace(cur.String()); t != "" {
			parts = append(parts, t)
		}
		if len(calls) == 0 {
			if it.Status == "incomplete" {
				parts = append(parts, "_(answer cut off at the length limit)_")
			}
			break
		}

		greq.Input = append(greq.Input, it.Steps...)
		for _, c := range calls {
			raw, _ := json.Marshal(c.args)
			var result any
			isErr := false
			if c.name == geminiSearchTool && webBudget > 0 {
				body, srcs, u, failed := a.geminiSearch(ctx, req, now, c.args, &searches, webBudget)
				searchUsage.Add(u)
				webResults = append(webResults, srcs...)
				summary := fmt.Sprintf("%d results", len(srcs))
				if failed {
					summary = "web search unavailable"
					result = map[string]any{"error": body}
				} else {
					result = body
				}
				isErr = failed
				a.finishTool(res, toolIdx, c.id, summary, failed, emit)
			} else {
				out, err := a.tools().Exec(ctx, req.UserID, c.name, raw)
				isErr = err != nil
				if isErr {
					var te ToolError
					msg := "internal error while reading data"
					if errors.As(err, &te) {
						msg = te.Msg
					} else {
						slog.Error("agent tool failed", "tool", c.name, "err", err)
					}
					result = map[string]any{"error": msg}
				} else {
					bs, _ := json.Marshal(out)
					result = map[string]any{"result": json.RawMessage(bs)}
				}
				a.finishTool(res, toolIdx, c.id, toolSummary(c.name, string(raw), isErr), isErr, emit)
			}
			greq.Input = append(greq.Input, llm.FunctionResultStep(c.id, c.name, result, isErr))
		}
	}
	a.finishRun(ctx, req, res, parts, webResults, seenSrc, total, searchUsage, emit)
	return nil
}

// geminiSearch runs the web_search function (news search, or a grounded call with GEMINI_WEB_SEARCH=google).
// Returns the body for the model, the sources, the call's usage and whether it failed.
func (a *Agent) geminiSearch(ctx context.Context, req RunRequest, now time.Time, args map[string]any, used *int64, budget int64) (any, []Source, llm.Usage, bool) {
	q, _ := args["query"].(string)
	q = strings.TrimSpace(q)
	if q == "" {
		return "query is required", nil, llm.Usage{}, true
	}
	if *used >= budget {
		return "web search limit for this answer reached — answer from the data you already have", nil, llm.Usage{}, true
	}
	*used++
	guidance := fmt.Sprintf(`You are a web research helper for an Indian stock-market research app. Today is %s (IST).
Search the web for the user's query and reply with a short factual digest (at most ~150 words): the most recent relevant facts, each with its date and the site it came from.
Prefer these sources: %s. Say plainly if nothing recent or relevant was found. No opinions, no advice.`,
		now.Format("2 Jan 2006"), strings.Join(AllowedDomains, ", "))
	text, srcs, u, err := a.LLM.GeminiWebSearch(ctx, &req.UserID, req.Purpose, q, guidance)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return "web search timed out", nil, u, true
		}
		slog.Warn("agent: gemini web search failed", "err", err)
		msg := llm.UserMessage(err)
		if msg == "" {
			msg = "search failed"
		}
		return "web search unavailable: " + msg, nil, u, true
	}
	if len(srcs) > 8 {
		srcs = srcs[:8]
	}
	return map[string]any{"digest": strings.TrimSpace(text), "sources": srcs}, srcs, u, false
}
