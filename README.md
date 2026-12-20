<p align="center">
  <img src="web/public/brand/prebell-icon-256.png" alt="PreBell logo" width="96" height="96" />
</p>

<h1 align="center">PreBell</h1>

<p align="center"><b>ANALYZE • TRACK • INVEST</b></p>

<p align="center"><i>The best trade of the day starts before the bell.</i></p>

PreBell is a personal app for the Indian stock market. It brings your stocks, ETFs, mutual funds and
other assets from every broker into one place. It reads market news and exchange filings, uses AI to
explain what each item could mean for the companies you own, and scores how confident it is. It
works out valuation and technical signals for each stock, and it sends you alerts and daily briefs
on Telegram, so you know what matters before the market opens.

> **Not investment advice.** PreBell is a personal learning project. Its signals, scores and "What to
> do" lines are rule-based suggestions and AI summaries. They can be wrong. Do your own research.

---

## Screenshots

| Login (light) | Login (dark) |
|---|---|
| ![Login page, light theme](docs/screenshots/01-login-light.png) | ![Login page, dark theme](docs/screenshots/12-login-dark.png) |

| Dashboard: market overview | Portfolio |
|---|---|
| ![Dashboard](docs/screenshots/02-dashboard.png) | ![Portfolio overview](docs/screenshots/03-portfolio.png) |

| Stocks (holdings) | Mutual funds |
|---|---|
| ![Stocks](docs/screenshots/04-stocks.png) | ![Mutual funds](docs/screenshots/05-mutual-funds.png) |

| Analysis | Company page |
|---|---|
| ![Analysis](docs/screenshots/06-analysis.png) | ![Company page for RELIANCE](docs/screenshots/07-company.png) |

| News with AI impact | Alerts |
|---|---|
| ![News and filings](docs/screenshots/08-news.png) | ![Alerts](docs/screenshots/09-alerts.png) |

| Settings | Gold & silver |
|---|---|
| ![Settings](docs/screenshots/10-settings.png) | ![Gold and silver rates](docs/screenshots/11-gold-silver.png) |

| Portfolio (dark) | News (dark) | Mobile login |
|---|---|---|
| ![Portfolio, dark theme](docs/screenshots/13-portfolio-dark.png) | ![News, dark theme](docs/screenshots/14-news-dark.png) | ![Login page on a phone](docs/screenshots/15-login-mobile.png) |

The screenshots use a local test account with made-up holdings. They contain no real portfolio data.

---

## Features

### Portfolio
- **Portfolio overview:** current value, total P&L, day's change, XIRR, realised and unrealised
  gains, allocation by asset class and by holding, and a comparison with the NIFTY 50.
- **Stocks:** stocks, ETFs, SGBs and REITs across all your accounts, with per-holding detail pages.
- **Mutual funds:** folios, plans (Direct or Regular), NAV, TER, XIRR and weight for each fund.
  **Look-through** opens each fund's monthly portfolio, so you can see the stocks you really own.
- **Transactions** and an **activity log**.
- **Import:** broker holdings files (for example Zerodha CSV and Groww XLSX) and CAS PDF statements
  (NSDL, CDSL, CAMS, KFintech). You can also add a stock, fund or SIP by hand.
- **Accounts & brokers:** one place for every demat account and folio, plus an optional Angel One
  SmartAPI connection.
- **Privacy switch:** hide your amounts and quantities on every page (the eye button, or Shift+H).

### Analysis
- **Analysis:** real exposure after look-through, fund overlap, risk (volatility, beta, Sharpe, max
  drawdown), Regular vs Direct cost, SIPs, dividends, and warnings about stock and sector
  concentration.
- **Rebalance:** set target allocations by asset class and see what to add or trim.
- **Screener:** filter NSE stocks by valuation, quality and momentum.

### Markets & research
- **Dashboard:** indices, market status and holidays, top stories, pre-market outlook, gold and
  silver, global cues, and FII/DII flows.
- **Company pages:** price chart with 50-day and 200-day moving averages, financials, signals, news
  and corporate events.
- **News & filings:** RSS feeds, Google News and NSE/BSE announcements, matched to your companies.
  Each item gets an **AI impact** (direction, size and timing), a **confidence score (0–100)**, a
  **"What to do"** line and a **"Good time to buy?"** check.
- **News picks:** market-wide ideas from the news, and an **impact scorecard** that checks earlier
  predictions against what the stock actually did.
- **Weekly report** and **review list** (starred stocks with targets).
- **Gold & silver:** IBJA rates with history.
- **AI chat:** an agent that answers questions using the app's own data ("Why is my portfolio down
  today?"), with sources.
- **Reports:** "Should I invest in X?" research reports.
- **Market holidays.**

