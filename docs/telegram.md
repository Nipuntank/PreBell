# Telegram, alerts and briefs (Phase 3)

Telegram is PreBell's alert channel and a second way to talk to the agent. Everything runs in the
Go API: Telegram calls our webhook for incoming messages, and the 5-minute `/cron/tick` sends
alerts and briefs. There is no long-running bot process.

## 1. Set up the bot (once)

1. In Telegram, open **@BotFather** → `/newbot` → pick a name and a username (for example
   `MyPreBellBot`). Copy the **token**.
2. In BotFather: `/setjoingroups` → your bot → **Disable** (private chats only).
3. Put these in `api/.env` (local) or Secret Manager (prod):

| Variable | What | Without it |
|---|---|---|
| `TELEGRAM_BOT_TOKEN` | Token from BotFather | Nothing is sent. Alerts stay `queued` (moved to the brief after 24 h); `alert_sender`, `brief_*` record `skipped`; the webhook answers 503; Configuration says "not set up yet". |
| `TELEGRAM_BOT_USERNAME` | Bot username without `@` | No `t.me/...?start=` deep link; Configuration shows the `/start <code>` text to send by hand. |
| `TELEGRAM_WEBHOOK_SECRET` | Random string: `openssl rand -hex 32` | The webhook refuses every request (503), so commands and chat don't work. Sending still works. |
| `PUBLIC_API_URL` | Public https URL of the Go API (e.g. `https://api.example.com`) | `make telegram-setup` skips the webhook step. |
| `APP_BASE_URL` | Website URL for "Open on website" buttons (default `http://localhost:4200`) | Localhost/127.x URLs are dropped from buttons (Telegram rejects them). |
| `TELEGRAM_ADMIN_CHAT_ID` | Your own chat id (job-failure alerts) | The job-failure notifier is `skipped`. |
| `TELEGRAM_API_BASE` | Bot API base URL (tests point it at a fake server) | `https://api.telegram.org` |

4. Run `make telegram-setup`. It calls `getMe`, `setMyCommands` (the menu below) and, when
   `PUBLIC_API_URL` + `TELEGRAM_WEBHOOK_SECRET` are set, `setWebhook` →
   `<PUBLIC_API_URL>/telegram/webhook` with the secret. Without a token it prints `skipped` and exits 0.

Locally, Telegram cannot reach `localhost`. Use a tunnel (`cloudflared tunnel --url http://localhost:8080`)
and set `PUBLIC_API_URL` to the tunnel URL, or test with the fake Bot API (section 7).

## 2. Linking a user (multi-user)

1. Website → **Configuration → Connect Telegram** → `POST /api/telegram/link-code` returns a one-time code
   (16 chars, valid **10 minutes**, works **once**; asking again replaces the old code) and the deep link
   `https://t.me/<bot>?start=<code>`.
2. The user taps **Start**; Telegram sends `/start <code>` to the webhook. The code is consumed atomically,
   `profile.telegram_chat_id` is set (a chat linked to another account moves), default alert rules and
   the `notification_channel` row are created, and the bot answers "✅ Connected".
3. The bot answers only linked chats; any other chat gets "Not authorised". Group chats are refused.
4. `/stop` in the bot or **Disconnect** on the website (`DELETE /api/telegram/link`) unlinks.

## 3. Commands (`setMyCommands`)

| Command | Answer (data source) |
|---|---|
| `/portfolio` | Value, invested, P&L, today's change, XIRR, top movers (Phase 2 `BuildOverview`) |
| `/mf` | Funds with value, gain, NAV date (Phase 2 `LoadHoldings`) |
| `/quote INFY` | Live price if quoted today, else last close; 52-week range; buttons |
| `/more INFY` | Asks the agent for a full analysis |
| `/star INFY` · `/unstar INFY` · `/starred` | Review list (Phase 1 `star`) |
| `/gold` | IBJA gold 24K/22K + silver vs the previous day |
| `/nifty` · `/market` | Nifty 50 / Sensex / Bank Nifty; market status, global cues, next holiday |
| `/holidays` | Upcoming NSE holidays |
| `/brief` | Sends the morning brief before noon, the evening wrap after |
| `/premarket` | Today's pre-market outlook + your portfolio note (Phase 7, `market_outlook`); "not generated yet" / "AI not configured" otherwise |
| `/help` | The command list |
| `/mute 2h` · `/unmute` | Pause alerts (`30m`, `2h`, `1d`; max 7 days). Paused alerts go to the next brief. |
| `/settings` | Link to the website settings |
| `/stop` | Disconnect |
| any other text | `chat.Default.Reply` (Phase 5 agent); "typing…" while it works; long answers split at 4,096 characters; sources as short links under 📚 **Sources** (`bot.AgentText`). No agent → "AI agent is not configured yet". |

