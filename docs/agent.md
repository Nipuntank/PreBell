# AI agent (Phase 5)

The agent answers questions about the user's portfolio, starred stocks and the Indian market from
the app's own database, and writes "Should I invest in X?" reports. Signals, scores and buy zones are
**computed in code** (Python, nightly); the AI only explains them and answers questions.

Code: `api/internal/llm` (shared AI client: Claude or Gemini), `api/internal/agent` (tools, loop
— `agent.go` Claude, `gemini.go` Gemini —, reports, review list), `api/internal/modules/{chat,reports,signals,review}/` (HTTP, and `signals/jobs.go`, `reports/jobs.go` for cron).

## Turning it on

| Env var | Default | Effect |
|---|---|---|
| `AI_PROVIDER` | auto | `claude` or `gemini`. Unset → Claude if `ANTHROPIC_API_KEY` is set, else Gemini if `GEMINI_API_KEY` is set, else AI is off. An explicit value without its key = AI off. |
| `GEMINI_API_KEY` | empty | Google AI Studio key (free tier) — see "AI providers" below. |
| `ANTHROPIC_API_KEY` | empty | Claude key. With no key at all every AI entry point answers *"AI not configured yet …"* (chat, Telegram, reports = 503, explanations skipped). Signals, scores, review list keep working. |
| `AGENT_WEB_SEARCH_DAILY_CAP` | `20` | Web searches per user per IST day. |
| `ANTHROPIC_BASE_URL` | SDK default | Read by the SDK (tests point it at a fake server). |

Restart the API after setting the key. `GET /api/ai/status` shows `configured`, `provider`, the real
chat/fast model ids, searches used today and the cap.

## AI providers

Callers never name a provider: they pass a tier (`llm.ModelFast` / `llm.ModelChat`) to
`Do` / `DoJSON` / `Complete`, and `internal/llm` routes it to the active provider. Switch with one
setting (`AI_PROVIDER`) and restart.

**Gemini (free).** Get a key at [aistudio.google.com](https://aistudio.google.com) → *Get API key* →
*Create API key* (no billing account needed), put it in `api/.env` as `GEMINI_API_KEY=…` (and
`AI_PROVIDER=gemini` if you also have a Claude key), restart the API.

**API.** New Gemini keys (the `AQ.…` kind) can no longer call `models:generateContent` — it answers
404 with an empty body, or *"This model … is no longer available to new users … use the Interactions
API"*. The app therefore calls Google's **Interactions API** (`POST /v1beta/interactions`, header
`x-goog-api-key`, `Api-Revision: 2026-05-20`) over plain HTTP (`internal/llm/gemini.go`):
`{model, input: [steps], system_instruction, tools, response_format, generation_config, store: false,
stream}` → `{status, model, steps[], usage}`. It is used **stateless** (`store: false`): each request
carries the whole conversation, and the model's own steps (thought signatures, function calls) are sent
back exactly as received, so Google does not keep the conversation. Chat streams (SSE `step.start` /
`step.delta` / `step.stop` / `interaction.completed`); one-shot calls (`Do` / `DoJSON` / `Complete`,
news impact, signal explanations, premarket outlook, news picks) do not. The official Go SDK
(`google.golang.org/genai` v1.80.0) also has an Interactions client, but it is not used (dependency removed).

| Env var | Default | Used for |
|---|---|---|
| `GEMINI_MODEL_FAST` | `gemini-3.5-flash-lite` | news impact + news picks (importance 1–3), headline matching, signal explanations, weekly summary |
| `GEMINI_MODEL_CHAT` | `gemini-3.5-flash-lite` | web + Telegram chat, reports, premarket outlook, news impact (importance 4–5). Another model is tried first and **falls back to the fast model** on 404 / 503 / free-tier "limit: 0" |
| `GEMINI_NO_FALLBACK` | empty | `1` = no fallback to the fast model |
| `GEMINI_WEB_SEARCH` | `news` | `news` = `web_search` function over Google News (free); `google` = Google Search grounding (paid keys only, billed per query) |
| `GEMINI_RPM` | `8` | requests per minute per model, per API process (sliding window) |
| `GEMINI_DAILY_CAP_NEWS` | `100` | `impact` + `news_match` calls per IST day |
| `GEMINI_DAILY_CAP_SIGNAL_EXPLAIN` | `50` | `signal_explain` calls per IST day |
| `GEMINI_BASE_URL` | Google | tests / proxies only |