### Alerts and Telegram
- **Alert kinds:** price moves, portfolio moves, price targets, 52-week highs and lows, mutual fund
  NAV drops, news impact and signal changes.
- **Delivery rules:** quiet hours, a daily cap, mute for a while, and critical alerts that may break
  quiet hours. Alerts that are held back go into the next brief.
- **Briefs:** a morning brief (8:30 am), an evening wrap (4:00 pm) and a pre-market outlook on trading
  days.
- **Telegram bot:** link your account from Settings, then use commands such as `/portfolio`, `/mf`,
  `/quote INFY`, `/more INFY`, `/star INFY`, `/starred`, `/gold`, `/nifty`, `/market`, `/holidays`,
  `/brief`, `/premarket`, `/mute 2h`, `/unmute`, `/settings`, `/stop` and `/help`. Any other text goes
  to the AI agent.

### Signals and scores
- **PreBell score (0–100)** built from quality, growth and valuation.
- **Valuation:** P/E against the stock's own history and its sector, and a buy zone.
- **Technicals:** moving averages, 52-week range and trend.
- **Signals:** Buy / Hold / Avoid, with tracking of how past signals performed.

### Themes
- **Saffron** design in light and dark, or follow your device setting.

### Telegram message examples

Telegram messages use Telegram's HTML formatting. Two examples from the real message builders
(more in [docs/telegram.md](docs/telegram.md), section 8):

```
📰 <b>PINELABS · Regulatory action / penalty</b>
<i>You hold PINELABS · Google News · 4 Dec, 3:17 am</i>

<b>Pine Labs Discloses Income-Tax Assessment Order</b>

🔴 Impact: <b>Negative ▼ · Small (&lt;1%)</b> · Next session · Confidence Low
🎯 Confidence score: <b>51/100</b> ●●●○○
👉 <b>What to do:</b> 🟡 <b>HOLD</b> — the hit is small (&lt;1%), confidence 51/100 and signal Avoid; …
📊 <b>Stock check:</b> PreBell score 39/100 · Signal Avoid, buy zone ₹60.43–₹71.09 · ₹173.41 …
⏱️ <b>Good time to buy more?</b> 🔴 <b>Not now</b> — signal Avoid
<a href="https://news.google.com/rss/articles/sample">Read article</a>
<i>Not investment advice — PreBell's rule-based suggestion.</i>
```

```
🟢 <b>RELIANCE</b> ▲ +3.22% · ₹1,284.50
<i>Price alert · Live · crossed your ±3% alert</i>

💼 You hold 25 · ₹32,113 · Today 🟢 ▲ +₹1,003
📊 Prev close ₹1,244.40
```

---

## Architecture

```mermaid
flowchart LR
  subgraph Browser
    W["Web app<br/>Angular 20 · PrimeNG · Tailwind v4"]
  end
  TG["Telegram<br/>bot"]
  SCH["Scheduler<br/>POST /cron/tick every 5 min"]
  subgraph API["Go API (chi, pgx)"]
    A["REST API + cookie auth"]
    J["Tick jobs: quotes, news,<br/>alerts, briefs, evening chain"]
    AG["AI agent + news impact"]
  end
  PY["Python jobs (uv)<br/>bhavcopy, NAV, signals, imports"]
  DB[("Postgres<br/>local Supabase")]
  LLM["Gemini (free tier)<br/>or Claude"]
  SRC["NSE · BSE · AMFI · RSS ·<br/>Google News · IBJA · Yahoo ·<br/>Angel One"]

  W -- "HTTPS, HttpOnly cookie" --> A
  TG -- webhook --> A
  J -- "sendMessage" --> TG
  SCH --> J
  A --> DB
  J --> DB
  J -- "runs" --> PY
  PY --> DB
  AG --> LLM
  J --> SRC
  PY --> SRC
```

- The **web app** talks only to the Go API. The session is an HttpOnly cookie, so the browser never
  sees a token ([docs/auth.md](docs/auth.md)).
- The **Go API** serves the REST API and the Telegram webhook. One scheduler call, `/cron/tick`
  every 5 minutes, decides which jobs are due: live quotes in market hours, news every 15 minutes,
  alerts, briefs, and the evening chain.
- The **evening chain** starts at 19:30 IST on trading days. It runs the evening Python jobs
  (bhavcopy, NAV, signals and more) and then checks end-of-day alerts
  ([docs/data-sources.md](docs/data-sources.md)).
- **Python jobs** do the heavy data work: downloads, parsing, imports and analytics. They can also run
  on GitHub Actions schedules (`.github/workflows/`).
- **Postgres** runs in a local Supabase stack. The schema lives in `supabase/migrations/`.

## Tech stack