**Inline buttons** (callback data ≤ 64 bytes): `more:SYM` / `report:SYM` (Full analysis), `mute:SYM` (mute that symbol
for 1 day — an `alert_rule` of kind `mute`), `unstar:SYM` / `star:SYM` (the button is removed after
Unstar), plus URL buttons from `url:/path`, `url:https://…` or `open:SYM` (→ `/company/SYM`).

## 4. How alerts flow

```
producers (Go evaluators, Phase 4 news, Phase 5 signals, job-failure notifier)
   └─ INSERT alert_event (status queued, dedupe_key unique per user)    ← docs/contracts.md §1
/cron/tick → alert_sender (every tick)
   ├─ queued > 24 h ............................ digested (reason expired)
   ├─ no bot token ............................. leave queued, job 'skipped'
   └─ per due row (not_before / next_attempt_at ≤ now), critical first:
        routing[kind] = off ..................... muted (routing_off)
        symbol muted (Mute button) .............. muted (muted_symbol)
        severity digest / routing = brief ........ digested → next brief
        Telegram not linked / channel off ........ digested
        /mute active ............................. digested (muted)
        quiet hours (default 22:30–07:30) ........ stays queued, not_before = end of quiet hours
                                                   (critical goes through if "critical may break quiet hours")
        daily cap reached (default 20) ........... digested (critical is not capped)
        else → rate limiter (1 msg/s per chat, 25/s total) → sendMessage (HTML + buttons)
              ok → sent, sent_at, message_log
              error → retry after 1 min, 5 min; 3rd failure (or 400/403) → failed
```

Every send is written to `message_log` (alert / brief / reply / system), and every incoming update too
(`direction = 'in'`; the unique `update_id` is the webhook dedupe).

### Rules and defaults (§19)

Created lazily per user (first link, first settings read, or the first evaluator run that sees the user)
as `alert_rule` rows with `instrument_id`/`scheme_code` null. Edit them on the Settings page.

| Kind | Default | Severity | Evaluated |
|---|---|---|---|
| `price_move` (holding) | ±3% normal, ±5% critical, follow-up at ±10% | normal/critical | every tick in market hours (live quotes) + 19:30 (EOD) |
| `starred_move` (starred, not held) | ±5%, follow-up ±10% | normal | same |
| `target_price` | star target crossed today, or a per-stock rule (above/below; fires once, then switches off) | critical | same |
| `week52` | new 52-week high/low (bhavcopy stats) | digest | 19:30 |
| `portfolio_move` | ±2%, follow-up ±4% (only when a stock is priced today) | normal | market hours + 19:30 |
| `nav_drop` | NAV −2% vs previous NAV | normal | 23:55 + 06:30 |
| `metal_move` | gold / silver ±1.5% vs previous day (IBJA) | normal | 13:00 + 18:00 Mon–Fri |

Per-stock rules (Alerts page / `POST /api/alerts/rules`): `target_price {price, direction}` and
`price_move {normal[, critical]}` overriding the default for that stock.

**Dedupe keys** — one per instrument per threshold per day; a follow-up only when the move crosses the
next threshold (falling back never re-alerts a lower band; a jump straight to 7% sends one critical alert):

```
price_move:<date>:<instrument_id>:<level>      starred_move:<date>:<instrument_id>:<level>
target_price:<date>:<instrument_id>:r<rule_id>  target_price:<date>:<instrument_id>:star:<price>
week52:<date>:<instrument_id>:high|low          portfolio_move:<date>:<level>
nav_drop:<nav_date>:<scheme_code>               metal_move:<date>:<metal>:<level>
job_failure:<unix nanos>
```

## 5. Briefs

| Brief | When | Content |
|---|---|---|
| Morning | 8:30 IST, trading days | global cues (`global_quote`: GIFT Nifty when present, Dow, Nasdaq, crude, USD/INR, US 10Y), last Nifty/Sensex close, your stocks' ex-dates (`corporate_action`, next 3 days) and filings since yesterday 15:30 (`filing`), `brief_item` sections for today, digest alerts, gold/silver |
| Evening | 16:00 IST, trading days | Nifty/Sensex/Bank Nifty, portfolio value, day P&L, top movers, `brief_item` sections, digest alerts, gold/silver |

Each user's brief is claimed once per day in `message_log` (`dedupe_key = brief:<kind>:<date>`), so a
repeated tick sends nothing; digest alerts included get `briefed_at`. Users can switch either brief off
in Settings. `/brief` sends one on demand (no dedupe).