Models (checked live on 2026-12-04 with a new free key): only **`gemini-3.5-flash-lite`** answered
(`gemini-flash-lite-latest` is an alias of it). `gemini-4-hydrogen`, `gemini-3.8-flash`,
`gemini-3.7-flash`, `gemini-3.6-flash`, `gemini-3.5-flash` and `gemini-3.1-flash-lite` answered 503
*"currently experiencing high demand"* on every try; `gemini-4-neon` answers 429 *"limit: 0 … on Free
Tier"*; `gemini-2.5-flash` / `-flash-lite` are *"no longer available to new users"*. When a bigger
model starts working for your key, set `GEMINI_MODEL_CHAT` to it — the fallback keeps chat alive if it
is busy. A model that is not served to the key gives the user *"The configured Gemini model is not
available for this API key — set GEMINI_MODEL_CHAT / GEMINI_MODEL_FAST …"* (not "overloaded").

- **Web search on Gemini.** Google Search grounding is "Not available" on the free tier for every
  model a new key can use (a grounded request answers 429 *"You exceeded your current quota"*). So the
  model gets a `web_search` *function*; running it fetches a Google News RSS search (India, English —
  the same feed the news job reads; no model call, no Gemini quota) and returns dated headlines with
  site and link; the chat model then answers, and those links are the sources (Google News article
  links, which redirect to the publisher). Same caps as Claude (3 per answer,
  `AGENT_WEB_SEARCH_DAILY_CAP` per user per day; each search writes an `ai_usage` row with
  `web_searches = 1`). `Do`/`DoJSON` with `WebSearch` use the same function (max 3 per call). With
  `GEMINI_WEB_SEARCH=google` (paid key) the built-in `{"type":"google_search"}` tool is used instead and
  sources come from its `url_citation` annotations. There is no `web_fetch` on Gemini.