| Part | Technology |
|---|---|
| Web | Angular 20 (standalone components, signals), PrimeNG 20, Tailwind CSS v4, TypeScript 5.9 |
| API | Go 1.26, chi router, pgx v5, sqlc, go-jose (JWE) and golang-jwt, argon2id passwords |
| Jobs | Python 3.13, uv, httpx, casparser, pytest, ruff |
| Database | PostgreSQL (local Supabase via the Supabase CLI), Mailpit for local email |
| AI | Google Gemini (free tier by default) or Anthropic Claude |
| Messaging | Telegram Bot API (webhook) |

## Data sources

| Source | Used for |
|---|---|
| NSE bhavcopy and archives | End-of-day prices, 52-week stats, gainers and losers, indices, instrument list |
| NSE and BSE corporate announcements | Filings, corporate actions, board meetings, shareholding |
| AMFI | Daily mutual fund NAVs, scheme list, TER |
| mfapi.in | Mutual fund NAV history |
| AMC websites | Monthly fund portfolios for look-through |
| RSS feeds (Economic Times, Mint, Business Standard and others) | Market news |
| Google News | News for each company |
| IBJA | Gold and silver rates |
| Yahoo Finance | Price history backfill and global cues |
| Angel One SmartAPI (optional) | Live quotes during market hours |

Details, schedules and quirks are in [docs/data-sources.md](docs/data-sources.md).

---

## Getting started

### Prerequisites