## 6. API (all under `/api`, cookie auth)

| Method + path | Body / answer |
|---|---|
| `GET /telegram/status` | `{configured, botUsername, webhook, linked, linkedAt}` |
| `POST /telegram/link-code` | `{code, expiresAt, deepLink|null, command, configured, botUsername}` |
| `DELETE /telegram/link` | `{ok, wasLinked}` |
| `GET /notifications/settings` | `{telegram, channel{enabled, quietFrom, quietTo, dailyCap, mutedUntil, criticalInQuiet, morningBrief, eveningBrief, routing}, thresholds{holdingNormalPct, holdingCriticalPct, starredPct, portfolioPct, navDropPct, metalPct}, enabled{<kind>: bool}, kinds[]}` |
| `PUT /notifications/settings` | any subset of `channel` / `thresholds` / `enabled`; `routing` values `instant | brief | off` |
| `POST /notifications/mute` | `{minutes}` (0 = resume) |
| `POST /notifications/test` | sends a test message; 409 when no token or not linked |
| `GET /alerts?limit=50` | recent `alert_event`s with status + reason |
| `GET /alerts/rules` | `{defaults, rules, mutes}` |
| `POST /alerts/rules` | `{symbol, kind: target_price|price_move|mute, price, direction, pct, critical, muteHours}` |
| `PATCH /alerts/rules/{id}` | `{active, price, direction, pct, critical, severity}` |
| `DELETE /alerts/rules/{id}` | per-stock rules only (defaults are switched off, not deleted) |

Public: `POST /telegram/webhook` (header `X-Telegram-Bot-Api-Secret-Token`).

## 7. Testing without a real bot

- Message style + confidence score: `go test ./internal/telegram ./internal/impact -run 'Tone|Rupees|Fit|Digest|FormatAlert|Confidence|SourceClass'`
  (tones, escaping, truncation, golden text per message kind, the score formula); read-only score inputs
  against the local DB: `PREBELL_PG_TEST=… go test -run TestScoreInputsPG -v ./internal/impact/`.
- Unit tests: `cd api && go test ./internal/telegram/... ./internal/alerts ./internal/briefs`
  (escaping, 4,096 split, keyboard, Bot API errors/429/403, webhook secret, quiet hours incl. 22:30–07:30,
  routing decisions, daily cap, threshold follow-ups, rate limiter).
- With Postgres (uses `dev-p3@example.com` and cleans up after itself):
  `PREBELL_PG_TEST=postgresql://postgres:postgres@127.0.0.1:54322/postgres go test -count=1 -run 'PG' -v ./internal/alerts/ ./internal/telegram/bot/`
  — link flow, code reuse/expiry, `update_id` dedupe, `/portfolio` with real portfolio numbers, free text →
  stub responder, a queued alert sent with buttons, Mute button, `/stop`, evaluators + engine routing.
  The engine runs in these tests with `alerts.Engine.Only = [dev-p3]` (and the evaluators with
  `Evaluator.Only`), so they never expire, send or change another user's queued alert_event rows;
  `TestEngineRoutingPG` asserts that a second user's queued alerts stay `queued`. Both tests skip when the
  test account already has a linked Telegram chat (they link a throw-away chat and unlink at the end).
- Whole server against a fake Bot API: run any HTTP server that answers `{"ok":true,"result":{...}}` and
  start the API with `TELEGRAM_BOT_TOKEN=TEST:TOKEN TELEGRAM_API_BASE=http://127.0.0.1:<port>
  TELEGRAM_WEBHOOK_SECRET=dev TELEGRAM_BOT_USERNAME=DevBot`, then POST updates to `/telegram/webhook`
  with the secret header and `make tick`.

## 8. Message style

Every message uses one visual language. Telegram HTML has no colours, so **emoji carry direction**,
always in the same place. Helpers: `internal/telegram/tone.go` (tones, rows, confidence, rupees),
`style.go` (structure), `news.go` (the news card, digest lines), `fit.go` (safe truncation / split).

Messages are `parse_mode=HTML` with link previews off. Every dynamic string goes through
`telegram.Escape` (`&`, `<`, `>`); AI text never reaches Telegram unescaped. Alerts are cut to one
message with `telegram.FitHTML` (4,096 UTF-16 units, cut at a line / word, never inside a tag or an
entity, open tags closed, "…" added) so their buttons stay attached; long replies and briefs are split
with `telegram.Split`, which closes tags still open at a cut and reopens them in the next part. If
Telegram still rejects the markup (400 "can't parse entities"), `SendLong` resends that part as plain
text (`StripTags`) — the alert is never lost. The admin job-failure fallback sender (`notify.Telegram`)
does the same.

