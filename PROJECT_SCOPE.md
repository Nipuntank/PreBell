# PreBell — Personal Investing Agent & Web App

> Personal project for my own learning and investing. Not a commercial product, not investment advice to others.
>
> Version 2.5 — Last updated: 2026-12-01
>
> **v2.5:** auth is now our own — own email + password login in the Go API (argon2id), one `user_session` row per sign-in, an HttpOnly `access_token` cookie holding a JWE-encrypted HS256 JWT (12 h token, renewed inline; 24 h session; 4 h inactivity). Supabase Auth, email OTP, JWKS and Bearer tokens are gone; Supabase is now just Postgres + Storage. See `docs/auth.md`.
>
> **v2.4:** data storage plan — Supabase PostgreSQL + Supabase Storage + Cloudflare R2, size budget, retention/archiving, backups, growth path ([§17](#17-data-storage-and-database-design)).
>
> **v2.3:** news pipeline explained step by step ([§11.0](#110-how-news-is-found--no-separate-agent-needed)) + **on-demand AI web search** in chat ([§11.6](#116-on-demand-ai-web-search-in-chat)).
>
> **v2.2:** stack is now **Angular (UI) + Go (API, bot, alerts, agent) on Google Cloud Run + Python (daily data/analytics on GitHub Actions)**, all on Supabase Postgres. Replaces Next.js/Vercel and Cloudflare Workers.
>
> **v2.1:** **Telegram is the main notification + chat channel (free)**; Discord = optional one-way feed; WhatsApp = optional paid add-on. Data stack confirmed — see [§9.0](#90-confirmed-stack).
>
> **v2:** user login (each user sees only their own portfolio) · two ways to add a portfolio (import or manual entry) · AI news-impact analysis ("does this affect my stock today/tomorrow?") · starred review list with Buy / Hold / Avoid suggestions · legal check · full API + pricing list.

---

## Table of contents

1. [What this project is](#1-what-this-project-is)
2. [Goals and non-goals](#2-goals-and-non-goals)
3. [User journey](#3-user-journey)
4. [Architecture](#4-architecture)
5. [Tech stack](#5-tech-stack)
6. [Hosting — serverless, no 24-hour server](#6-hosting--serverless-no-24-hour-server)
7. [Adding a portfolio — import or manual](#7-adding-a-portfolio--import-or-manual)
8. [Legal check](#8-legal-check)
9. [APIs and pricing](#9-apis-and-pricing)
10. [Telegram notifications](#10-telegram-notifications)
11. [News impact analysis](#11-news-impact-analysis)
12. [Starred review list and suggestions](#12-starred-review-list-and-suggestions)
13. [Features — core modules](#13-features--core-modules)
14. [Features — add later](#14-features--add-later)
15. [Phases — detailed build plan](#15-phases--detailed-build-plan)
16. [Job schedule (cron)](#16-job-schedule-cron)
17. [Data storage and database design](#17-data-storage-and-database-design)
18. [AI agent design](#18-ai-agent-design)
19. [Alert engine design](#19-alert-engine-design)
20. [Scoring model](#20-scoring-model)
21. [Project folder structure](#21-project-folder-structure)
22. [Security and privacy](#22-security-and-privacy)
23. [Running cost](#23-running-cost)
24. [Risks and how we handle them](#24-risks-and-how-we-handle-them)
25. [Working rules for this project](#25-working-rules-for-this-project)
26. [Progress tracker](#26-progress-tracker)

---

## 1. What this project is

A website + AI agent where a user **logs in** and:

1. **Adds their portfolio** in one of two ways:
   - **Import** — connect a broker, upload a broker CSV, or upload a CAS statement.
   - **Manual entry** — type the stock, quantity, average/buy price (and buy date). The app calculates everything else automatically.
2. **Sees all holdings** — stocks, ETFs, **mutual funds (every fund listed with units, current value, gain)**, gold and other assets.
3. **Gets portfolio analysis** — invested vs current value, P&L, XIRR, allocation, real exposure inside mutual funds, risk, health of each holding.
4. **Gets Telegram messages** when anything important happens to their holdings — news, exchange filings, big price moves, NAV drops, gold moves — **with an AI analysis of how it may affect the stock today or tomorrow**.
5. **Keeps a starred review list** of stocks to watch and gets a **Buy / Accumulate / Hold / Wait / Avoid** suggestion for each, based on news, price patterns, valuation and fundamentals.
6. **Sees the market** — Nifty, Sensex, sectors, gold, silver, FII/DII, global cues, market holidays.
7. **Chats with an agent** that answers using real, live data ("Is Tata Motors good to buy now?", "Why is my portfolio down today?").

Three parts, one database:

| Part | Job |
|---|---|
| **Website** | Login (email + password, invite-only), dashboard, portfolio, import/entry, starred list, company pages, news, chat, settings |
| **Agent** | Chat + reports + news-impact analysis using data tools |
| **Watcher** | Scheduled jobs that fetch data, check rules, analyse news and send Telegram alerts |

---

## 2. Goals and non-goals

### Goals
- One place for the whole investment picture, per user.
- Two easy ways to add a portfolio: import or manual.
- Know about important events **as they happen**, on Telegram, with "what does this mean for my stock" analysis.
- Clear Buy / Hold / Avoid suggestions on starred stocks — **always with reasons and numbers**.
- Learn investing and full-stack + AI engineering while building.
- Run at near **₹0 infrastructure cost** (only a small AI usage cost — Telegram is free).

### Non-goals
- Not a trading bot — **no automatic buying or selling**. Broker access is read-only.
- Not a guaranteed price predictor. Impact analysis and suggestions are **estimates with a confidence level**, and the app tracks how often they were right.
- Not a public/commercial product. Users = me + maybe family/close friends (see [Legal check](#8-legal-check) before adding anyone else).
- No tick-by-tick data. 5-minute checks during market hours are enough.

---

## 3. User journey

```
Sign up (invite → emailed code → set password) / Log in (email + password)
        │
        ▼
Onboarding:  Connect Telegram (one tap) → risk level → alert preferences
        │
        ▼
Add portfolio ──► [Import]  Connect broker  |  Upload broker CSV  |  Upload CAS PDF
              └─► [Manual]  Stock / ETF / MF / gold → qty + avg price (+ buy date)
        │
        ▼
Portfolio page: holdings, MF list, P&L, XIRR, allocation  (auto-calculated)
        │
        ▼
Star stocks to watch → Review list with daily Buy/Hold/Avoid signal
        │
        ▼
24h watcher → news / filings / price moves → AI impact analysis → Telegram message
        │
        ▼
Reply on Telegram or chat on website → agent answers with live data
```

---

## 4. Architecture

```
                         ┌──────────────────────────────────────────────┐
                         │ DATA SOURCES                                 │
                         │ Angel One SmartAPI · NSE bhavcopy · NSE/BSE  │
                         │ announcements · AMFI · IBJA · MCX · RSS ·    │
                         │ Upstox holidays · yfinance                   │
                         └───────┬──────────────────────────┬───────────┘
                                 │ live / frequent          │ daily / batch
                                 ▼                          ▼
┌─────────────────────┐   ┌──────────────────────────┐   ┌──────────────────────────┐
│ ANGULAR WEB APP     │   │ GO SERVICE               │   │ PYTHON JOBS              │
│ Cloudflare Pages    │   │ Google Cloud Run         │   │ GitHub Actions (cron)    │
│                     │   │                          │   │                          │
│ login (Go /auth/*)  │──►│ REST API  /api/*         │   │ bhavcopy · AMFI NAV      │
│ dashboard           │JWE│ agent chat (SSE stream)  │   │ IBJA gold/silver · FII   │
│ portfolio + import  │   │ Telegram webhook + bot   │   │ CAS + broker CSV import  │
│ starred · news      │◄──│ /cron/tick dispatcher:   │   │ fundamentals · technicals│
│ chat · analysis     │SSE│  • quotes every 5 min    │   │ XIRR · risk · scores     │
│ settings            │   │  • news/filings 15 min   │   │ signals · impact check   │
└─────────────────────┘   │  • impact analysis       │   │ weekly report            │
                          │  • alert engine, briefs  │   └────────────┬─────────────┘
 ┌──────────────────┐     └───┬──────────┬───────────┘                │
 │ Cloud Scheduler  │─tick───►│          │                            │
 │ every 5 min      │         │          │                            │
 └──────────────────┘         ▼          ▼                            ▼
              ┌──────────────────┐  ┌───────────────────────────────────────┐
              │ Claude API       │  │ SUPABASE                              │
              │ agent + tools,   │  │ PostgreSQL · Storage (CAS/CSV)        │
              │ impact analysis  │  └───────────────────────────────────────┘
              └──────────────────┘
                     ▲
┌────────────────────┴───┐
│ TELEGRAM (users)       │ ◄── alerts, briefs, chat replies ── Go service
│ messages / buttons ────┼──► webhook ──► Go service
└────────────────────────┘
```

`JWE` on the web → Go arrow = the HttpOnly `access_token` cookie (an encrypted, signed session token; see `docs/auth.md`).

### Who does what

| Component | Language | Runs on | Responsibilities |
|---|---|---|---|
| **Web app** | Angular (TypeScript) | Cloudflare Pages (static) | All screens; login/sign-up/reset forms that post to the Go API's `/auth/*`; every API call sends the HttpOnly `access_token` cookie (`withCredentials`) — the browser never sees a token; streams agent replies |
| **Go service** | Go | Google Cloud Run (scales to zero) | REST API, **auth** (sign-in, sessions, cookie, renewal — `docs/auth.md`), portfolio CRUD + manual entry auto-calc, import uploads, Telegram bot, live quotes (Angel One), RSS + NSE/BSE announcements, impact analysis, alert engine, briefs, AI agent |
| **Python jobs** | Python | GitHub Actions | Heavy daily batch: bhavcopy, AMFI, IBJA, FII/DII, holidays, CAS/CSV parsing, fundamentals, technicals, XIRR, risk, scores, signals, impact accuracy, weekly report |
| **Database** | SQL | Supabase | Single source of truth; Go and Python both read/write it |

### Key ideas
- **Nothing runs 24 hours.** Cloud Run starts the Go service only when a request arrives (web call, Telegram message, scheduler tick) and scales back to zero.
- **One scheduler tick** (`/cron/tick` every 5 min) drives all frequent Go jobs; the Go dispatcher decides what is due (quotes in market hours, news every 15 min, briefs at 8:30/4:00).
- **Go = live and interactive; Python = heavy and daily.** They never call each other — they share the database.
- **Imports:** Angular uploads the file → Go saves it to Supabase Storage and creates an `import_job` → Go triggers the Python import workflow (GitHub `workflow_dispatch`) → Python parses and writes a **preview** → user confirms in the web app → Go commits it.

### Shared vs per-user data
- **Shared:** market data (prices, NAVs, news, filings, fundamentals, scores, signals, impact analyses).
- **Per user:** portfolio, starred list, alert settings, Telegram link, chats.
- Go checks the session cookie on every request (decrypt JWE → verify HS256 → one query joining `app_user` + `user_session`) and **every per-user query filters by `user_id`** (sqlc queries take `user_id` as a required parameter). The browser never talks to Supabase: RLS is enabled with **no policies** on every public table (and `anon`/`authenticated` have no grants), so only the server role can read or write.
- News impact is analysed **once per news item per company** and sent to every user who holds or starred it, so AI cost doesn't grow with users.

---

## 5. Tech stack

### 5.1 Overview

| Layer | Choice | Why |
|---|---|---|
| **UI** | **Angular 19+** (standalone components, signals) | I know Angular well; app is behind login so no SSR needed |
| **Backend (live)** | **Go 1.23+** | Fast, tiny memory, quick cold starts, great for many concurrent fetches and webhooks |
| **Batch + analytics** | **Python 3.12** | Best finance/data libraries (`casparser`, pandas, `pandas-ta`, `vectorbt`) — no Go equivalent |
| **Database + files** | **Supabase** (PostgreSQL, Storage — not Auth) + **Cloudflare R2** (raw files, archive, backups) | Free tiers; PostgreSQL is open source — see [§17](#17-data-storage-and-database-design) |
| **AI** | **Claude API** — Haiku (`claude-haiku-5-5`) for news tagging/summaries/first-pass impact; Sonnet (`claude-sonnet-5-5`) for high-importance impact, reports, chat | Cheap bulk work + strong reasoning where it matters |
| **Messaging** | **Telegram Bot API** (webhook) · optional Discord webhooks / WhatsApp later | Free, two-way chat |
| **Market data** | **Angel One SmartAPI** (live + MCX) + sources in [§9.0](#90-confirmed-stack) | Free, TOTP auto-login |
| **Code + CI/CD** | GitHub (private repo) + GitHub Actions | Free |

### 5.2 Angular (web app)

| Need | Library |
|---|---|
| UI components (tables, forms, dialogs, file upload) | **PrimeNG** (or Angular Material) |
| Layout / styling | Tailwind CSS |
| Price charts | TradingView `lightweight-charts` |
| Allocation / P&L / scorecard charts | `ngx-echarts` (Apache ECharts) |
| Login | Own forms → Go `/auth/*` (email + password; invite-only sign-up and password reset by emailed 6-digit code). `AuthService` boots with `GET /auth/authenticate`; user kept in memory only |
| API calls | Angular `HttpClient` + interceptor: `withCredentials: true`; 401 → clear user, `/auth/logout`, go to `/login`; 503 → message, never a logout |
| Agent chat streaming | `fetch(..., { credentials: 'include' })` + `ReadableStream` over SSE (the session cookie rides along) |
| State | Angular signals (+ simple services; no NgRx needed) |
| Install on phone (later) | `@angular/pwa` |

### 5.3 Go (service)

| Need | Library |
|---|---|
| HTTP router + middleware | `go-chi/chi` |
| Database | `jackc/pgx` + **`sqlc`** (type-safe queries from SQL) |
| Migrations | `pressly/goose` (or Supabase CLI) |
| Auth | Own: `golang-jwt/jwt/v5` (HS256, `SECRET_KEY`) inside `go-jose/v4` JWE (`dir` + A256GCM, `JWE_KEY`); argon2id (`x/crypto/argon2`); `user_session` table; mail via Mailpit locally / SMTP in prod |
| Telegram | `go-telegram/bot` |
| AI agent + tools | `anthropics/anthropic-sdk-go` (official) |
| Angel One | `angel-one/smartapigo` (official) + `pquerna/otp` for TOTP |
| RSS | `mmcdole/gofeed` |
| HTTP client w/ retries | `hashicorp/go-retryablehttp` |
| Trigger Python workflows | GitHub REST API (`workflow_dispatch`) |
| Config | env vars (`caarlos0/env`) |
| Logging | `log/slog` (JSON → Cloud Logging) |
| Tests | standard `testing` + `testcontainers-go` (Postgres) |

### 5.4 Python (jobs)

| Need | Library |
|---|---|
| Data frames | pandas / polars |
| CAS PDF import | `casparser` |
| Indicators | `pandas-ta` |
| XIRR | `pyxirr` |
| Backtesting (later) | `vectorbt` |
| History backfill / global | `yfinance` |
| DB | `psycopg` 3 |
| Packaging | `uv` |

---

## 6. Hosting — serverless, no 24-hour server

| Part | Service | Free limit (approx.) | Our usage |
|---|---|---|---|
| Angular web app | **Cloudflare Pages** | Unlimited static requests, 500 builds/month | A few users |
| Go service | **Google Cloud Run** | ~2M requests/month + generous CPU/memory seconds | ~10k–20k requests/month |
| Scheduler | **Google Cloud Scheduler** | 3 jobs free per billing account | **1 job** (`/cron/tick` every 5 min) |
| Container images | Google Artifact Registry | ~0.5 GB free | One small Go image (~20 MB) |
| Long agent replies on Telegram (optional) | Google Cloud Tasks | ~1M operations/month free | Small |
| Daily Python jobs | GitHub Actions | 2,000 min/month (private repo) | ~150–250 min/month |
| Database + auth + files | Supabase | 500 MB DB, 1 GB storage | ~200–300 MB with retention rules ([§17.3](#173-size-budget-and-retention-stay-under-500-mb)) |
| Raw files, archive, backups | Cloudflare R2 | 10 GB storage, no egress fees | < 2 GB |

> Google Cloud needs a billing account (card) even on the free tier. Set a **budget alert at ₹100** so nothing surprises you. Check current free-tier amounts and region rules when setting up; pick a region close to India (e.g. `asia-south1` Mumbai) unless free-tier rules favour another.

### Things to remember
- **Cron times:** GitHub Actions cron is **UTC** (IST = UTC + 5:30). The Go dispatcher works in **IST** internally (`Asia/Kolkata`).
- **GitHub Actions cron can run a few minutes late** — fine for daily jobs; minute-sensitive work is in Go.
- **Cloud Run CPU after response:** with request-based billing, CPU is throttled once the response is sent — so **do the work inside the request** (tick, webhook) and return when done. For long agent replies on Telegram, enqueue to Cloud Tasks and reply from that request.
- **Telegram webhook retries** if it doesn't get a 2xx in time → dedupe on `update_id`.
- **Supabase pauses** a free project after ~1 week of no activity — daily jobs keep it active. Free plan has no downloadable backups — we run our own ([§17.5](#175-backups)).
- **Cold starts:** Go starts in well under a second — fine for webhooks and the website.
- **Fallback:** the same Go container runs on Oracle Cloud Always Free or a ₹400–600/month VPS (Docker Compose) with an internal scheduler instead of Cloud Scheduler — and could then keep Angel One's live WebSocket open.

### Deployment
| Part | How |
|---|---|
| Angular | Push to `main` → Cloudflare Pages builds `web/` automatically |
| Go | GitHub Action: build container → push to Artifact Registry → `gcloud run deploy` (Workload Identity Federation, no JSON keys) |
| Python | Workflows in `.github/workflows/` run on schedule or `workflow_dispatch` |
| DB | Migrations in `db/migrations/` applied by a GitHub Action (goose / Supabase CLI) |

---

## 7. Adding a portfolio — import or manual

### 7.1 Option A — Import

| Method | Covers | How it works | Effort for user | Phase |
|---|---|---|---|---|
| **CAS PDF upload** (NSDL/CDSL for demat; CAMS + KFintech for MFs) | **All** stocks, ETFs and MFs across every broker/AMC | User downloads CAS (free, emailed monthly or on request) → uploads → `casparser` reads it (PDF password = PAN-based, entered once, not stored) | Low, once a month | P2 |
| **Broker CSV / Excel upload** | Stocks + ETFs at that broker (some brokers also MFs) | User exports holdings from broker (e.g. Zerodha Console, Groww, Upstox, Angel) → uploads → parser per broker format | Low | P2 |
| **Connect broker (official API)** | Stocks + ETFs at that broker | User clicks "Connect" → logs in **on the broker's own page** → approves → we get a read-only token → holdings sync | One click; some brokers need re-login daily | P2 |
| MF-only: CAMS/KFintech CAS | All MF folios | Same as CAS PDF | Low | P2 |

**Broker connectors (start with one, add more later):**

| Broker | Official API | Holdings API | Token life | Notes |
|---|---|---|---|---|
| Angel One | SmartAPI | Yes | Can auto-login with TOTP | Free; easiest |
| Upstox | Upstox API v2 | Yes | Daily login | Free |
| Zerodha | Kite Connect | Yes | Daily login | Personal plan free (no market data); check terms for using one app with other users' accounts |
| Fyers, Dhan, ICICI (Breeze), 5paisa | Yes | Yes | Mostly daily | Add on demand |
| Groww | Groww trade API (paid subscription) | Check | — | Otherwise use **CSV export or CAS** |

> **Rule:** never ask for or store a broker **password**. Users only ever log in on the broker's own page (OAuth) or upload files they downloaded themselves.

### 7.2 Option B — Manual entry

Two modes on the same form:

| Mode | User enters | App calculates |
|---|---|---|
| **Quick** | Stock/ETF (search box), **quantity**, **average price** | Invested amount, current value, P&L ₹ and %, day change, weight in portfolio, sector, market cap bucket |
| **Detailed** (per trade) | Stock, **buy/sell**, **date**, quantity, price, charges (optional) | Everything above **+ XIRR**, holding period, short/long-term tax status per lot (FIFO), realised vs unrealised P&L |

**Mutual funds — manual:**
| Mode | User enters | App calculates |
|---|---|---|
| Quick | Fund (search AMFI list), **units**, **average NAV** *or* **amount invested** | Current value from latest NAV, gain, returns, category, expense ratio, Direct/Regular |
| SIP | Fund, SIP amount, SIP date, start date | Units bought each month from historical NAVs → full transaction list + XIRR |
| Detailed | Each purchase/redemption with date, amount, NAV | XIRR, tax status per lot |

**Other assets (manual):** physical gold (grams + purity → valued at today's IBJA rate), SGB, FD, PPF, EPF, NPS, property, cash.

**Auto-calculation rules**
- Average cost = weighted average of buys (FIFO used for tax lots).
- Current price: live quote in market hours, else last close; MF = latest AMFI NAV.
- Quick-mode holdings show absolute return only; a hint says "add buy dates to see XIRR".
- Splits/bonus automatically adjust quantity and average price.
- Imports and manual entries can be mixed; duplicates detected by ISIN + account.

### 7.3 Mutual fund holding view
For each fund: name, AMC, category, plan (Direct/Regular), units, avg NAV, current NAV (date), invested, current value, gain ₹/%, XIRR, expense ratio, **top holdings of the fund** and how much of each stock you indirectly own.

---

## 8. Legal check

> Not legal advice — a practical summary for a personal project in India. Re-check if the project ever becomes public or paid.

### 8.1 Importing portfolios

| Method | Legal / allowed? | Why |
|---|---|---|
| **CAS PDF upload** | ✅ Yes | It's the user's own statement, downloaded by the user |
| **Broker CSV/Excel export upload** | ✅ Yes | User's own data, exported by the user |
| **Official broker API** with the user's own login/consent | ✅ Yes | Designed for this; follow each broker's API terms (some limit personal-plan apps to the developer's own account) |
| **Manual entry** | ✅ Yes | — |
| **Scraping the broker's website** with the user's username/password | ❌ Avoid | Breaks the broker's terms of use (account/API can be blocked), breaks with 2FA, and storing other people's broker passwords is a serious security risk |
| **Account Aggregator** (RBI/SEBI framework) | ⛔ Not available to us | Only regulated entities (banks, SEBI-registered firms, etc.) can be "FIUs" that receive data |

### 8.2 Market data
- **NSE/BSE website scraping:** their terms restrict automated access. Use **official downloadable files** (bhavcopy, holiday list) gently, and **broker APIs** for live prices.
- **Broker API data is licensed for personal use.** Showing live prices to *other* people can need an exchange data licence (that's why paid vendors exist). For me + family it's fine; for a public app, switch to a licensed data vendor.

### 8.3 Suggestions / recommendations
- **For myself:** no registration needed.
- **For other users:** giving Buy/Sell recommendations to others — especially for money — falls under **SEBI (Research Analyst) Regulations**. If anyone outside family uses it, either register or turn suggestions into a neutral **screener** ("matches these rules") with a clear disclaimer.

### 8.4 Personal data of other users
- India's **DPDP Act 2023** applies when you store other people's personal/financial data: take clear consent, keep it secure, use it only for this purpose, delete on request.
- Practical steps: consent checkbox at sign-up, "Delete my account and data" button, encryption of tokens, no PAN/account numbers stored unless needed.

### 8.5 Messaging
- **Telegram:** users opt in themselves by tapping "Connect Telegram" and pressing Start in the bot. They can stop anytime (`/stop` or block the bot). No approval or cost.
- **WhatsApp (optional, later):** only through the **official WhatsApp Cloud API** with user opt-in. **Unofficial libraries** (whatsapp-web.js, Baileys, etc.) break WhatsApp's terms — the number can be **banned**. Don't use them.

---

## 9. APIs and pricing

> Prices are approximate as of late 2026 and change often — **check each provider's current pricing page before signing up.**

### 9.0 Confirmed stack

| Need | ✅ Chosen | Cost |
|---|---|---|
| Current stock / ETF / index prices | **Angel One SmartAPI** (TOTP auto-login, live quotes, history, WebSocket) | Free |
| End-of-day prices (all NSE stocks) | **NSE bhavcopy** | Free |
| Price history backfill, global indices | yfinance | Free |
| Market holidays | **NSE yearly holiday list** (seed every December) + **Upstox Market Holidays API** (monthly check) | Free |
| Mutual fund NAVs | **AMFI** NAVAll.txt (+ mfapi.in for history) | Free |
| Gold & silver | **IBJA** daily rates + **MCX** prices via Angel One | Free |
| News & filings | **RSS feeds** + **NSE / BSE corporate announcements** | Free |
| Notifications + chat | **Telegram Bot** | Free |
| Optional feed | Discord channel webhooks | Free |
| Weekly report by email | Resend / Brevo free tier | Free |
| AI | Claude API (Haiku + Sonnet) | Small, pay per use, monthly cap |

The tables below list the alternatives that were compared.

### 9.1 Live / current stock prices

| Provider | Cost | Live quotes | Historical | WebSocket | Notes |
|---|---|---|---|---|---|
| **Angel One SmartAPI** | **Free** (Angel account) | ✅ | ✅ | ✅ | TOTP auto-login → works fully automatically. **Main choice.** |
| **Upstox API** | **Free** (Upstox account) | ✅ | ✅ | ✅ | Daily login token; also has **market holiday + timing APIs** |
| Fyers API | Free (Fyers account) | ✅ | ✅ | ✅ | Daily token |
| Zerodha Kite Connect | Personal: free (no data) · Connect: ~₹500/month | ✅ (Connect) | ✅ (Connect) | ✅ | Daily login |
| Dhan | Trading API free; Data API ~₹499/month | ✅ (Data) | ✅ | ✅ | Check current plan |
| TrueData / Global Datafeeds / Accelpix | ~₹1,500–5,000+/month | ✅ | ✅ | ✅ | Licensed vendors — needed for public/commercial display |
| yfinance (Yahoo) | Free, unofficial | Delayed | ✅ | ❌ | Can break; use for backfill and global indices only |
| NSE bhavcopy | Free, official file | ❌ (end of day) | ✅ daily | ❌ | All NSE stocks' daily OHLC |

**Plan:** Angel One SmartAPI for live prices + NSE bhavcopy for end-of-day + yfinance for history backfill. Cost **₹0**.

### 9.2 Market holidays and market status

| Source | Cost | Notes |
|---|---|---|
| **NSE holiday list** (published once a year, usually December) | Free | Seed `market_holiday` table every year — **primary** |
| **Upstox Market Holidays / Market Timings API** | Free (Upstox account) | Automatic check; also covers special sessions (Muhurat trading) |
| BSE holiday list | Free | Cross-check |

**Plan:** yearly seed from NSE list + monthly sync from Upstox API. Every job checks "is market open today?" from this table.

### 9.3 Mutual funds

| Source | Cost | Data |
|---|---|---|
| **AMFI NAVAll.txt** | Free, official | Latest NAV of every scheme, daily |
| **mfapi.in** | Free, unofficial | Full NAV history per scheme (JSON) |
| AMFI / AMC monthly portfolio disclosures | Free | What each fund holds (for look-through and overlap) |

### 9.4 Gold and silver

| Source | Cost | Data |
|---|---|---|
| **IBJA rates** (ibjarates.com) | Free | Official Indian benchmark gold/silver rates, AM & PM |
| MCX gold/silver futures via broker API | Free | Live during MCX hours |
| GOLDBEES / SILVERBEES ETF prices | Free (broker) | Simple proxy |
| GoldAPI.io / Metals-API | Free tier limited, paid plans in USD | International spot (XAU/XAG) — only if needed |

### 9.5 News and filings

| Source | Cost | Notes |
|---|---|---|
| RSS — ET Markets, Moneycontrol, Business Standard, Mint, Reuters India | Free | Main news source |
| **NSE / BSE corporate announcements** | Free | Results, board meetings, dividends, pledges, deals — most reliable "news" |
| GNews / NewsAPI | Free dev tiers (limited), paid for production | Optional extra coverage |

### 9.6 Fundamentals

| Source | Cost | Notes |
|---|---|---|
| yfinance | Free | Incomplete for Indian stocks — start here |
| NSE/BSE XBRL financial results | Free, official | Accurate but more parsing work |
| Trendlyne / Tickertape / CMOTS / other vendors | Paid | Clean data; consider later |

### 9.7 Messaging

| Channel | Cost | Notes |
|---|---|---|
| **Telegram Bot API** | **Free** | ✅ **Main channel** — alerts, briefs, two-way chat |
| Discord (channel webhooks / bot) | Free | Optional one-way feed (#news, #logs). Free-text chat would need an always-on bot, so only slash commands work serverless |
| ntfy.sh / web push | Free | One-way only — not used |
| WhatsApp Cloud API (Meta) | ~₹0.12–0.15 per utility template message; replies inside 24-hour window free | Optional paid add-on (see [§10.7](#107-optional-whatsapp-add-on-later)) |
| Twilio / Gupshup / AiSensy / Interakt | Meta fee **+** their fee | Not needed |
| Email (Resend / Brevo free tiers) | Free tier | Weekly report |

### 9.8 AI

| Provider | Cost | Use |
|---|---|---|
| Claude API (Haiku / Sonnet) | Pay per token | News summary, impact analysis, suggestions explanation, chat |

---

## 10. Telegram notifications

**Telegram is the main channel** for alerts, briefs and chatting with the agent. It is free, instant, and two-way chat works **without a 24-hour server** because Telegram sends every message to our Go service on Cloud Run through a webhook.

### 10.1 Why Telegram (decision)

| Point | Telegram | Discord | WhatsApp |
|---|---|---|---|
| Cost | Free | Free | Paid per alert message |
| Free-text chat with agent, serverless | ✅ Webhook | ❌ Needs always-on bot (slash commands only) | ✅ (inside 24-hour window) |
| Approval / templates | None | None | Template approval needed |
| Phone notifications | Fast, reliable | OK, easy to misconfigure | Fast |
| Buttons, formatting, images | ✅ | ✅ (rich embeds) | Limited |

### 10.2 Setup steps
1. Open **@BotFather** in Telegram → `/newbot` → choose name + username (e.g. `@MyPreBellBot`) → copy the **bot token**.
2. Save the token in Google Secret Manager (`TELEGRAM_BOT_TOKEN`) and create a random `TELEGRAM_WEBHOOK_SECRET`.
3. Register the webhook: `setWebhook` → `https://<cloud-run-url>/telegram/webhook` with `secret_token` = the webhook secret.
4. Go service checks the `X-Telegram-Bot-Api-Secret-Token` header on every request.
5. Set the bot's command menu with `setMyCommands` (list in §10.5).
6. Turn **off** "Allow groups" in BotFather (private chats only).

### 10.3 Linking a user's Telegram (multi-user)
1. On the website: **Settings → Connect Telegram** → app creates a one-time code (valid 10 min).
2. Button opens `https://t.me/MyPreBellBot?start=<code>`.
3. User taps **Start** → bot receives `/start <code>` → Go service matches the code → saves `telegram_chat_id` on the user's profile → replies "✅ Connected".
4. From then on, the bot only answers chat IDs linked to a user; everyone else gets "Not authorised".
5. `/stop` in the bot or **Disconnect** on the website removes the link.

### 10.4 Message examples

**News impact alert** (with buttons)
```
🔴 HDFCBANK — RBI imposes penalty of ₹2 cr (filing, 4:45 pm)
You hold: 40 shares (₹65,200, 8% of portfolio)

Impact: Negative · Small (≈0.5–1%) · Tomorrow's open
Confidence: Medium
Why: Penalty is <0.01% of annual profit; similar past penalties
moved the stock <1%. Sentiment hit, not a fundamental change.
Watch: any follow-up restriction from RBI.

[ Full analysis ]  [ Open on website ]  [ Mute HDFCBANK 1 day ]
```

**Signal change on a starred stock**
```
⭐ TATAMOTORS: Wait → Accumulate
Price ₹712 · near 200-DMA support (₹700) · RSI 38
Q2 results beat estimates; valuation below 5-yr avg P/E.
Buy zone: ₹690–720 · Risk: JLR demand slowdown.

[ Full analysis ]  [ Unstar ]
```

**Morning brief (8:30 am)**
```
☀️ Morning brief — Tue 2 Dec
GIFT Nifty +0.4% · US markets +0.8% · Crude -1.2%
Your stocks today: INFY results (after market), ITC ex-dividend
Overnight news: 3 items (2 neutral, 1 positive — LT order win)
Gold ₹1,27,450/10g (+0.3%)
```

### 10.5 Commands and chat

| Command | What it does |
|---|---|
| `/portfolio` | Value, day P&L, top movers |
| `/mf` | Mutual fund list with value and gain |
| `/quote INFY` | Live price + day change |
| `/more INFY` | Full analysis of a stock |
| `/star INFY` · `/unstar INFY` | Edit review list |
| `/starred` | Review list with signals |
| `/gold` · `/nifty` · `/market` | Rates and indices |
| `/holidays` | Upcoming market holidays |
| `/brief` | Send the brief now |
| `/mute 2h` · `/unmute` | Pause alerts |
| `/settings` | Link to settings page |
| `/stop` | Disconnect Telegram |
| *Any normal message* | Goes to the AI agent ("Why is my portfolio down today?") |

- **Inline buttons** (callback queries) for Full analysis / Mute / Unstar — handled by the same webhook.
- Agent replies: send "typing…" action, then the answer; long answers split at Telegram's 4,096-character limit.
- Charts (portfolio, price) can be sent as images later.

### 10.6 Limits to respect
- About **1 message per second per chat** and ~30 messages/second overall — the alert engine queues and spaces messages.
- 4,096 characters per message.
- Bots can't message a user first — the user must press **Start** once (handled by §10.3).

### 10.7 Optional: WhatsApp add-on (later)
Only if WhatsApp is really wanted. The alert engine supports multiple channels, so this is an extra sender, not a rewrite.
- Official **WhatsApp Cloud API** (Meta) only; free test number for development (up to 5 verified numbers).
- Messages we start need **pre-approved utility templates**, ~₹0.12–0.15 each in India; replies inside the 24-hour window are free.
- Rough cost: ~₹20–80 per user per month.

### 10.8 Optional: Discord feed (later)
- One-way **channel webhooks** — no bot needed: `#news` (every analysed news item), `#signals`, `#logs` (job errors).
- Good for browsing history in organised channels; Telegram stays the place for alerts and chat.

---

## 11. News impact analysis

**Question it answers:** *"This news just came — does it affect my stock, how much, and when (today/tomorrow)?"*

### 11.0 How news is found — no separate agent needed

Finding news is **plain Go code**; AI is used only to **understand** it. There is no third-party agent platform (no LangChain, CrewAI, n8n) and no model to train — the "agent" is our Go service calling the Claude API.

| Step | Who does it | AI? | Cost |
|---|---|---|---|
| 1. **Fetch** — read RSS feeds + NSE/BSE announcements every 15 min | Go (`gofeed`, HTTP) | No | Free |
| 2. **Match** — which company is this about? (ticker/name dictionary) | Go | Only for unclear cases (Haiku) | ~Free |
| 3. **Filter** — does any user hold or star it? If not, just store it | Go | No | Free |
| 4. **Analyse** — summary, importance, impact (direction, size, horizon, confidence) | Claude API | **Yes** | Small |
| 5. **Send** — alert engine → Telegram (severity, quiet hours, dedupe) | Go | No | Free |

#### News sources

| Source | What it gives | How Go reads it | Frequency |
|---|---|---|---|
| **NSE corporate announcements** | Results, board meetings, dividends, pledges, management changes, orders — fastest and most reliable (companies must file here) | NSE announcements RSS / JSON behind the announcements page | Every 15 min |
| **BSE corporate announcements** | Same for BSE (some small caps file only here) | JSON behind BSE announcements page | Every 15 min |
| **Economic Times Markets RSS** | Market + company news | RSS | Every 15 min |
| **Moneycontrol RSS** | Market news, results coverage | RSS | Every 15 min |
| **Business Standard / Mint RSS** | Markets, economy, policy | RSS | Every 15 min |
| **Google News RSS search** (per company) | Company-specific news from many sites, e.g. `news.google.com/rss/search?q=Infosys+share&hl=en-IN&gl=IN&ceid=IN:en` | RSS, one query per held/starred company | Every 30–60 min |

> Exact feed URLs are confirmed during Phase 4 and kept in `docs/data-sources.md` — sites change them occasionally. Each source is its own adapter in `api/internal/news/`.

#### Two AI roles (both = Go code + Claude API)

| Role | Trigger | Does |
|---|---|---|
| **News analyst** | Automatic, per relevant news item | Writes summary + impact JSON ([§11.2](#112-impact-output-stored-as-json)) |
| **Chat agent** | User message on Telegram / website | Uses tools ([§18](#18-ai-agent-design)) — incl. optional live web search ([§11.6](#116-on-demand-ai-web-search-in-chat)) |

### 11.1 Flow
```
News / filing arrives
   → de-duplicate
   → match to companies (code: ticker/name dictionary; AI only if unclear)
   → is any user holding or starring it?  no → store only (show on site)
                                          yes ↓
   → classify event type (code rules + Haiku)
   → gather context (price trend, today's move so far, valuation, last results,
                     past reactions to similar events, sector news)
   → impact analysis (Haiku; Sonnet if importance ≥ 4)
   → save to news_impact (shared, once per news × company)
   → alert engine → Telegram to each holder / starrer (per their settings)
```

### 11.2 Impact output (stored as JSON)

| Field | Values |
|---|---|
| `direction` | positive / negative / neutral / mixed |
| `size` | small (<1%) · medium (1–3%) · large (>3%) |
| `horizon` | today · next session (tomorrow's open) · next few weeks · long term |
| `confidence` | low / medium / high |
| `why` | 2–3 short bullets with numbers |
| `already_priced_in` | how much the stock already moved since the news |
| `watch_next` | what to watch for next |
| `action_hint` | no action · review · consider adding · consider trimming (personal use) |

### 11.3 Timing rules
- News **during market hours** → horizon "today", show the move so far.
- News **after 3:30 pm or on holidays** → horizon "next session" (tomorrow's open).
- Results announced after market → special template with key numbers vs last quarter/year.

### 11.4 Event types with base rules

| Event | Typical impact | Default severity |
|---|---|---|
| Quarterly results (beat/miss) | Medium–large | Critical |
| Large order win / contract | Small–medium positive | Normal |
| Regulatory action / penalty / ban | Small–large negative | Critical if ban/restriction |
| Promoter pledge increase / promoter selling | Negative | Critical |
| Promoter buying / buyback | Positive | Normal |
| Rating upgrade/downgrade (credit) | Medium | Normal |
| CEO/CFO/auditor resignation | Negative | Critical |
| Merger / acquisition / demerger | Mixed, large | Critical |
| Dividend / bonus / split | Neutral (price adjusts) | Digest |
| Block / bulk deal | Small–medium | Normal |
| Plant shutdown / fire / strike | Negative | Normal–Critical |
| Sector / government policy news | Varies | Normal |

### 11.5 Accuracy tracking (so I know when to trust it)
- Every impact prediction is saved.
- Next trading day, a job compares the prediction with the **actual move vs Nifty** (stock return minus index return).
- **Impact scorecard page:** % correct direction, by event type and by confidence level.
- If an event type is often wrong, lower its confidence or change the rule.

> AI impact analysis is an **estimate**, not a forecast guarantee. The scorecard shows how reliable it really is.

### 11.6 On-demand AI web search (in chat)

For questions the feeds may have missed ("Any news on Suzlon today?", "Why is the PSU bank index falling?"), the chat agent can **search the web live** using Claude's built-in server-side tools. Anthropic runs the search — no search API key or scraping on our side.

| Tool | Type (Go SDK param) | What it does | Cost |
|---|---|---|---|
| **Web search** | `web_search_20260209` (`anthropic.WebSearchTool20260209Param`) | Searches the web, returns results with sources/citations | **$10 per 1,000 searches** + normal tokens |
| **Web fetch** | `web_fetch_20260209` (`anthropic.WebFetchTool20260209Param`) | Reads a full article page (only URLs already in the conversation) | No per-fetch fee — tokens only |

**Rules for using it**
- **Chat only.** The automatic 15-minute watcher stays on free RSS + NSE/BSE feeds. Web search is used only when a user asks something.
- **Model:** these tool versions run on **Sonnet 5.5** (our chat model) — not on Haiku.
- **Limit per question:** `max_uses: 3` searches.
- **Prefer trusted sites:** `allowed_domains` = nseindia.com, bseindia.com, economictimes.indiatimes.com, moneycontrol.com, business-standard.com, livemint.com, reuters.com, sebi.gov.in, rbi.org.in (can switch to `blocked_domains` for wider coverage).
- **`user_location`:** India, so results are India-focused.
- **Search our DB first:** the agent calls `get_news` first; it searches the web only if our data has nothing recent.
- **Show sources:** every answer from web search lists the links it used.
- **Save useful finds:** news found by web search about a held/starred stock is saved to `news_item` (source = `web_search`) so it shows on the site and isn't searched again.
- **Daily cap:** per-user limit (default 20 searches/day) tracked in `ai_usage`.
- **Errors don't throw:** a failed search comes back as a result block with an `error_code` (e.g. `max_uses_exceeded`) — the agent says so and answers from DB data.

**Cost example:** 10 chat questions/day × 2 searches = ~600 searches/month ≈ **$6/month** (+ tokens). With the daily cap it can't run away.

---

## 12. Starred review list and suggestions

### 12.1 Review list page
- ⭐ Star any stock (or MF) from anywhere — company page, search, news, Telegram (`/star INFY`).
- Table: price, day change, factor score, **signal**, buy zone, latest news (with impact), target price, my notes.
- Sort/filter by signal, score, sector.
- Holdings get the same signal ("Hold / Review / Consider exit").

### 12.2 Signal — how it's decided

Computed **in code** daily after market close (rules are transparent); AI only **writes the explanation**.

| Input | What we check | Weight (editable) |
|---|---|---|
| **Fundamentals** | Factor score: quality, growth ([§20](#20-scoring-model)) | 30% |
| **Valuation** | P/E, P/B vs own 5-year history and sector | 20% |
| **Price pattern / technicals** | Trend (above/below 50 & 200 DMA), golden/death cross, RSI zone, breakout on high volume, distance from 52-week high, support/resistance levels | 25% |
| **News sentiment** | Net impact of last 7–30 days' analysed news | 15% |
| **Performance** | 1/3/6/12-month return vs Nifty and sector | 10% |
| **Red flags** | Pledge, auditor, cash flow issues | Can force "Avoid" |
| **Portfolio fit** | Would buying make a stock/sector too big? | Adds a warning |

| Signal | Meaning |
|---|---|
| 🟢 **Buy** | Strong score + reasonable valuation + healthy trend + no red flags |
| 🟢 **Accumulate** | Good company, price near buy zone — add slowly |
| 🟡 **Hold** | Fine to keep; no strong reason to add |
| 🟡 **Wait** | Good company but expensive or weak trend — wait for better price |
| 🔴 **Avoid** | Red flags or weak fundamentals + falling trend |

**Buy zone** = price range from valuation (fair-value band) overlapped with technical support levels.

### 12.3 Outputs
- Signal + 3-line reason + buy zone + main risk.
- **Telegram alert when a signal changes** (e.g. Wait → Accumulate).
- "Full analysis" button → agent's "Should I invest?" report.
- **Signal track record:** every signal saved; page shows how stocks did after each signal (paper result) — used to tune weights.

---

## 13. Features — core modules

Legend — **Phase:** P1 Base · P2 Portfolio · P3 Telegram alerts · P4 News + impact · P5 Starred + signals + agent · P6 Deep analysis
**Runs on:** Py = Python on GitHub Actions · Go = Go service on Cloud Run · Web = Angular · AI = Claude (called from Go)

### 13.1 Accounts & login

| Feature | How | Runs on | Phase |
|---|---|---|---|
| Log in — email + password | Go `/auth/login` → HttpOnly session cookie (`docs/auth.md`) | Go + Web | P1 |
| Sign up — invited email gets a 6-digit code, then name + password | Go `/auth/signup/*`, `invite_allowlist`, `email_code` | Go + Web | P1 |
| Forgot password — emailed code → new password (signs out everywhere) | Go `/auth/password/*` | Go + Web | P1 |
| Each user sees only own data | Go filters every per-user query by `user_id`; RLS on with no policies (no browser access) | Go + DB | P1 |
| Profile: name, risk level, Telegram link, alert preferences | Onboarding screens | Web | P1/P3 |
| Consent at sign-up + "Delete my data" | DPDP basics | Web | P1 |
| Invite-only sign-up (me + family) | Allow-list of emails | Web | P1 |

### 13.2 Market dashboard (home page)

| Feature | How | Runs on | Phase |
|---|---|---|---|
| Nifty 50, Sensex, Bank Nifty, Midcap, Smallcap, India VIX | Angel One API, cached | Go | P1 |
| Gold 24K/22K (per 10 g), silver (per kg), MCX, day change | IBJA + MCX | Py/Go | P1 |
| Top gainers / losers, 52-week highs / lows | Bhavcopy | Py | P1 |
| Sector heat map | Bhavcopy + sector map | Py | P1 |
| FII / DII flows | NSE report | Py | P1 |
| Global: Dow, Nasdaq, crude, USD/INR, US 10Y | yfinance | Py | P1 |
| Market open / closed / **holiday** status + upcoming holidays | Holiday table (NSE + Upstox) | Web | P1 |
| GIFT Nifty (morning indication) | Public source | Go | P3 |

### 13.3 Portfolio — add & track

| Feature | How | Runs on | Phase |
|---|---|---|---|
| **Manual entry — quick** (qty + avg price) | Form + auto-calc | Web | P2 |
| **Manual entry — detailed** (each buy/sell with date) | Form + FIFO lots | Web | P2 |
| **MF manual entry** (units + avg NAV / amount / SIP) | AMFI scheme search + NAV history | Web/Py | P2 |
| **CAS PDF import** (stocks + ETFs + MFs) | `casparser` | Py/Web | P2 |
| **Broker CSV import** (Zerodha, Groww, Upstox, Angel formats) | Parser per format | Web | P2 |
| **Connect broker** (Angel One first, then Upstox/Zerodha) | Official API, read-only | Go/Py | P2 |
| Other assets: physical gold, SGB, FD, PPF, EPF, NPS, property | Manual form | Web | P2 |
| Holdings table: qty, avg cost, LTP, value, P&L, day change, weight | Auto-calc | Web | P2 |
| **Mutual fund list**: units, NAV, value, gain, XIRR, category, TER | AMFI | Web | P2 |
| Split / bonus auto-adjust | Corporate actions | Py | P2 |
| Duplicate detection across imports | ISIN + account | Py | P2 |
| Dividends received | Corporate actions × holdings | Py | P6 |

### 13.4 Portfolio analysis

| Feature | How | Runs on | Phase |
|---|---|---|---|
| Invested vs current, P&L, day P&L | Auto-calc | Web | P2 |
| XIRR overall + per holding | `pyxirr` | Py | P2 |
| Compare with Nifty 50 / Nifty 500 TRI | Index history | Py | P2 |
| Allocation: asset class, sector, market cap, stock | SQL | Py/Web | P2 |
| **Real exposure** — MFs broken into underlying stocks | AMFI MF portfolios | Py | P6 |
| MF overlap | Same | Py | P6 |
| Risk: volatility, beta, max drawdown, Sharpe | Price history | Py | P6 |
| Concentration warnings | Rules | Py | P6 |
| Health score + signal per holding | [§12](#12-starred-review-list-and-suggestions) | Py | P5 |
| Rebalancing — target vs actual | User targets | Web | P6 |
| "Why is my portfolio up/down today?" | Per-holding move + news → AI | AI | P5 |

### 13.5 Mutual fund center

| Feature | How | Runs on | Phase |
|---|---|---|---|
| Daily NAV for all held funds | AMFI file | Py | P1 |
| Fund page: returns, category, TER, AUM, top holdings | AMFI + mfapi.in | Py/Web | P2 |
| Regular vs Direct check + yearly cost difference | Plan + TER | Py | P6 |
| SIP tracker — next date, missed SIPs | Transactions | Py | P6 |
| NAV drop alerts | Nightly | Py | P3 |

### 13.6 Company research

| Feature | How | Runs on | Phase |
|---|---|---|---|
| Company page: chart, ratios, market cap | Bhavcopy + yfinance | Web | P1 |
| Financials: 5-year + quarterly | yfinance → vendor | Py | P2 |
| Valuation vs peers and own history, fair-value range | Calculations | Py | P5 |
| Ownership: promoter %, pledge, FII/DII/MF | Shareholding filings | Py | P4 |
| Red-flag checks | Rules | Py | P5 |
| Technical view: DMAs, RSI, support/resistance | `pandas-ta` | Py | P5 |
| **AI "Should I invest?" report** | Agent + tools | AI | P5 |

### 13.7 News, filings & impact

| Feature | How | Runs on | Phase |
|---|---|---|---|
| News feed (RSS) | Every 15 min | Go | P4 |
| Exchange filings (NSE/BSE) | Every 15 min | Go | P4 |
| De-duplication | URL hash + title similarity | Go | P4 |
| Company matching | Dictionary + AI fallback | Go/AI | P4 |
| Summary + importance + sentiment | Haiku | AI | P4 |
| **Impact analysis** (direction, size, horizon, confidence, why) | [§11](#11-news-impact-analysis) | AI | P4 |
| **Impact accuracy scorecard** | Next-day check | Py | P4 |
| News page filters: my holdings / starred / all / filings | Web | Web | P4 |

### 13.8 Alerts & briefs (Telegram)

| Feature | How | Runs on | Phase |
|---|---|---|---|
| Connect Telegram (one-time code deep link) + opt-out | Bot `/start <code>` | Go/Web | P3 |
| Price move on holdings / starred (± user's %) | Every 5 min, market hours | Go | P3 |
| Target price hit | Same | Go | P3 |
| MF NAV drop | Nightly | Py | P3 |
| Gold / silver move | 2× daily | Py | P3 |
| **News impact alerts** on holdings / starred | P4 pipeline | Go | P4 |
| **Signal change alerts** on starred | Daily | Py | P5 |
| Morning brief 8:30 am · Evening wrap 4:00 pm | Cron | Go | P3 |
| Weekly report — Sunday | Py + AI (sent by Go) | Py | P6 |
| Severity levels, quiet hours, no duplicates, daily cap | Alert engine | Go | P3 |
| Two-way chat + commands + inline buttons on Telegram | Webhook → agent | Go | P5 |
| Weekly report by email | Resend / Brevo | Py | P6 |
| Discord feed / WhatsApp (optional) | Extra senders in same engine | Go | Later |

### 13.9 Starred review list & screener

| Feature | How | Runs on | Phase |
|---|---|---|---|
| Star / unstar (web + Telegram) | DB | Web/Go | P1 |
| Review list table with signal, buy zone, news | Daily signals | Web | P5 |
| Signal engine (Buy/Accumulate/Hold/Wait/Avoid) | [§12](#12-starred-review-list-and-suggestions) | Py | P5 |
| Signal track record | Daily | Py | P5 |
| Custom screener + saved screens + alerts | SQL | Web/Py | P6 |

### 13.10 Settings

| Feature | How | Phase |
|---|---|---|
| Alert thresholds, quiet hours, channels (Telegram/email) | Settings page | P3 |
| Which alerts instantly vs in brief | Settings page | P3 |
| Broker connections (connect / disconnect) | Settings page | P2 |
| AI usage view, monthly cap | DB counters | P5 |

---

## 14. Features — add later

### Research
| Feature | Why |
|---|---|
| Earnings call summaries (guidance, tone, vs last quarter) | Skip 30-page transcripts |
| "What changed" — this quarter vs last | Catch problems early |
| Ask questions of annual reports (upload PDF → RAG) | Deep research fast |
| Insider / promoter trade tracker (SAST/PIT) | Promoter buying is a signal |
| Big-investor tracker (bulk/block deals) | See smart-money moves |
| IPO center — upcoming, subscription, listing gains, DRHP summary | Upcoming companies |
| Results calendar for holdings + starred | No surprises |
| Sector rotation view | Spot trends |
| Macro panel — repo rate, CPI, GDP, RBI dates | Context |
| F&O data — OI, PCR | Only if trading options |

### Portfolio & money
| Feature | Why |
|---|---|
| **Tax center** — STCG/LTCG per lot, loss harvesting, "wait N days for LTCG" | Saves real money |
| **Net worth** — all assets − loans | Full picture |
| **Goals** — retirement, house, education; % funded | Planning |
| SIP step-up / what-if calculators | Planning |
| Dividend calendar + income | Income tracking |
| What-if simulator — sell X, buy Y | Decide before acting |
| Paper trading | Practise without risk |
| Family view (combined household portfolio) | Family planning |
| US stocks (LRS) | Everything in one place |

### Learning & habits
| Feature | Why |
|---|---|
| **Investment journal** — why I bought; agent warns when reason breaks | Less emotional decisions |
| Learn mode — explain terms with my own stocks | Learn while using |
| Monthly self-review | Improve over time |
| Strategy lab / backtesting | Prove rules work |

### Experience
| Feature | Why |
|---|---|
| PWA (install on phone) + web push notifications | App-like, free notifications |
| Voice notes on Telegram → agent (speech-to-text) | Ask on the go |
| WhatsApp channel (paid) / Discord feed | If wanted — see §10.7–10.8 |
| Dark mode | Comfort |
| PDF export of portfolio / reports | Records |

---

## 15. Phases — detailed build plan

Total for P1–P6: roughly **11–13 weeks part-time**. Each phase ends with something usable.

---

### Phase 0 — Setup (3–4 days)

**Goal:** accounts, repo and skeletons for all three parts deployed.

**Tasks**
- [ ] Accounts: GitHub, Supabase, **Google Cloud** (billing + ₹100 budget alert), **Cloudflare** (Pages + R2 bucket), Anthropic Console, Angel One SmartAPI (+ TOTP), Upstox (holiday API), **Telegram bot via @BotFather**
- [ ] Private GitHub repo `prebell` with the [folder structure](#21-project-folder-structure)
- [ ] Supabase project — DB connection string (+ Storage bucket). Auth is not used. Generate `SECRET_KEY` and `JWE_KEY` (`openssl rand -hex 32`), set `COOKIE_DOMAIN` and SMTP for prod
- [ ] `db/migrations/` + first migration (`job_run`, `profile`) applied by GitHub Action
- [ ] **Angular** app scaffold (`ng new web --standalone`), PrimeNG + Tailwind, login / sign-up / forgot-password pages (cookie auth), deployed on Cloudflare Pages
- [ ] **Go** service scaffold (`api/`): chi router, `/healthz`, session-cookie auth middleware (`docs/auth.md`), pgx + sqlc, `/cron/tick` (protected by OIDC token from Cloud Scheduler), Dockerfile
- [ ] Deploy Go to Cloud Run via GitHub Action (Workload Identity Federation); secrets in Secret Manager
- [ ] Cloud Scheduler job: `*/5 * * * *` → `POST /cron/tick`
- [ ] **Python** `jobs/` package (`uv`) + one scheduled hello-world workflow
- [ ] `.env.example` for each part; secrets never in code

**Done when:** I log in on the Angular site and see heartbeat rows written by (1) the Go tick and (2) the Python workflow.

---

### Phase 1 — Base data, login, dashboard (1–2 weeks)

**Goal:** log in and see the market, gold, silver, holidays and NAVs.

**Tasks**
- [x] Auth: invite-only sign-up by emailed code, email + password login, forgot/reset, sessions, logout (own auth — `docs/auth.md`)
- [ ] Profile, consent, delete-my-data
- [x] No browser DB access: RLS enabled with no policies on all public tables; Go filters every per-user query by `user_id`
- [ ] Tables: `instrument`, `price_daily`, `quote_latest`, `index_value`, `metal_rate`, `mf_scheme`, `mf_nav`, `fii_dii_flow`, `market_holiday`, `star`, `job_run`, `profile`
- [ ] Instrument master (all NSE stocks/ETFs: ISIN, symbol, sector) + AMFI scheme master
- [ ] Jobs: bhavcopy daily · yfinance 5-year backfill (one-time) · AMFI NAV nightly · IBJA 2× daily · FII/DII · global indices
- [ ] Market holidays: seed NSE list + Upstox holiday API sync; shared `is_trading_day()` helper
- [ ] Go dispatcher: index + starred quotes every 5 min (market hours) via Angel One
- [ ] `job_run` logging + job-failure alert to me
- [ ] Retention rules from [§17.3](#173-size-budget-and-retention-stay-under-500-mb): Nifty 500 + held/starred 5-year history, others 1 year; MF NAV history only for held/starred
- [ ] Maintenance jobs ([§17.4](#174-maintenance-jobs-python-github-actions)) + weekly `pg_dump` backup to R2 ([§17.5](#175-backups)) + size-check alert
- [ ] Pages: **Dashboard**, **Company page** (chart + basic ratios), **Starred list** (basic), **Gold & silver**, **Holidays**

**Done when:** dashboard shows today's indices, gold, silver, gainers/losers, FII/DII and next holiday; data updates by itself for 3 trading days.

---

### Phase 2 — Portfolio: import + manual + auto-calc (2–3 weeks)

**Goal:** add a portfolio either way and see correct numbers.

**Tasks**
- [ ] Tables: `account`, `transaction`, `holding`, `lot`, `corporate_action`, `asset_manual`, `broker_connection`, `import_job`, `fundamental_annual`, `fundamental_quarterly`
- [ ] **Manual quick entry** (stock/ETF search, qty, avg price)
- [ ] **Manual detailed entry** (buy/sell with dates, FIFO lots)
- [ ] **MF manual entry** (units + avg NAV / amount / SIP generator from NAV history)
- [ ] Other assets form (gold grams, FD, PPF, etc.)
- [ ] **CAS PDF import** (Angular upload → Go → Storage → Python `casparser` via `workflow_dispatch` → preview → confirm)
- [ ] **Broker CSV import** — Zerodha + Groww first, then Upstox/Angel (preview + confirm)
- [ ] **Connect broker** — Angel One (Go, TOTP), read-only holdings sync
- [ ] Import preview: show what will be added/changed; detect duplicates (ISIN + account)
- [ ] Auto-calc: value, P&L, day change, weight, XIRR, benchmark, allocation
- [ ] Corporate actions → adjust qty/avg price
- [ ] Fundamentals job for every held/starred stock
- [ ] Pages: **Add portfolio** (Import / Manual tabs), **Portfolio overview**, **Holdings**, **Mutual funds**, **Holding detail**, **Transactions**, **Fund page**

**Done when:** (1) my CAS import matches my broker/CAMS app, (2) a manually entered portfolio shows correct P&L, (3) XIRR matches Excel XIRR within 0.1%.

---

### Phase 3 — Telegram + alerts (1 week)

**Goal:** Telegram tells me when something important happens.

**Tasks**
- [ ] Bot via @BotFather; webhook → Go service on Cloud Run with secret-token check + `update_id` dedupe
- [ ] "Connect Telegram" flow (one-time code + `t.me/<bot>?start=<code>`) and `/stop`
- [ ] Command menu (`setMyCommands`) + handlers: `/portfolio`, `/mf`, `/quote`, `/gold`, `/nifty`, `/market`, `/holidays`, `/brief`, `/mute`, `/unmute`, `/star`, `/unstar`, `/starred`
- [ ] Inline buttons (callback queries): Full analysis / Open on website / Mute
- [ ] Tables: `alert_rule`, `alert_event`, `notification_channel`, `message_log`, `telegram_link_code`
- [ ] Alert engine ([§19](#19-alert-engine-design)): rules, severity, dedupe, quiet hours, daily cap, digest queue, send-rate limiter
- [ ] Rules: price move %, target price, 52-week high/low, NAV drop, gold/silver move, portfolio day P&L
- [ ] Morning brief 8:30 am, evening wrap 4:00 pm
- [ ] Job-failure alerts to my own chat
- [ ] Settings page: thresholds, quiet hours, connect/disconnect Telegram

**Done when:** for one week I get correct alerts and both briefs on Telegram every trading day, no duplicates, nothing in quiet hours except critical, and commands answer correctly.

---

### Phase 4 — News, filings + impact analysis (2 weeks)

**Goal:** news about my stocks reaches Telegram with "what it means for my stock".

**Tasks**
- [ ] Tables: `news_item`, `news_company`, `filing`, `shareholding`, `news_impact`, `impact_check`
- [ ] RSS + NSE/BSE announcement fetchers (Go, every 15 min)
- [ ] De-duplication; company matching (dictionary + AI fallback)
- [ ] Event-type classification (rules + Haiku)
- [ ] Context builder: price trend, move since news, valuation, last results, past similar events
- [ ] Impact analysis (Haiku; Sonnet if importance ≥ 4) → `news_impact` JSON
- [ ] Timing rules (market hours → today; after hours → next session)
- [ ] News-impact Telegram message (with Full analysis / Mute buttons); send to every holder/starrer per settings
- [ ] Next-day accuracy job → `impact_check`; **Impact scorecard** page
- [ ] Quarterly shareholding job
- [ ] Pages: **News** (my holdings / starred / all / filings), news + impact on company page

**Done when:** a filing for one of my stocks reaches Telegram within ~15 minutes with a sensible impact analysis, and the scorecard fills in the next day.

---

### Phase 5 — Starred review list, signals + AI agent (2–3 weeks)

**Goal:** Buy/Hold/Avoid suggestions on starred stocks and an agent I can ask anything.

**Tasks**
- [ ] Technical indicators job (DMAs, RSI, volume, support/resistance)
- [ ] Valuation job (P/E, P/B vs history and sector, fair-value band)
- [ ] Factor scores + red flags ([§20](#20-scoring-model))
- [ ] **Signal engine** → `signal_daily` (Buy/Accumulate/Hold/Wait/Avoid + buy zone + reasons)
- [ ] AI explanation (3 lines) per signal
- [ ] Signal-change Telegram alerts
- [ ] **Review list page** (full version) + signal track record
- [ ] Agent in Go: tools ([§18](#18-ai-agent-design)), system prompt, SSE streaming endpoint; Angular chat UI
- [ ] Agent on Telegram (any normal message → agent, typing indicator, long-reply splitting)
- [ ] "Should I invest in X?" report; "Why is my portfolio up/down today?"
- [ ] Web search + web fetch server tools on the chat agent (Sonnet 5.5): `max_uses`, allowed domains, India location, daily cap, save finds to `news_item`
- [ ] Save chats + reports; usage counters + caps
- [ ] Pages: **Review list**, **Chat**, **Reports**

**Done when:** every starred stock has a daily signal with reasons, and 20 test questions (`docs/agent-eval.md`) are answered with numbers that match the database.

---

### Phase 6 — Deep analysis (2–3 weeks)

**Goal:** know the real health of the portfolio.

**Tasks**
- [ ] AMFI monthly MF portfolios → `mf_holding`; look-through exposure + overlap
- [ ] Risk metrics: volatility, beta, max drawdown, Sharpe
- [ ] Concentration warnings (stock > 10%, sector > 25% — configurable)
- [ ] Regular vs Direct check; SIP tracker
- [ ] Rebalancing: target vs actual, what to add/trim
- [ ] Screener + saved screens + daily match alerts
- [ ] Weekly Sunday report (Telegram summary + email + full page on site)
- [ ] Dividend tracking
- [ ] Pages: **Analysis**, **Screener**, **Rebalance**

**Done when:** the Analysis page shows real exposure, overlap and risk, and the weekly report arrives every Sunday.

---

### Phase 7+ — Add-ons (ongoing)

Pick from [§14](#14-features--add-later). Suggested order:
1. Tax center
2. Investment journal
3. Net worth + goals
4. IPO center + results calendar
5. Earnings call summaries
6. Insider / big-investor tracker
7. Backtesting / strategy lab (tune signal weights)
8. PWA + web push
9. Annual report Q&A
10. Paper trading, family view, macro panel, F&O

---

## 16. Job schedule (cron)

Two schedulers:
- **Go jobs** — one Cloud Scheduler job calls `POST /cron/tick` every 5 minutes. The Go **dispatcher** checks the IST clock (`Asia/Kolkata`) and `is_trading_day()` and runs whatever is due. Schedules live in Go code, so changing them needs no cloud setup.
- **Python jobs** — GitHub Actions cron, written in **UTC** (IST = UTC + 5:30).

### Go dispatcher (every 5-min tick)

| Job | When (IST) |
|---|---|
| Live quotes (indices, holdings, starred) + price alerts | Every tick, 9:15–15:30 on trading days |
| News + NSE/BSE filings → impact analysis → alerts | Every 3rd tick (15 min), all day |
| Morning brief | 8:30 am, trading days |
| Evening wrap | 4:00 pm, trading days |
| Broker holdings sync (Angel One) | 8:00 am + 4:30 pm, trading days |
| Send queued digest items / retry failed messages | Every tick |

### Python (GitHub Actions)

| Job | IST time | Cron (UTC) |
|---|---|---|
| Gold/silver (after IBJA AM rate) | ~12:30 pm Mon–Fri | `0 7 * * 1-5` |
| Gold/silver (after IBJA PM rate) | ~5:30 pm Mon–Fri | `0 12 * * 1-5` |
| Impact accuracy check (yesterday's predictions) | ~4:15 pm Mon–Fri | `45 10 * * 1-5` |
| NSE bhavcopy + FII/DII + gainers/losers | ~7:00 pm Mon–Fri | `30 13 * * 1-5` |
| Analytics, scores, technicals, **signals** (Go sends signal-change alerts on next tick) | ~8:00 pm Mon–Fri | `30 14 * * 1-5` |
| AMFI NAV (Go sends NAV alerts on next tick) | ~11:30 pm daily | `0 18 * * *` |
| Global indices | ~7:30 am daily | `0 2 * * *` |
| Market holiday sync (Upstox) | 1st of month | `0 3 1 * *` |
| Intraday cleanup | 6:00 am daily | `30 0 * * *` |
| Retention + archive to R2 | Sunday 2:00 am | `30 20 * * 6` |
| DB size check | Sunday 2:30 am | `0 21 * * 6` |
| Raw + upload file cleanup | Sunday 3:00 am | `30 21 * * 6` |
| Weekly `pg_dump` backup to R2 | Sunday 3:30 am | `0 22 * * 6` |
| Fundamentals refresh | Saturday 10 am | `30 4 * * 6` |
| Weekly report | Sunday 9 am | `30 3 * * 0` |
| MF portfolios (monthly) | 12th of month | `0 5 12 * *` |
| CAS / CSV import | On demand | `workflow_dispatch` from Go |

> Python jobs write results + "pending alert" rows; **only Go sends Telegram messages** (one place for dedupe, quiet hours and rate limits).
> Source file times (bhavcopy, AMFI, IBJA) are approximate — jobs retry if the file isn't published yet.

---

## 17. Data storage and database design

### 17.1 What we use and why

| Part | Choice | Cost |
|---|---|---|
| Main database | **PostgreSQL**, hosted on **Supabase** | Free plan: 500 MB DB |
| Login | Own (Go API: `app_user`, `user_session`, HttpOnly cookie — `docs/auth.md`); mail via SMTP | Free |
| Uploaded files (CAS PDFs, broker CSVs) | Supabase Storage (private bucket) | Free plan: 1 GB |
| Raw downloads + old-data archive + backups | **Cloudflare R2** (S3-compatible) | Free: 10 GB, no egress fees |
| Live quote cache | Go in-memory + `quote_latest` table | Free |
| Secrets | Google Secret Manager / GitHub Secrets | Free |

**Free vs hosted:**
- **PostgreSQL itself is open-source and free forever** — no licence fee for any use.
- **Supabase is a hosting company.** Its free plan covers this project if we stay inside the limits below. Free-plan catches: the project **pauses after ~1 week of no activity** (our daily jobs prevent this) and there are **no downloadable backups** (we make our own — §17.5).
- **No lock-in:** it's standard PostgreSQL. Moving to Neon, a VPS or our own server = `pg_dump` + restore, no code changes.

**Why PostgreSQL (Supabase) over the alternatives**

| Option | Verdict |
|---|---|
| **PostgreSQL / Supabase** | ✅ Free hosting + Storage (Auth no longer used — own auth in Go); `JSONB` for AI output; window functions for returns/moving averages; partitioning + BRIN indexes for date data; Go (`pgx` + `sqlc`) and Python (`psycopg`) both first-class |
| MySQL | Free hosting is rare now (PlanetScale dropped its free plan); no built-in auth/RLS. SQL is very similar, so MySQL experience carries over |
| MongoDB | Portfolio/transactions need relations and exact sums — SQL fits better |
| TimescaleDB | Being phased out on newer Supabase Postgres versions; plain Postgres + partitioning is enough at our size |
| SQLite | Can't be shared by Cloud Run, GitHub Actions and the website |
| Redis | Not needed — Go caches in memory (Upstash free tier if ever required) |

### 17.2 Storage map — what lives where

| Data | Where | Notes |
|---|---|---|
| Users (`app_user`), sessions, profiles, Telegram links, settings | Postgres | Per-user; server-only |
| Portfolio: accounts, transactions, lots, holdings, manual assets, starred | Postgres | Per-user (filtered by `user_id` in Go); never archived |
| Reference: instruments, MF schemes, holidays, sector map | Postgres | Shared |
| Prices, NAVs, metals, indices, FII/DII | Postgres (recent) + R2 (old, Parquet) | See retention §17.3 |
| Fundamentals, shareholding, technicals, scores, signals | Postgres | Nifty 500 + held/starred only |
| News, filings, impact analyses, impact checks | Postgres (1 year) + R2 (older) | AI output in `JSONB` |
| Alerts, message log, chats, AI usage | Postgres | Message log + chats trimmed after 6–12 months |
| Uploaded CAS / CSV | Supabase Storage (private) | Deleted after import (user can choose to keep) |
| Raw downloads (bhavcopy zip, AMFI file, IBJA page) | R2 `raw/` | Kept 90 days for re-processing |
| Old history archive | R2 `archive/` as **Parquet** | Python/pandas reads it directly when needed |
| Database backups | R2 `backups/` | Weekly `pg_dump`, keep last 8 |
| Job logs | Postgres `job_run` | Keep 90 days |

### 17.3 Size budget and retention (stay under 500 MB)

| Table group | Store everything? | What we keep in Postgres | Approx. size |
|---|---|---|---|
| `price_daily` | ❌ ~2,500 stocks × 5 yrs ≈ 3M rows (~350 MB) | **Nifty 500 + held/starred: 5 years**; all other stocks: **1 year**; older → R2 | ~80–100 MB |
| `mf_nav` | ❌ ~15,000 schemes daily ≈ 5M rows/yr | **Latest NAV for every scheme** (on `mf_scheme`) + **full history only for held/starred funds** (backfilled from mfapi.in when a fund is added) | ~10–20 MB |
| `mf_holding` | — | Last 12 months, held funds only | ~5–10 MB |
| Intraday 5-min quotes | ❌ | `quote_latest` + today's 5-min points for held/starred; **deleted next morning** | < 5 MB |
| Fundamentals, shareholding, technicals, scores, signals | — | Nifty 500 + held/starred; technicals/scores 2 years | ~30–50 MB |
| News, filings, impact | ~300 items/day | **1 year**, older → R2 | ~50–80 MB |
| Users, portfolios, alerts, chats | — | Everything (chats 12 months) | < 20 MB |
| **Total** | | | **~200–300 MB** |

**Rules**
- A stock becomes "full history" the moment any user holds or stars it — Python backfills 5 years (yfinance / R2 archive).
- Use `NUMERIC` for money and quantities (exact), `DATE`/`TIMESTAMPTZ` for time; store prices in ₹ with 2–4 decimals.
- Large date tables (`price_daily`, `news_item`) get **BRIN indexes on date** + B-tree on `(instrument_id, date)`; partition `price_daily` by year if it grows.

### 17.4 Maintenance jobs (Python, GitHub Actions)

| Job | When (IST) | Does |
|---|---|---|
| Intraday cleanup | Daily 6:00 am | Delete yesterday's 5-min points |
| Retention + archive | Sunday 2:00 am | Move rows past retention to R2 Parquet (`archive/<table>/<year>.parquet`), then delete from Postgres |
| Size check | Sunday 2:30 am | `pg_database_size()` → Telegram warning at **400 MB**, critical at **450 MB** |
| Raw file cleanup | Sunday 3:00 am | Delete R2 `raw/` files older than 90 days |
| Uploaded file cleanup | Daily | Delete imported CAS/CSV files older than 7 days (unless kept) |

### 17.5 Backups
- **Weekly `pg_dump`** (Sunday 3:30 am IST) by GitHub Action → compressed → R2 `backups/` → keep last **8** (2 months).
- **Restore test once a month** into a local Docker Postgres (documented in `docs/runbook.md`).
- Before every migration in production: an extra on-demand dump.
- Portfolio data can also be re-imported from CAS — a second safety net.

### 17.6 Growth path (if limits are reached)
1. Archive more aggressively to R2 (still free).
2. **Supabase Pro — $25/month:** 8 GB DB, daily backups, no pausing.
3. Or self-host Postgres (Docker) on Oracle Cloud Always Free (large free disk) — same schema, same code.

### 17.7 Schema (first draft)

`(U)` = per-user table with `user_id` + Row Level Security. Others are shared market data.

```text
-- Users
profile (U)           (user_id, name, risk_level, telegram_chat_id, telegram_linked_at, consent_at, created_at)
telegram_link_code (U)(code, user_id, expires_at, used_at)
notification_channel (U) (user_id, channel[telegram|email|discord|whatsapp], enabled, quiet_from, quiet_to, daily_cap, muted_until)

-- Reference
instrument            (id, isin, nse_symbol, bse_code, name, type[stock|etf|index|mf], sector, industry, mcap_bucket)
market_holiday        (date, exchange, description, source)

-- Prices & rates
price_daily           (instrument_id, date, open, high, low, close, volume, delivery_pct)
quote_latest          (instrument_id, ltp, change_pct, ts)
index_value           (index_code, date, close, change_pct)
metal_rate            (metal[gold24|gold22|silver], date, session[am|pm], rate_inr, unit, source)
fii_dii_flow          (date, fii_net, dii_net)
global_quote          (symbol, date, close, change_pct)

-- Mutual funds
mf_scheme             (scheme_code, isin, name, amc, category, plan[direct|regular], expense_ratio)
mf_nav                (scheme_code, date, nav)
mf_holding            (scheme_code, month, instrument_id, weight_pct)

-- Fundamentals, technicals, scores, signals
fundamental_annual    (instrument_id, fy, revenue, ebitda, pat, eps, total_debt, equity, cfo, published_on)
fundamental_quarterly (instrument_id, quarter, revenue, pat, eps, published_on)
shareholding          (instrument_id, quarter, promoter_pct, pledged_pct, fii_pct, dii_pct, mf_pct)
corporate_action      (instrument_id, type[split|bonus|dividend|buyback], ex_date, ratio, amount)
technical_daily       (instrument_id, date, dma50, dma200, rsi14, vol_ratio, support, resistance, trend)
score_daily           (instrument_id, date, quality, value, growth, momentum, total, red_flags jsonb)
signal_daily          (instrument_id, date, signal[buy|accumulate|hold|wait|avoid], buy_zone_low, buy_zone_high, reasons jsonb, explanation)

-- Portfolio
account (U)           (id, user_id, type[demat|mf_folio|manual], provider, label)
broker_connection (U) (id, user_id, broker, status, token_encrypted, token_expires_at, last_sync_at)
import_job (U)        (id, user_id, source[cas|csv|broker], file_path, status, summary jsonb, created_at)
transaction (U)       (id, user_id, account_id, instrument_id, date, type[buy|sell|sip|switch|dividend], qty, price, charges, amount, source)
lot (U)               (id, user_id, instrument_id, buy_txn_id, qty_open, cost, buy_date)   -- FIFO for tax
holding (U)           (user_id, account_id, instrument_id, qty, avg_cost, entry_mode[quick|detailed|import], updated_at)
asset_manual (U)      (id, user_id, type[physical_gold|sgb|fd|ppf|epf|nps|property|cash|other], label, qty, value, as_of)
portfolio_snapshot (U)(user_id, date, total_value, invested, day_pnl, xirr)
target_allocation (U) (user_id, bucket, target_pct)
star (U)              (user_id, instrument_id, target_price, note, created_at)

-- News, filings, impact
news_item             (id, source, url, title, published_at, summary, importance, sentiment, event_type, hash)
news_company          (news_id, instrument_id)
filing                (id, exchange, instrument_id, category, subject, url, published_at, summary, importance, event_type)
news_impact           (id, news_id|filing_id, instrument_id, direction, size, horizon, confidence, why jsonb,
                       already_priced_in, watch_next, action_hint, model, created_at)
impact_check          (impact_id, check_date, stock_return, index_return, excess_return, direction_correct)

-- Alerts & messages
alert_rule (U)        (id, user_id, type, instrument_id, params jsonb, severity, active)
alert_event (U)       (id, user_id, rule_id, impact_id, dedupe_key, message, severity, status[sent|queued|muted|failed], created_at, sent_at)
message_log (U)       (id, user_id, channel, kind, provider_message_id, status, created_at)

-- Agent
chat_session (U)      (id, user_id, channel[web|telegram], started_at)
chat_message (U)      (id, session_id, role, content, tool_calls jsonb, tokens_in, tokens_out, created_at)
report                (id, instrument_id, created_by, created_at, content_md, score jsonb)
ai_usage              (date, user_id, model, purpose, tokens_in, tokens_out, cost_estimate)

-- Ops
job_run               (id, job_name, started_at, finished_at, status, rows, error)
raw_blob              (id, source, fetched_at, storage_path)
```

---

## 18. AI agent design

### Rules (system prompt)
1. Always use tools to get numbers. **Never** answer a number from memory.
2. Every number shows its **date** (and source when useful).
3. If a tool has no data → say so. Don't guess.
4. Short answers by default; full report only when asked.
5. Consider the user's portfolio and risk level.
6. Opinions allowed (personal use) but always with reasons, a bear case and a confidence level.
7. Impact estimates must state direction, size, horizon and confidence — never certainty.
8. Check our own data (`get_news`) before searching the web; when web search is used, list the sources.

### Tools

| Tool | Input | Returns |
|---|---|---|
| `search_instrument` | name or symbol | matching instruments |
| `get_quote` | symbol(s) | latest price, day change, 52-week range |
| `get_price_history` | symbol, period | OHLC summary + key stats |
| `get_technicals` | symbol | DMAs, RSI, trend, support/resistance |
| `get_fundamentals` | symbol | 5-year annual + 4 quarters, ratios |
| `get_valuation` | symbol | P/E, P/B, EV/EBITDA vs peers and history, fair-value band |
| `get_shareholding` | symbol | promoter/pledge/FII/DII/MF trend |
| `get_news` | symbol / "portfolio" / "starred", days | news + filings with impact analysis |
| `get_signal` | symbol | today's signal, buy zone, reasons, track record |
| `get_portfolio` | — | holdings, MFs, values, P&L, XIRR, allocation |
| `get_portfolio_move` | date | per-holding contribution to day change |
| `get_mf` | scheme | NAV, returns, category, TER, top holdings |
| `get_exposure` | — | look-through exposure, overlap |
| `get_metal_rates` | — | gold/silver today + trend |
| `get_market_overview` | — | indices, FII/DII, breadth, global, next holiday |
| `run_screen` | filters | matching stocks |
| `web_search` *(server tool, Anthropic-run)* | query | live web results with sources — chat only, max 3 per question ([§11.6](#116-on-demand-ai-web-search-in-chat)) |
| `web_fetch` *(server tool, Anthropic-run)* | URL from results | full article text |
| `star` / `unstar` | symbol | updates review list (write) |
| `add_alert` | rule | creates an alert rule (write) |

### "Should I invest in X?" report template
1. Snapshot — price, market cap, 52-week range, **signal**, score
2. Business — what it does, segments, competitors
3. Financials — growth, margins, ROE/ROCE, debt, cash flow
4. Valuation — vs peers and history, fair-value band
5. Technicals — trend, support/resistance, buy zone
6. Ownership — promoter, pledge, institutions
7. Red flags
8. Recent news & filings with impact
9. Bull case / Bear case
10. Fit with my portfolio
11. Verdict — signal + score per factor + one-paragraph view + confidence

### Model use

| Task | Model |
|---|---|
| News/filing summary, importance, event type, company matching | Haiku |
| Impact analysis — importance 1–3 | Haiku |
| Impact analysis — importance 4–5 (results, regulatory, M&A) | Sonnet |
| Signal explanations | Haiku |
| Chat, reports, weekly review (+ web search / web fetch) | Sonnet |

---

## 19. Alert engine design

**Flow:** event → `dedupe_key` → already sent? skip → user's settings (enabled? threshold? quiet hours? daily cap?) → severity → send now or queue for next brief → log in `alert_event` + `message_log`.

### Severity

| Level | Examples | Delivery |
|---|---|---|
| **Critical** | Holding moves ≥ 5%, results filed, regulatory action, big pledge increase, auditor/CEO exit, target hit | Immediately (even in quiet hours if user allows) |
| **Normal** | Holding moves ≥ 3%, impact = medium/large, NAV drop ≥ 2%, signal change on starred | Immediately, except quiet hours |
| **Digest** | Small-impact news, starred moves, 52-week highs, dividends | Next morning/evening brief |

### Default rules (editable per user)

| Rule | Default |
|---|---|
| Holding day move | ±3% normal, ±5% critical |
| Starred day move | ±5% normal |
| Portfolio day move | ±2% normal |
| MF NAV day drop | −2% normal |
| Gold/silver day move | ±1.5% normal |
| Target price | critical |
| News impact on holding | large = critical; medium = normal; small = digest |
| News impact on starred | large/medium = normal; small = digest |
| Signal change on starred | normal |
| Quiet hours | 10:30 pm – 7:30 am |
| Daily cap (instant messages) | 20 — extra goes to brief |

### De-duplication
- Price alerts: one per instrument per threshold per day.
- News: one per story (URL hash + title similarity) per user.
- Follow-up only if the move crosses the next threshold.

---

## 20. Scoring model

Scores 0–100 per factor, **percentile rank within the sector**. Total = weighted average (weights editable).

| Factor | Inputs | Default weight |
|---|---|---|
| Quality | ROE, ROCE, debt/equity, interest coverage, CFO/PAT | 30% |
| Value | P/E, P/B, EV/EBITDA vs sector and own 5-year median | 25% |
| Growth | 3-/5-year revenue and PAT CAGR, last 4 quarters YoY | 25% |
| Momentum | Price vs 50/200 DMA, 6-/12-month return, RSI, volume trend | 20% |

### Red flags (shown separately; can force "Avoid")
- Promoter pledge > 10% or rising
- Promoter holding falling 2+ quarters
- Auditor resignation / qualified opinion
- CFO much lower than PAT for 2+ years
- Frequent equity dilution
- Debt/equity > 1.5 (non-financials)
- Very low trading volume

> Validate with backtesting before trusting scores and signals. Include delisted stocks to avoid survivorship bias.

---

## 21. Project folder structure

```text
prebell/
├── README.md
├── PROJECT_SCOPE.md              ← this file
├── .github/workflows/
│   ├── deploy-api.yml            ← build Go image → Artifact Registry → Cloud Run
│   ├── migrate.yml               ← apply db/migrations
│   ├── job-*.yml                 ← scheduled Python jobs (bhavcopy, nav, metals, analytics, weekly …)
│   └── import.yml                ← workflow_dispatch: CAS / CSV import
├── db/
│   ├── migrations/               ← SQL migrations (shared by Go + Python); new per-user FKs → app_user(id), no RLS policies
│   └── seed/                     ← holidays, sector map, index list
├── web/                          ← Angular app (Cloudflare Pages)
│   ├── angular.json
│   └── src/app/
│       ├── core/                 ← AuthService (cookie session), api client, credentials interceptor, guards, nav, theme
│       ├── layout/               ← shell (sidebar built from each route's data.nav)
│       ├── shared/               ← pipes (₹ format, % change), page header, skeleton, motion directives, theme toggle, charts
│       └── features/             ← one folder per module, each with <module>.routes.ts (see features/README.md)
│           ├── auth/             ← login, sign-up (code), forgot password
│           ├── dashboard/        ← dashboard, pre-market card
│           ├── market/           ← global search, company / index page, market status pill
│           ├── portfolio/        ← overview, holdings, add (import | manual), transactions, accounts & brokers
│           ├── mutual-funds/     ← MF holdings, fund page
│           ├── metals/           ← gold & silver
│           ├── holidays/
│           ├── review-list/      ← review list (URL /starred), star button
│           ├── news/             ← feed, news picks, impact detail, impact scorecard
│           ├── alerts/
│           ├── signals/          ← signal card (company page)
│           ├── chat/             ← agent chat (SSE)
│           ├── reports/          ← "Should I invest?" reports, weekly report
│           ├── analysis/         ← overview (exposure, risk), rebalance, screener
│           └── settings/         ← Telegram connect, AI prefs, appearance, thresholds
├── api/                          ← Go service (Cloud Run)
│   ├── go.mod
│   ├── Dockerfile
│   ├── sqlc.yaml
│   ├── cmd/server/main.go        ← config, pool, auth, dispatcher (modules.Jobs), http server
│   └── internal/
│       ├── httpapi/              ← server shell: global middleware, CORS, /healthz, /api auth group
│       ├── httpx/                ← shared HTTP helpers (JSON in/out, errors, user id, cron secret)
│       ├── modules/              ← one folder per module: routes.go, handlers, jobs.go (see modules/README.md)
│       │   ├── auth/  market/  portfolio/  review/  news/  alerts/  signals/  analysis/
│       │   ├── reports/  chat/  premarket/  briefs/  metals/  mutualfunds/  holidays/
│       │   ├── settings/  telegram/  cron/
│       │   ├── all/              ← links every module in (each registers itself)
│       │   └── modules.go, tickorder.go ← registry + the /cron/tick job order
│       ├── auth/                 ← own auth: sessions, JWE cookie, /auth/* handlers (docs/auth.md)
│       ├── db/                   ← sqlc generated code + queries/<module>.sql
│       ├── portfolio/            ← manual entry, auto-calc, FIFO lots, import commit
│       ├── market/               ← angel (quotes, holdings), calendar (trading days)
│       ├── news/                 ← rss, nse/bse announcements, dedupe, matching
│       ├── impact/               ← classify, context builder, analyse
│       ├── alerts/               ← engine, rules, dedupe, rate limiter, briefs
│       ├── telegram/             ← webhook, commands, callbacks, link codes, formatting
│       ├── channels/             ← sender interface; discord / whatsapp later
│       ├── agent/                ← tools, prompt, runner, SSE streaming
│       ├── cron/                 ← /cron/tick dispatcher + job registry
│       └── jobs/                 ← trigger Python workflows (workflow_dispatch)
├── jobs/                         ← Python (GitHub Actions)
│   ├── pyproject.toml
│   ├── adapters/                 ← nse_bhavcopy.py, amfi.py, mfapi.py, ibja.py, yfin.py, upstox_holidays.py
│   ├── importers/                ← cas.py, csv_zerodha.py, csv_groww.py, csv_upstox.py, csv_angel.py
│   ├── pipelines/                ← daily_prices.py, mf_nav.py, metals.py, fundamentals.py, shareholding.py
│   ├── analytics/                ← xirr.py, lots.py, allocation.py, exposure.py, risk.py, technicals.py,
│   │                               valuation.py, scores.py, red_flags.py, signals.py, impact_check.py
│   ├── reports/                  ← weekly_report.py
│   ├── maintenance/              ← cleanup.py, archive_to_r2.py, size_check.py, backup.py
│   └── common/                   ← db.py, r2.py, calendar.py, logging.py
└── docs/
    ├── agent-eval.md             ← test questions for the agent
    ├── data-sources.md           ← notes on each source, formats, gotchas
    ├── telegram-messages.md      ← message formats + command list
    ├── api.md                    ← Go REST endpoints
    ├── runbook.md                ← backup/restore, moving off Supabase, rotating keys
    └── decisions.md              ← why we chose what we chose
```

---

## 22. Security and privacy

- Login required; invite-only sign-up (allow-list checked in Go). Passwords: argon2id, min 10 characters; codes hashed, 15 min, 5 attempts; in-memory rate limits on login and code endpoints; generic answers never reveal whether an email exists.
- **Sessions** (`docs/auth.md`): an HttpOnly `access_token` cookie (Secure + SameSite=None + `COOKIE_DOMAIN` in prod) holding a JWE (`dir`/A256GCM) around an HS256 JWT naming `(user, session_id)`. Token 12 h, renewed inline only for a live `user_session` row and only once per copy (`min_access_iat`); the row lives 24 h from sign-in and is revoked after 4 h without a request. A database error answers 503 and never logs anyone out. The token is never in a response body or in browser storage.
- CORS allows credentials from the explicit `CORS_ORIGINS` only; state-changing requests from any other `Origin` are refused (CSRF guard). In prod the web app and the API must share a registrable domain (e.g. `app.` and `api.` of one domain), or browsers drop the cookie as third-party.
- **No browser access to the database:** RLS enabled with no policies on every public table, no grants to `anon`/`authenticated`; DB credentials only in Go (Secret Manager) and Python (GitHub Secrets). Go filters every per-user query by `user_id`.
- Broker access **read-only**; no order placement code exists. Broker tokens encrypted at rest; disconnect button deletes them.
- **Never** ask for or store broker passwords. CAS PDF password used once in memory, never stored.
- Uploaded CAS/CSV files in a private Storage bucket; delete after import (option to keep).
- Telegram webhook checks the secret-token header; bot answers only chat IDs linked to a user; link codes are one-time and expire in 10 minutes.
- Users opt in by pressing Start; `/stop` or Disconnect removes the link. Bot is private-chat only (groups disabled).
- AI prompts never include PAN, account numbers or phone numbers.
- DPDP basics: consent at sign-up, purpose-limited use, "Delete my account and data".
- All keys in Google Secret Manager (Go) / GitHub Secrets (Python, deploy). Angular only holds the public Supabase anon key. Nothing secret in the repo.
- `/cron/tick` accepts only Cloud Scheduler's OIDC token; Go deploys via Workload Identity Federation (no JSON service-account keys).
- CORS on the Go API allows only the Cloudflare Pages domain.

---

## 23. Running cost

| Item | Monthly cost |
|---|---|
| GitHub Actions, Cloudflare Pages, Supabase (PostgreSQL + Auth + Storage), Cloudflare R2 | ₹0 |
| Optional: Supabase Pro if DB > 500 MB | $25/month |
| Google Cloud Run + Cloud Scheduler (1 job) + Artifact Registry | ₹0 within free tier (budget alert at ₹100) |
| Angel One SmartAPI, Upstox API (holidays) | ₹0 |
| NSE bhavcopy, AMFI, mfapi.in, IBJA, RSS, NSE/BSE filings | ₹0 |
| **Telegram Bot API** (alerts + chat) | **₹0** |
| Email (Resend / Brevo free tier) | ₹0 |
| Optional: WhatsApp add-on | ~₹20–80 per user |
| **Claude API** | Small — mostly shared news analysis + chat; set a monthly cap (Haiku 5.5 $0.10/$0.50, Sonnet 5.5 $2/$10 per million tokens in/out) |
| **Claude web search** (chat only) | $10 per 1,000 searches — ~$6/month at 20/day; capped per user |
| Optional: fundamentals vendor | Varies |
| Optional: Zerodha Kite Connect data | ~₹500 |
| Optional: VPS if free tiers outgrown | ₹400–1,500 |

### Keeping costs low
- Price, NAV, gold and portfolio alerts are **plain code** — no AI.
- News matched to holdings/starred **in code first**; only relevant items go to AI.
- Impact analysed **once per news × company**, shared across users.
- Haiku for bulk; Sonnet only for high-importance news, reports and chat.
- Cache every AI result; never analyse the same article twice.
- Combine small alerts into briefs so messages stay useful, not noisy; daily cap per user.
- Monthly spending limits in Anthropic console + usage counters in DB.

---

## 24. Risks and how we handle them

| Risk | Handling |
|---|---|
| Free data source breaks / changes format | One adapter per source; `job_run` errors → alert to me; raw data saved |
| NSE blocks requests | Slow requests, caching, official files, broker API for live data |
| Broker CSV format changes | Parser per broker with version detection; import preview before saving |
| Broker tokens expire daily | Angel One TOTP auto-login; others show "reconnect" reminder; CAS as backup |
| Wrong data → wrong decisions | Import preview; cross-check with broker/CAMS; dates on every number |
| AI makes up numbers | Tools-only rule; agent eval list; numbers always from DB |
| Web search cost / low-quality sites | Chat-only, `max_uses: 3`, daily cap, allowed-domain list, sources shown |
| AI impact analysis wrong | Confidence levels + **accuracy scorecard**; tune by event type |
| Signals mislead | Transparent rules, track record page, backtesting before trusting |
| Telegram rate limits (1 msg/sec per chat) | Queue + rate limiter in alert engine; briefs instead of bursts |
| Bot token leak | Secret Manager only; revoke + reissue in @BotFather; webhook secret token |
| Alert fatigue | Severity levels, daily cap, quiet hours, `/mute`, digest briefs |
| Users outside family (legal) | Invite-only; re-check SEBI RA + data licensing + DPDP before opening up |
| Splits/bonus distort history | Corporate-action adjustment |
| Free tier limits hit | Budget alert; monitor usage; same Go container moves to Oracle Free / ₹500 VPS |
| Cloud Run CPU throttled after response | Do work inside the request; Cloud Tasks for long agent replies |
| Go and Python drift on shared tables | One `db/migrations/` folder; sqlc regenerates Go types; CI fails on mismatch |
| Cron late / file not ready | Retries; idempotent jobs |
| Token / key leak | Secrets only in platform stores; encrypted tokens; rotate if exposed |
| Database outgrows 500 MB | Retention + R2 archive; size alerts at 400/450 MB; Supabase Pro or self-hosted Postgres |
| Data loss (free plan has no backups) | Weekly `pg_dump` to R2, monthly restore test, re-import from CAS |
| Supabase changes free plan | Standard Postgres — dump + restore to Neon / VPS / Oracle Free |

---

## 25. Working rules for this project

1. **Build in usable slices** — use each phase daily before starting the next.
2. **Code first, AI second** — rules and calculations in code; AI summarises and explains.
3. **Adapters for every source and broker** — swapping one touches one file.
4. **Store raw, compute later.**
5. **Every job is idempotent** and logs to `job_run`.
6. **Every feature becomes an agent tool.**
7. **Go = live, Python = batch.** They share only the database; only Go sends messages.
8. **Shared analysis, per-user delivery** — analyse once, notify many.
9. **Measure the AI** — impact scorecard + signal track record.
10. **Stay on free tiers** until a real limit is hit.
11. **Track decisions** in `docs/decisions.md`.

---

## 26. Progress tracker

| Phase | Status | Started | Finished | Notes |
|---|---|---|---|---|
| P0 Setup | ✅ Done (local) | 2026-12-01 | 2026-12-01 | Local Supabase, Go API, Python jobs, Angular, Makefile. Cloud deploy (GCP, Cloudflare, GitHub) pending accounts. |
| P1 Base data, login, dashboard | ✅ Done (local) | 2026-12-01 | 2026-12-01 | 3,672 instruments, 14,486 MF schemes, 1.18M daily prices, metals, FII/DII, holidays; dashboard/company/fund/metals/holidays pages; maintenance + backup jobs. Live quotes wait for Angel One keys. |
| P2 Portfolio: import + manual | ✅ Done (local) | 2026-12-01 | 2026-12-01 | Quick/detailed/MF SIP/other-asset entry, CAS + Zerodha/Groww/Upstox/Angel imports with preview, FIFO lots, XIRR, allocation, split/bonus. Real CAS PDF still to test with the user's own statement. |
| P3 Telegram + alerts | ✅ Built (local, keys pending) | 2026-12-01 | 2026-12-01 | Built: Bot API client + webhook (`POST /telegram/webhook`, secret + `update_id` dedupe), Connect-Telegram link codes, all §10.5 commands + inline buttons, free text → `chat.Default`, alert engine (quiet hours, mute, daily cap → brief, routing, 1 msg/s/chat + 25/s, retries ×3, 24 h queue cap), evaluators (holding/starred move, targets, 52-week, portfolio move, NAV drop, gold/silver), morning/evening briefs, job-failure alerts via the outbox, Settings + Alerts pages, `make telegram-setup`. Tested against a fake Bot API; waiting on a real `TELEGRAM_BOT_TOKEN` for the one-week live check. See docs/telegram.md. |
| P4 News + impact analysis | ✅ Built (local, keys pending) | 2026-12-01 | 2026-12-01 | Built: `internal/news` (RSS ET/BS/Mint + Moneycontrol via Google News, NSE + BSE announcements, Google News per held/starred company; URL-hash + pg_trgm dedupe; name/symbol/ISIN dictionary matcher; event rules), `internal/impact` (timing rules, context builder, Haiku/Sonnet structured-output analyst via `internal/llm`, §11.2 validation, alert_event fan-out to holders/starrers + morning brief news/events), jobs `news_fetch` / `news_google` / `news_impact` / `news_brief_events` (Go) and `corporate_actions` / `shareholding` / `impact_check` (Python), News / Impact detail / Impact scorecard pages, `<app-instrument-news>`. First live run: 305 news items, 408 filings, 41 corporate actions, 44 board meetings, 2,343 shareholding rows. Waiting on `ANTHROPIC_API_KEY` for AI impact rows + the scorecard. See docs/data-sources.md (Phase 4 section). |
| P5 Starred signals + AI agent | ✅ Built (local, keys pending) | 2026-12-01 | 2026-12-01 | Built: adjusted prices (`adj_factor` + `price_daily_adj`), technicals/fundamentals/valuation/scores/signals/track-record jobs (`analytics_nightly`), signal_change alerts + brief items, Review list, `internal/llm` + agent (18 tools, web search/fetch, SSE chat, reports, Telegram responder), Chat + Reports pages, `<app-signal-card>`. Waiting on `ANTHROPIC_API_KEY` to run the 20-question eval (docs/agent-eval.md). See docs/agent.md. |
| P6 Deep analysis | ✅ Built (local, keys pending) | 2026-12-01 | 2026-12-01 | Built: `mf_portfolios` (AMC monthly disclosures: PPFAS, ICICI Pru, SBI, HDFC, Axis → `mf_holding`, ISIN-mapped, cash/debt/other buckets) + `mf_ter` (AMFI TER → `mf_scheme.expense_ratio`); `internal/analysis` (look-through exposure, overlap matrix, volatility/beta/max drawdown/Sharpe on flow-adjusted daily values, concentration warnings, Regular↔Direct twin + ₹ cost, SIP tracker, dividends, rebalance, parameterised screener SQL, add-buy-dates check); nightly `portfolio_snapshot` + backfill, daily screener "new matches" + dividend/drift notices → `alert_event`, Sunday weekly report → `brief_item` (weekly); `saved_screen` table; Analysis / Screener / Rebalance / Weekly report pages; "Add buy dates" on holding detail. Waiting on: dividend rows from Phase 4 `corporate_actions`, one real Sunday run. See docs/data-sources.md (Phase 6 section). |
| P7+ Add-ons | 🟡 In progress | 2026-12-04 | | **Built (local, migration 20261203007000 pending):** free Gemini AI provider (`AI_PROVIDER`), pre-market AI outlook 08:40 IST (Telegram + Dashboard + `/premarket`), market-wide news picks; app renamed **PreBell**. **Next:** tune signal weights — 2-yr track record shows Avoid (+4.85% avg 3M) beat Buy (+3.28%), so signals are not yet predictive. Then the §14 list. |

Status keys: ⬜ Not started · 🟨 In progress · ✅ Done · ⏸ Paused