- **Go 1.26** or newer (see `api/go.mod`)
- **Node.js 20.19** or newer, with npm (Angular 20)
- **Python 3.13** and **[uv](https://docs.astral.sh/uv/)**
- **Docker** (Docker Desktop on macOS), for the local Supabase stack
- The **Supabase CLI** runs through `npx`, so you don't need to install it
- Optional: **[cloudflared](https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/)**,
  to reach the Telegram webhook from your own machine
- Optional: `sqlc`, only if you change SQL queries

### 1. Clone and configure

```bash
git clone https://github.com/Nipuntank/PreBell.git
cd PreBell
cp api/.env.example api/.env
cp jobs/.env.example jobs/.env
```

Open `api/.env` and fill in at least the two auth keys. The API does not start without them:

```bash
openssl rand -hex 32   # use the output for SECRET_KEY
openssl rand -hex 32   # use the output for JWE_KEY
```

Everything else is optional. Features whose keys are missing switch themselves off (for example "AI
not configured yet").

### 2. Start the database

```bash
make db-up        # starts local Supabase: Postgres on :54322, Mailpit on :54324
```

The first start applies every migration in `supabase/migrations/`. `make db-status` shows the URLs,
and `make db-down` stops the stack.

> `make db-reset` drops the local database and applies the migrations again. It deletes all your local
> data.

### 3. Run the API and the web app

```bash
make api          # Go API on http://localhost:8080   (health check: /healthz)
make web          # Angular app on http://localhost:4200
```

### 4. Create your account

Sign-up is invite-only.

```bash
make invite EMAIL=you@example.com
```

Then open <http://localhost:4200/signup>. Locally, the sign-up code is sent to **Mailpit** at
<http://127.0.0.1:54324>.

### 5. Load market data (Python jobs)

```bash
make jobs                    # list the jobs
make job J=instrument_master # run one job (same as: cd jobs && uv run prebelljobs instrument_master)
make job J=bhavcopy
make job J=amfi_nav
```

Jobs include `instrument_master`, `bhavcopy`, `price_backfill`, `amfi_nav`, `ibja_rates`, `fii_dii`,
`index_history`, `global_quotes`, `market_holidays`, `corporate_actions`, `shareholding`,
`fundamentals`, `technicals`, `valuation`, `scores`, `signals`, `mf_portfolios`, `mf_ter` and more.

### 6. Scheduler

In production a scheduler calls `POST /cron/tick` every 5 minutes with the `X-Cron-Secret` header
(`CRON_SECRET`). Locally you can send one tick by hand:

```bash
make tick
```

To run ticks all the time, call it from a loop or from cron, for example every 5 minutes:

```bash
curl -s -X POST -H "X-Cron-Secret: $CRON_SECRET" http://localhost:8080/cron/tick
```

From 19:30 IST on trading days, ticks also start the **evening chain**, which loads end-of-day data.

### 7. Telegram (optional)

1. Create a bot with **@BotFather** and put `TELEGRAM_BOT_TOKEN`, `TELEGRAM_BOT_USERNAME` and
   `TELEGRAM_WEBHOOK_SECRET` (`openssl rand -hex 32`) in `api/.env`.
2. Telegram cannot reach `localhost`, so you need a public URL. `scripts/tunnel-watchdog.sh` runs a
   Cloudflare quick tunnel to the API, writes its URL to `PUBLIC_API_URL`, runs
   `make telegram-setup` and starts a new tunnel if the old one stops answering.
3. Or set `PUBLIC_API_URL` yourself and run `make telegram-setup`. It registers the bot commands and
   the webhook.
4. In the web app, go to **Settings → Connect Telegram**.

The full guide is [docs/telegram.md](docs/telegram.md).

### Environment variables (`api/.env`)

| Variable | Purpose |
|---|---|
| `APP_ENV`, `PORT`, `APP_TIMEZONE` | Environment name (`local` / `prod`), API port, time zone |
| `DATABASE_URL` | Postgres connection string |
| `CORS_ORIGINS` | Web origins allowed to call the API |
| `SECRET_KEY`, `JWE_KEY` | **Required.** Sign and encrypt the session token |
| `COOKIE_DOMAIN` | Cookie domain (required in prod) |
| `CRON_SECRET` | Shared secret for `POST /cron/tick` |
| `TOKEN_ENC_KEY` | Encrypts broker tokens at rest |
| `MAILPIT_URL`, `SMTP_HOST`, `SMTP_PORT`, `SMTP_USER`, `SMTP_PASS`, `SMTP_FROM` | Email for sign-up and password reset codes |
| `ANGEL_API_KEY`, `ANGEL_CLIENT_CODE`, `ANGEL_PIN`, `ANGEL_TOTP_SECRET`, `ANGEL_REDIRECT_URL` | Angel One SmartAPI live quotes (optional) |
| `TELEGRAM_BOT_TOKEN`, `TELEGRAM_BOT_USERNAME`, `TELEGRAM_WEBHOOK_SECRET` | Telegram bot |
| `TELEGRAM_ADMIN_CHAT_ID` | Your own chat, for job-failure messages |
| `PUBLIC_API_URL`, `APP_BASE_URL` | Public API URL (for the webhook) and web URL (for message buttons) |
| `AI_PROVIDER`, `GEMINI_API_KEY`, `ANTHROPIC_API_KEY` | AI provider and keys. With no key, AI features are off |
| `GEMINI_MODEL_FAST`, `GEMINI_MODEL_CHAT`, `GEMINI_WEB_SEARCH`, `GEMINI_RPM`, `GEMINI_DAILY_CAP_*` | Gemini tuning and daily caps |
| `AGENT_WEB_SEARCH_DAILY_CAP`, `NEWS_PICKS_DAILY_CAP` | Daily caps per user |

`jobs/.env` needs only `DATABASE_URL`. `RAW_DIR` and `ARCHIVE_DIR` are optional. See
`api/.env.example` and `jobs/.env.example` for the defaults.

---

## Tests

```bash
make test        # everything below
make test-api    # go vet + go test
make test-jobs   # ruff + pytest
make test-web    # Angular build + unit tests in headless Chrome
make build       # build the API and a production web bundle
```

## Project structure

```
PreBell/
├── api/                    Go API
│   ├── cmd/server/         API entry point
│   ├── cmd/telegram-setup/ registers bot commands and the webhook
│   └── internal/           auth, portfolio, news, impact, alerts, briefs, agent, llm,
│                           telegram, quotes, analysis, cron, db (sqlc) …
├── web/                    Angular 20 app
│   └── src/app/
│       ├── core/           auth, API client, theme, privacy
│       ├── features/       dashboard, portfolio, mutual-funds, analysis, market,
│       │                   news, alerts, chat, reports, settings …
│       ├── layout/         app shell and sidebar
│       └── shared/         shared components, charts, pipes
├── jobs/                   Python jobs (uv)
│   ├── src/prebelljobs/    adapters, pipelines, importers, analytics, maintenance
│   └── tests/
├── supabase/               local Supabase config and SQL migrations
├── docs/                   deeper documentation (and screenshots/)
├── scripts/                tunnel-watchdog.sh
├── samples/                synthetic broker files for import tests
├── .github/workflows/      scheduled data jobs
├── Makefile                local dev commands
└── PROJECT_SCOPE.md        full scope, plan and design notes
```

## Documentation

More detail is in [`docs/`](docs/):

- [docs/auth.md](docs/auth.md): sign-in, sessions and test accounts
- [docs/telegram.md](docs/telegram.md): bot setup, commands, alert rules, briefs and message style
- [docs/data-sources.md](docs/data-sources.md): every data source, schedule and quirk
- [docs/agent.md](docs/agent.md) and [docs/agent-eval.md](docs/agent-eval.md): the AI agent and how it is evaluated
- [docs/design-system.md](docs/design-system.md): the Saffron design system
- [docs/contracts.md](docs/contracts.md): contracts between modules
- [PROJECT_SCOPE.md](PROJECT_SCOPE.md): the full project scope

## Disclaimer

PreBell is a personal project for learning and tracking investments. It is **not investment advice**
and not a registered advisory service. Market data comes from public sources and may be late,
incomplete or wrong. Check important numbers with your broker or the exchange before you act.

## License

Not specified yet.