### Tones

| Tone | Marker | Used for |
|---|---|---|
| up / positive | `🟢 ▲` | price up, positive impact, BUY / accumulate, 52-week high, mood positive |
| down / negative | `🔴 ▼` | price down, negative impact, AVOID / wait, 52-week low, NAV drop |
| neutral / mixed | `🟡 ◆` | a *word* that is not clearly up or down: neutral / mixed impact, WATCH, hold, flat mood, sector "watch" |
| no change | `⚪ ▬` | a *number* that rounds to 0.00% |

A directional line is a **row** (`telegram.Row`, `ChangeRow`, `ImpactRow`, `CallRow`): the dot first,
then the bold name, then the arrow next to the change, then ` · ` details —
`🟢 <b>RELIANCE</b> ▲ +3.22% · ₹1,284.50`, `🔴 <b>PINELABS</b> ▼ Negative · Medium (1–3%)`,
`🟡 <b>Metals</b> ◆ Watch`. Headlines, digest lines, index / mover / metal lines in briefs, pre-market
sectors and stocks, `/quote` and `/starred` all use it. Lines without a direction keep a `• ` bullet or an icon.

| Element | Rule | Helper |
|---|---|---|
| Directional line | row: dot · bold name · arrow + change · details | `Row`, `ChangeRow`, `ImpactRow`, `CallRow` |
| Inline move | `🟢 ▲ +1.24%` · `🔴 ▼ −0.85%` · `⚪ ▬ 0.00%` (real minus `−`) | `Move`, `MoveINR`, `MoveINRPct` |
| Call | `🟢 BUY` · `🟡 WATCH` · `🔴 AVOID` (bold word: `BadgeHTML`) | `Badge`, `BadgeHTML` |
| Confidence | `🎯 <b>Confidence 72/100</b> ●●●●○` + italic drivers line; list lines use `🎯 72/100` | `Confidence`, `ConfidenceTag`, `ScoreDots` |
| Title | emoji / row + bold, then one italic subtitle (kind · time / source) | `Title`, `Subtitle` |
| Sections | bold header with an emoji, blank line between sections | `Header`, `Section`, `Bullet`, `Blocks` |
| Numbers | `₹12,34,567` (Indian grouping), index levels `26,150.55`; AI / headline text gets `INR 73,30,76,811` → `₹73.31 cr`, `Rs 1407` → `₹1,407` | `INR`, `SignedINR`, `Num`, `Pct`, `SignedPct`, `Rupees` |
| Dates | `Fri, 4 Dec` · `6:35 pm` · `3 Dec, 6:35 pm` | `Day`, `Clock`, `When` |
| News card | the original layout + colour + score + advice: `📰 <b>SYM · Event</b>` / italic `You hold SYM · Google News · 4 Dec, 3:17 am` / bold headline / `🔴 Impact: <b>Negative ▼ · Medium (1–3%)</b> · Next session · Confidence Medium` / `🎯 Confidence score: <b>58/100</b> ●●●○○` / `👉 <b>What to do:</b> 🟡 <b>HOLD</b> — reason` / `📊 <b>Stock check:</b> …` / `⏱️ <b>Good time to buy?</b> 🔴 <b>Not now</b> — reason` / expandable quote (`<b>Why it matters for SYM:</b>` summary, reasons, priced in, watch, score drivers) / pick price / `Read article` link / italic disclaimer (🔔 for news picks, 📄 for a bare filing) | `NewsCard` |
| Footer | italic disclaimer last | `Footer` |
| Reserved icons | 🎯 confidence (and "hit your target") · 👉 what to do · 📊 stock check · ⏱️ good time to buy · ⚖️ priced in · 👀 watch · 💰 price at pick · 📍 buy zone · 🚨 critical / admin · 🔅 low confidence (only on a card without a What to do line) | — |

Inline keyboards are unchanged (`Keyboard`, two buttons per row).

### Confidence score

Every message that says news will move a stock or suggests one carries PreBell's **confidence score
0–100** — computed by code (`impact.ConfidenceScore`, `internal/impact/confidence.go`), not the AI's
word. The AI's low / medium / high is only the starting point:

| Input | Points | Data |
|---|---|---|
| Base: AI confidence | low **35** · medium **55** · high **75** (none: 50) | `news_impact.confidence` |
| Source | exchange filing **+10** · major outlet (Moneycontrol, ET, Business Standard, Mint, CNBC TV18, BusinessLine, Reuters, Bloomberg, …) **+4** · Google News item from a minor publisher **−4** · web search **−6** | `news_item.source` / `publisher`, `filing.exchange` |
| Corroboration | **+4** per other distinct source on the same story (same stock ±24 h, headline similarity > 0.3 or same event type; exchange filings count), max **+12** | `news_item` + `news_company`, `filing` |
| Contradiction | **−8** per other analysis of the stock (±24 h) with the opposite direction, max **−16** | `news_impact` |
| PreBell signal | agrees **+8** / disagrees **−8** (buy / accumulate = up, avoid = down, wait = down at half weight ±4, hold = 0) | latest live `signal_daily` |
| PreBell score (picks, ideas, signals) | `(total − 50) / 5` in the call's direction, max **±6** (signals **±12**) | latest `score_daily.total` |
| Track record | only with **≥ 10** checked calls: hit-rate shrunk toward 50% (`(hits + 10) / (n + 20)`), points `(shrunk − 0.5) × 60`, max **±12** | `impact_check` by event type; for signals `signal_outcome` (3-month return vs benchmark) |

Neutral / mixed calls take no direction-based points (signal, score). The total is clamped to **5–95**.
The why line is the base plus the three largest contributions, e.g.
`AI: medium · 3 more sources +12 · TipRanks (minor outlet) −4 · signal Wait agrees +4` → 55 + 12 − 4 + 4 = **67**.
A score under 40 adds `🔅 Low confidence: a heads-up, not a call.` — on cards without a What to do line
only; with one, the What to do reason says "confidence is low (N/100) — no action needed yet" instead.

| Where | Kind | Stored |
|---|---|---|
| News impact / filing (holders, starred) | `impact` | `news_impact.context.score` (`{value, why, parts}`), computed once by the impact processor (`impact.ImpactScore`) |
| News pick | `pick` | `news_impact.context.pick_score` of the pick's analysis |
| Pre-market stock ideas | `idea` (call → direction; the linked story's analysis for the AI word) | `market_outlook.content.stocks[].score` / `scoreWhy` |
| Signal change | `signal` (base 50) | not stored — computed when sent (`impact.SignalScore`) |

No new table or column: the scores live in existing JSON (`news_impact.context`, `market_outlook.content`).
The payload carries a plain line `Confidence: 67/100 — <why>` that the formatter renders; alerts queued
before scoring existed (and Python-made signal alerts) get it at send time from `alerts.ScoreEnricher`
(the stored row is not changed). The website shows the same number: impact chips and the impact page
(`conf. 67/100`, drivers on the page), and the news-picks list (drivers on hover).

### What to do · Stock check · Good time to buy?

Every news card (news impact, filing, news pick) ends its verdict block with three lines, decided by
code — no extra AI call — in **one** pure function, `impact.Advise` (`internal/impact/advice.go`), so
the action and the buy verdict can never contradict (table-driven tests cover every branch, plus a grid
test of ~15,000 input combinations for the invariants):

```
👉 <b>What to do:</b> 🟡 <b>HOLD</b> — the hit is small (&lt;1%), confidence 43/100 and signal Avoid; you're up 12% and PINELABS is 4% of your portfolio — no action needed yet; watch: …
📊 <b>Stock check:</b> PreBell score 39/100 (strong growth 79, weak quality 14) · Signal Avoid, buy zone ₹60.43–₹71.09 · ₹173.41 (32% below 52w high) · above 200-DMA · P/E 125 vs sector 18 → well above sector
⏱️ <b>Good time to buy more?</b> 🔴 <b>Not now</b> — signal Avoid
```

plus the italic footer `Not investment advice — PreBell's rule-based suggestion.` (news picks keep
their own disclaimer). Inputs: the AI analysis (direction, size), the confidence score above, the stock
snapshot below, and the recipient's relation — **held** (with P&L % on cost and weight in their valued
holdings, the same numbers as the portfolio page, `portfoliodb.LoadHoldings`), **starred**, or
**market** (a news pick to a non-watcher).

**Good time to buy?** (for a holder: "Good time to buy more?")

| Verdict | When |
|---|---|
| 🔴 **Not now** | signal **Avoid** · or negative news with confidence score **≥ 60** · or P/E very stretched (> 1.6× its 5y median, or > 2.5× the sector median when there is no 5y median) while the price is below the 200-DMA · always when What to do is REVIEW / REDUCE or AVOID FOR NOW |
| 🟢 **Yes, looks attractive** | PreBell score **≥ 60** and (signal **Buy / Accumulate** or price inside the buy zone) and P/E not stretched (≤ 1.25× 5y median, ≤ 1.5× sector, or unknown) and the news is not negative with a score ≥ 40 |
| 🟡 **Wait** | everything else (the default), reason starts "mixed:" and lists the facts |