- **Free-tier limits.** Google applies RPM / tokens-per-minute / requests-per-day limits per project
  and per model; the exact numbers are only on [aistudio.google.com/rate-limit](https://aistudio.google.com/rate-limit)
  and change often — set `GEMINI_RPM` and the daily caps from there. RPD resets at midnight Pacific
  (≈ 1:30 pm IST in winter). The app (`internal/llm/limit.go`):
  - waits for a rate-limit slot (bulk jobs give up after 20 s and retry next run);
  - retries 429 (`rate_limit_exceeded` / `too_many_requests`, honouring `Retry-After`) and 5xx up to
    3 attempts, then tells the user *"The free AI tier is rate-limited right now — please try again in
    a minute."*; 404 / `model_not_found` / "limit: 0" are not retried (model unavailable, see above);
  - on a per-day 429 (`quota_exceeded`) parks that model until midnight Pacific (*"Today's free AI quota is used up…"*);
  - caps the bulk jobs per IST day: `news_impact` sends code-only alerts once the cap is reached and
    records `skipped` ("Gemini free-tier daily AI budget used up"); `signal_explain` stops and records
    `skipped`, the rest is explained on the next run. Chat and reports are not capped by the app.
- **Cost.** `ai_usage` rows are still written (model id, tokens, purpose, `web_searches`) with
  `cost_estimate_usd = 0` — the free tier does not bill. Thinking tokens count as output tokens.
- **Structured output.** `DoJSON` with a schema (news impact, headline matching, …) sends
  `response_format: {type: "text", mime_type: "application/json", schema: …}` (the same
  `impact.Schema()`), then the same validation as Claude; without a schema only the mime type.
- **Usage.** `usage.total_input_tokens` (+ tool-use − cached) → tokens in; `total_output_tokens` +
  `total_thought_tokens` → tokens out.
- **Privacy — read this.** On Gemini's free tier Google may use your prompts and responses to improve
  its products (human reviewers may read them). Chat prompts here include your **portfolio**
  (holdings, values, P&L), starred stocks and risk level. If that is not acceptable, use Claude or a
  paid Gemini (Cloud Billing) key, where prompts are not used for training.

**Claude** works exactly as before (models, prices, fallback, server-side web search/fetch below).

## Models and cost — Claude (per million tokens)

| Use | Model | Input | Output | Notes |
|---|---|---|---|---|
| Chat, reports (+ web search/fetch) | `claude-sonnet-5-5` | $2.00 | $10.00 | cache read $0.10; beta endpoint with **server-side refusal fallback** (`fallbacks: "default"`, beta `server-side-fallback-2026-07-01`); effort `medium`; adaptive thinking (model default) |
| Signal explanations, other bulk work | `claude-haiku-5-5` | $0.10 | $0.50 | effort `low`; no server-side fallback exists for Haiku |
| Web search | server tool `web_search_20260209` | $10 / 1,000 searches | | |
| Web fetch | server tool `web_fetch_20260209` | tokens only | | |

Every call writes a row to `ai_usage` (`user_id` null = shared work; `purpose` = `chat` | `report` |
`signal_explain` | …; `tokens_in` includes cached tokens; `web_searches`, `web_fetches`,
`cost_estimate_usd`). `llm.Cost()` holds the price table. Rough budget: a chat answer with 3–6 tool
calls ≈ 15–40k input tokens (system + tools cached) + 500–1,500 output ≈ $0.03–0.10; a full report
≈ $0.10–0.30; explaining 50 signals with Haiku ≈ $0.01.

## Caps and limits

- Web search: `max_uses: 3` per answer; per-user daily cap (default 20) from `ai_usage.web_searches`
  for today (IST). At the cap the web tools are not offered and the system prompt says so.
- Web search `allowed_domains` (§11.6): nseindia.com, bseindia.com, economictimes.indiatimes.com,
  moneycontrol.com, business-standard.com, livemint.com, reuters.com, sebi.gov.in, rbi.org.in.
  `user_location`: approximate, IN / Maharashtra / Mumbai / Asia/Kolkata. Web fetch: same domains,
  `max_uses: 3`, `max_content_tokens: 20000`.
- Tool loop: max 12 model turns per answer; `pause_turn` is re-sent unchanged.
- Message ≤ 4,000 characters; history = last 20 messages of the session as plain text (tool traffic
  is not replayed, so old thinking blocks are never resent — append-only within a turn).
- Web chat runs inside the API's 120 s request timeout; reports run in the background (10 min).
- Search failures come back as `web_search_tool_result` errors (e.g. `max_uses_exceeded`); the tool
  chip shows "web search unavailable: …" and the model answers from the database.

## Tools (all scoped to the calling user)

| Tool | Reads | Notes |
|---|---|---|
| `search_instrument` | instrument, mf_scheme | trigram match |
| `get_quote` | quote_latest, instrument_stat | live quote if newer than the last close; 52-week range |
| `get_price_history` | `price_daily_adj` | adjusted closes; return, high/low, drawdown, monthly closes |
| `get_technicals` | technical_daily | DMA50/200, RSI14, vol ratio, support/resistance, trend |
| `get_fundamentals` | fundamental_annual / _quarterly | 5 years + 4 quarters, margins, ROE, ROCE, D/E, CFO/PAT, CAGR |
| `get_valuation` | valuation_daily | P/E, P/B, EV/EBITDA vs own 5y and sector medians, fair band, peers |
| `get_shareholding` | shareholding | 8 quarters (Phase 4 fills it) |
| `get_news` | news_item, news_company, filing, news_impact | target = symbol / `portfolio` / `starred` (user's own) |
| `get_signal` | signal_daily, signal_outcome | signal + reasons + per-stock and overall track record |
| `get_portfolio` | holding, … via `portfoliodb.BuildOverview` | user's holdings only |
| `get_portfolio_move` | holdings + quotes / price_daily_adj / mf_nav | per-holding contribution; past date supported |
| `get_mf` | mf_scheme, mf_nav, mf_holding | returns 1m / 1y / 3y / 5y (CAGR for ≥ 1y) |
| `get_metal_rates` | metal_rate | latest + 30-day change |
| `get_market_overview` | index_value, fii_dii_flow, instrument_stat, global_quote, market_holiday | |
| `run_screen` | signal/valuation/technical/fundamental tables | Nifty 500; Phase 6 owns the full screener |
| `star` / `unstar` | star (write) | caller's list only |
| `add_alert` | alert_rule (write) | `price_above`/`price_below` → kind `target_price` `{"price","direction"}` (critical); `price_move` → `{"pct"}`; `signal_change` → `{}`; `params.source = "agent"` |
| `web_search`, `web_fetch` | Anthropic server tools (Gemini: `web_search` function → Google News search; no `web_fetch`) | sources listed; finds mentioning a held/starred stock saved to `news_item` (source `web_search`) |

`get_exposure` (§18) is not implemented here — Phase 6 owns look-through exposure.

Tool errors (unknown symbol, bad input) go back to the model as `tool_result` with `is_error: true`.

## System prompt

`agent.SystemPrompt` (static, cached with `cache_control`) encodes §18: numbers only from tools,
a date on every number, say "no data", short by default, consider the user's portfolio and risk,
opinions with reasons + bear case + confidence, impact = direction/size/horizon/confidence,
`get_news` before `web_search` and list sources, signals are code rules, write tools only on request,
plus the "why is my portfolio up/down" recipe and the 11-section report template.
The model's impact `confidence` (low / medium / high) is only the base of PreBell's own 0–100
confidence score shown on alerts, picks and pre-market ideas (`impact.ConfidenceScore`; formula in
docs/telegram.md §8).
A second, uncached block adds today's IST date, the user's risk level and the channel (Telegram →
shorter replies).

## HTTP (all under `/api`, cookie auth)

| Method + path | Returns |
|---|---|
| `GET /review` | `{asOf, items[], trackRecord}` — starred + held, signal, buy zone, score, news, track |
| `GET /signals/{symbol}` | latest signal, technicals, valuation, 180-day history, track record |
| `GET /signals/{symbol}/history?days=365` | signal points |
| `GET /signals/track-record` | track record by signal (all stocks) |
| `GET /ai/status` | configured, models, searches today, cap |
| `POST /chat` `{sessionId?, message}` | SSE (`Accept: text/event-stream`) or JSON |
| `GET /chat/sessions`, `GET /chat/sessions/{id}`, `DELETE /chat/sessions/{id}` | sessions + messages |
| `POST /reports` `{symbol}` | 202 `{report}` (queued; 503 `ai_not_configured` without key) |
| `GET /reports`, `GET /reports/{id}` | list; one report with `contentMd` (poll while queued/running) |

SSE events: `session {sessionId}` → `delta {text}`* / `tool {id,name,label,status:start|done|error,summary}`* →
`sources {sources:[{url,title}]}` → `done {sessionId,messageId,text,sources,tools,usage}`; on failure `error {message}`.
`: ping` comments every 15 s keep proxies from closing the stream.

## Telegram

`chat.Default` is set in `agent`'s `init()` and forwards to the agent built at startup
(`agent.Setup`). Telegram replies: same agent, channel `telegram` (continues the user's last
Telegram session if active in the last 6 h), Markdown converted to Telegram HTML (`b`, `i`, `code`,
`pre`, `a`; tables flattened; sources appended). Phase 3 handles typing indicators and long-reply
splitting.

## Cron (Go dispatcher)

| Job | When (IST) | What |
|---|---|---|
| `signal_explain` | 20:45 and 21:30, trading days | Fast-tier 3-line explanation for the newest signals of starred/held stocks (≤ 200/run; Gemini: ≤ daily cap); skipped without key |
| `report_cleanup` | hourly | reports stuck queued/running > 20 min (restart) → failed |

Signals, technicals, valuation, scores and the track record are the Python `analytics_nightly` job
(~20:00 IST Mon–Fri, `.github/workflows/phase5-analytics.yml`); it also queues `signal_change`
alert_event rows and morning `brief_item` 'signals' sections.

## Tests

- `go test ./internal/llm/` — cost table, JSON decode, fallback only on Sonnet, usage logging; provider
  selection, Gemini Do/DoJSON/web search (news function loop and `google_search` grounding) against a
  fake Interactions API, SSE stream assembly, 429 retry / daily-quota parking, 404 / 503 / "limit: 0"
  → fast-model fallback and user messages, daily caps, rate-limit window.
  `GEMINI_LIVE=1 GEMINI_API_KEY=… go test -run TestGeminiLive -v ./internal/llm/` calls the real API
  (≈ 6 requests: JSON schema, JSON mode, web search, streamed function call round trip).
- `go test -run Gemini ./internal/agent/ ./internal/impact/` — the Gemini chat loop (streamed function
  calls, thought-signature replay, `web_search` function → news search, sources, usage rows, history)
  and the Gemini news-impact analyst, all against fake servers.
- `go test ./internal/agent/` — every tool's user scoping with two users, the tool loop against a fake
  Anthropic server (SSE stream, tool_use → tool_result, server web search + sources, usage, history
  replay, foreign session refused), daily search cap, not-configured path, `chat.Responder`, Telegram HTML.
  DB tests run inside a rolled-back transaction on the local Supabase and skip without it.
- `go test -run TestChatSSENotConfigured ./internal/modules/chat/` — SSE wire format without a key.
- Questions for manual evaluation: [agent-eval.md](agent-eval.md).