**What to do** — "calm" means: no direction (neutral / mixed / not analysed), confidence score **< 40**
or not scored, or a **small (<1%)** move. Calm news always gets the calm option, "no action needed yet".

| Relation | Situation | Action |
|---|---|---|
| Held | calm | 🟡 **HOLD** |
| Held | negative: large & score ≥ 55, medium & score ≥ 70, or medium & score ≥ 50 & signal Avoid / Wait | 🔴 **REVIEW / REDUCE** |
| Held | positive: medium+ & score ≥ 70 & signal Buy / Accumulate & buy verdict Yes & weight < 10% | 🟢 **ADD ON DIPS** |
| Held | positive: large & score ≥ 55 & P&L ≥ +30% & buy verdict not Yes | 🟡 **BOOK PARTIAL PROFIT** |
| Held | anything else | 🟡 **HOLD** |
| Starred / pick | calm | 🟡 **WAIT & WATCH** |
| Starred / pick | negative: medium+ or signal Avoid / Wait | 🔴 **AVOID FOR NOW** |
| Starred / pick | positive: medium+ & score ≥ 65 & signal Buy / Accumulate & buy verdict Yes | 🟢 **CONSIDER BUYING** |
| Starred / pick | anything else | 🟡 **WAIT & WATCH** |

**EXIT** and **BUY MORE** are never offered: REVIEW / REDUCE and ADD ON DIPS are the strongest calls.
Unknown weight or P&L never unlocks ADD ON DIPS / BOOK PARTIAL PROFIT. A HOLD / WAIT reason ends with
the AI's "watch" text; a WAIT & WATCH next to a 🟢 Yes says "the stock itself looks attractive".

**News picks** use the same rule (relation "market"): `newspicks.PickAdvice` → the stored
`news_pick.suggestion`, the alert title (`News pick · SYM · BUY`), the digest line and the card's
What to do all come from it (buy → CONSIDER BUYING, watch → WAIT & WATCH, avoid → AVOID FOR NOW). The
AI-only `Suggestion` stays a ceiling: a buy needs AI confidence high **and** CONSIDER BUYING. The old
`📌 Pick:` line is gone (one call per card); the price is its own `💰 Price at pick` line.

**Stock check** (`impact.LoadSnapshots`, one query; parts with no data are skipped, nothing invented):
PreBell score and its strongest (≥ 60) / weakest (≤ 40) factor (`score_daily`) · signal and buy zone
(latest live `signal_daily`) · price (`quote_latest` when ≤ 1 day old, else the last close in
`instrument_stat`) vs 52-week high / low (`instrument_stat`) · above / below the 200-DMA
(`technical_daily`) · P/E vs its 5y median, else vs the sector median (`valuation_daily`).

**Where it is computed — per recipient.** The advice depends on each user's position, so it is never
stored on the shared `news_impact` row: the impact processor computes it per watcher when it inserts
their `alert_event` (`Processor.advise` → plain payload lines `What to do: HOLD — …`,
`Stock check: …`, `Good time to buy[ more]: Not now — …`) and puts the action on their overnight brief
item (`brief_item.content.action`). Alerts queued before this existed get the lines at send time from
`alerts.AdviceEnricher` (runs after `ScoreEnricher`; only if the user still holds or stars the stock).
List lines show the compact form `👉 HOLD` (`DigestLine`, brief news items). The website's impact chips
(news feed, company News tab) show the same action as a coloured `👉 HOLD` chip for stocks the user holds
or starred, reason and buy verdict on hover (`impactChip.advice`, computed per request with today's data).

**Where each message is built**

| Message | Builder |
|---|---|
| Price / starred move, target, 52-week | `alerts.MoveHTML`, `targetEvent`, `week52Event` → `payload.html` |
| Portfolio move · NAV drop · gold/silver | `alerts.PortfolioMoveHTML`, `NavHead` (`NavDrops`), `alerts.MetalHTML` → `payload.html` |
| News impact / filing (holders, starred) | `impact.BuildAlert` (plain title + lines) → `telegram.NewsCardFromLines` → `NewsCard.HTML` at send time |
| News pick | `newspicks.BuildAlert` → `telegram.NewsCard` → `payload.html` (`newspicks.RenderPick` re-renders a stored pick) |
| Signal change | `jobs/…/analytics/signals.py` (plain) → `telegram.FormatAlertKind` (`formatSignal`) |
| Dividend / drift / screener (`generic`) | plain title + lines → `formatGeneric` (💸 / ⚖️ / 🔎, bullets) |
| Job failure (admin) | `notify.FormatFailures` (plain) → `formatJobFailure`; the direct fallback `notify.Telegram.Send` uses the same layout |
| Pre-market outlook | `premarket.RenderTelegram` (alert `payload.html` and `/premarket`) |
| Morning brief · evening wrap | `briefs.Builder.Build`; digest lines `telegram.DigestLine`; brief items `sectionLine` (`PortfolioText` is shared with `/portfolio`) |
| Commands | `internal/telegram/bot/commands.go` (`/market` = `Bot.MarketText`) |

`alert_event.message` and `payload.title` / `payload.lines` stay **plain text** — the website's alert
list (`/alerts`) shows them with Angular text binding, and they feed the brief's digest line;
`payload.html`, when present, is what Telegram gets.

### Samples (rendered markup, from the real builders)

News impact (you hold the stock; also filings, and "On your review list"; the What to do / buy lines are per recipient):

```
📰 <b>PINELABS · Regulatory action / penalty</b>
<i>You hold PINELABS · Google News · 4 Dec, 3:17 am</i>

<b>Pine Labs Discloses Income-Tax Assessment Order</b>

🔴 Impact: <b>Negative ▼ · Small (&lt;1%)</b> · Next session · Confidence Low
🎯 Confidence score: <b>51/100</b> ●●●○○
👉 <b>What to do:</b> 🟡 <b>HOLD</b> — the hit is small (&lt;1%), confidence 51/100 and signal Avoid; you're up 12% and PINELABS is 4% of your portfolio — no action needed yet; watch: monitor company disclosures for management clarification or appeal status regarding the tax demand
📊 <b>Stock check:</b> PreBell score 39/100 (strong growth 79, weak quality 14) · Signal Avoid, buy zone ₹60.43–₹71.09 · ₹173.41 (32% below 52w high) · above 200-DMA · P/E 125 vs sector 18 → well above sector
⏱️ <b>Good time to buy more?</b> 🔴 <b>Not now</b> — signal Avoid
<blockquote expandable><b>Why it matters for PINELABS:</b> Pine Labs disclosed an income-tax assessment order resulting in a tax demand.
• Tax assessment order disclosed involving a significant demand.
⚖️ <b>Priced in:</b> Headline only news with limited financial quantification available in the immediate snapshot.
👀 <b>Watch:</b> Monitor company disclosures for management clarification or appeal status regarding the tax demand.
<i>Score drivers — AI: low · 4 more sources +12 · signal Avoid agrees +8 · TipRanks (minor outlet) −4</i></blockquote>
<a href="https://news.google.com/rss/articles/sample">Read article</a>
<i>Not investment advice — PreBell's rule-based suggestion.</i>
```

News pick (market-wide; the call is the What to do line):

```
🔔 <b>LT · Order win / contract</b>
<i>News pick · Market-wide pick · NSE · 4 Dec, 7:00 am</i>

<b>L&amp;T wins ₹5,000 cr order</b>

🟢 Impact: <b>Positive ▲ · Medium (1–3%)</b> · Today · Confidence High
🎯 Confidence score: <b>93/100</b> ●●●●●
👉 <b>What to do:</b> 🟢 <b>CONSIDER BUYING</b> — a medium (1–3%) boost, confidence 93/100 and signal Buy — you could consider buying
📊 <b>Stock check:</b> PreBell score 66/100 · Signal Buy, buy zone ₹3,400–₹3,600 · ₹3,501 · above 200-DMA
⏱️ <b>Good time to buy?</b> 🟢 <b>Yes, looks attractive</b> — PreBell score 66/100, signal Buy, price inside the buy zone and above the 200-DMA
<blockquote expandable><b>Why it matters for LT:</b> Order is 2% of backlog
• Backlog ₹4.9 lakh cr
<i>Score drivers — AI: high · NSE filing +10 · signal Buy agrees +8</i></blockquote>
💰 Price at pick <b>₹3,500.50</b>
<a href="https://example.com/a">Read article</a>
<i>Ideas to check, not advice. Signals are not yet validated.</i>
```

Price move (holding; starred is the same with ⭐ On your review list; critical says 🚨 Big move):

```
🟢 <b>RELIANCE</b> ▲ +3.22% · ₹1,284.50
<i>Price alert · Live · crossed your ±3% alert</i>

💼 You hold 25 · ₹32,113 · Today 🟢 ▲ +₹1,003
📊 Prev close ₹1,244.40
```

Portfolio move:

```
🔴 <b>Portfolio</b> ▼ −2.06% · −₹12,345 today
<i>Portfolio alert · crossed your ±2% alert</i>

💰 Value: <b>₹5,87,000</b>

📊 <b>Top movers</b>
🔴 <b>TCS</b> ▼ −3.20% · −₹4,000
🟢 <b>INFY</b> ▲ +1.10% · +₹850
```

Gold / silver move:

```
🟢 <b>Gold 24K</b> ▲ +1.61% · ₹1,28,450 per 10 g
<i>🪙 IBJA PM rate · Thu, 3 Dec</i>

📅 Previous: ₹1,26,420 on Wed, 2 Dec
```

Signal change (Phase 5 job; the score line is added at send time):

```
🟢 <b>HDFCBANK</b> ▲ Signal Hold → <b>Buy</b>
<i>Signal change</i>

🎯 <b>Confidence 59/100</b> ●●●○○
<i>rule-based signal · PreBell score 68/100 +7 · Buy signals (3m) right 53% (n=739) +2</i>

• Price back above the 200-day average
• Valuation below its 5-year median P/E

📍 Buy zone ₹860–₹880 (price ₹874.30)
⚠️ <b>Main risk:</b> Deposit growth slows
```

Pre-market outlook (alert `premarket` and `/premarket`):

```
🌅 <b>Pre-market outlook</b>
<i>Fri, 4 Dec · Before the 9:15 am open</i>

🟢 <b>Mood</b> ▲ Positive
GIFT Nifty is up and US markets closed higher; crude eased.

🌍 <b>Global cues</b>
🟢 <b>GIFT Nifty</b> ▲ +0.35%
🔴 <b>Dow</b> ▼ −0.21%
• USD/INR <b>84.12</b>

📈 <b>Nifty 50</b>
🟢 <b>Last close</b> ▲ +0.42% · 26,151
• Support 26,000 / 25,880
• Resistance 26,300

🔑 <b>Key drivers</b>
• FII buying for a third day
• Crude below $70

🏭 <b>Sectors to watch</b>
🟢 <b>IT</b> ▲ Positive — weak rupee
🟡 <b>Metals</b> ◆ Watch — China data due

📋 <b>Stocks to watch</b>
🟢 <b>TATAPOWER</b> ▲ <b>BUY</b> · 🎯 79/100 — SJVN storage contract
    <i>●●●●○ AI: high · signal Accumulate agrees +8 · Business Standard +4</i>
🔴 <b>PINELABS</b> ▼ <b>AVOID</b> · 🎯 58/100 — ₹73 cr tax demand
    <i>●●●○○ AI: medium · 3 more sources +12 · TipRanks (minor outlet) −4</i>

<i>Ideas to check, not advice. Signals are not yet validated.</i>
```

Evening wrap (the morning brief has the same shape: 🌍 Global cues, 📈 Last close, 📌 Your stocks, 📰 Overnight news):

```
🌆 <b>Evening wrap</b>
<i>Fri, 4 Dec · After the close</i>

📈 <b>Indices</b>
🟢 <b>Nifty 50</b> ▲ +0.42% · 26,150.55
🔴 <b>Sensex</b> ▼ −0.17% · 83,339.26

💼 <b>Your portfolio</b>
• Value: <b>₹12,34,567</b> · Invested ₹10,00,000
🟢 <b>Day P&amp;L</b> ▲ +₹2,345 (+0.19%)
🟢 <b>Total P&amp;L</b> ▲ +₹2,34,567 (+23.46%)

📊 <b>Top movers</b>
🟢 <b>INFY</b> ▲ +3.10% · +₹1,234

🔔 <b>Alerts for your brief</b>
🟢 <b>JPL</b> ▲ Jio Platforms-Accenture JV could unlock $12-18 billion valuation · <i>positive, medium (1–3%)</i> · 🎯 71/100
🔴 <b>ITC</b> ▼ New 52-week low
💸 Upcoming dividend: COALINDIA — COALINDIA goes ex-dividend on 8 Dec: ₹5.15/share

🪙 <b>Gold &amp; silver</b>
🔴 <b>Gold 24K</b> ▼ −0.92% · ₹1,28,450 per 10 g

<i>For information only, not investment advice.</i>
```

Job failure (admin):

```
🚨 <b>PreBell: 1 job failed</b>
<i>Admin notice · see job_run for details</i>

❌ <b>bhavcopy</b> · go · 3 Dec 18:05
<code>NSE archive timeout after 30s</code>
```
