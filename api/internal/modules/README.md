# API modules

One folder per module, mirroring the web app (`web/src/app/features/README.md`). A module owns its HTTP
routes, its handlers and its `/cron/tick` jobs. Domain logic that is bigger than a handler stays in its own
package under `internal/` (`internal/alerts`, `internal/news`, `internal/agent`, …) and the module calls it.

| Module | Routes (under `/api` unless marked public) | Jobs | Domain packages |
|---|---|---|---|
| `auth/` | public `/auth/*` (sign-up, login, refresh, logout, reset, authenticate); `GET /me` | — | `internal/auth` |
| `market/` | `/dashboard`, `/market/status`, `/instruments/search`, `/instruments/{symbol}`, `…/prices`, `…/fundamentals` | `live_quotes`, `evening_chain` (async) | `internal/market`, `internal/quotes`, `internal/evening` |
| `portfolio/` | `/portfolio/*`: overview, lookup, accounts, holdings, txns, mf + sip, assets, imports, brokers | `portfolio_corporate_actions` | `internal/portfolio`, `internal/portfoliodb`, `internal/broker`, `internal/importrun` |
| `mutualfunds/` | `/funds/{code}`, `/funds/{code}/navs`, `/funds/{code}/holdings` | — | — |
| `metals/` | `/metals` | — | — |
| `holidays/` | `/holidays` | — | `internal/market` (calendar) |
| `review/` | `/stars` (CRUD), `/review` | — | `internal/agent` |
| `news/` | `/news`, `/news/instrument/{symbol}`, `/news/impact/{id}`, `/news/scorecard`, `/news/sources`, `/news/picks` | `news_fetch`, `news_google`, `news_impact`, `news_brief_events`, `news_picks` | `internal/news`, `internal/impact`, `internal/newspicks` |
| `alerts/` | `/alerts`, `/alerts/rules` (CRUD) | `alert_eval_live`, `alert_eval_eod`, `alert_eval_nav`, `alert_eval_metals`, `alert_sender` | `internal/alerts` |
| `briefs/` | — | `brief_morning`, `brief_evening` | `internal/briefs` |
| `signals/` | `/signals/track-record`, `/signals/{symbol}`, `/signals/{symbol}/history` | `signal_explain` | `internal/agent` |
| `analysis/` | `/analysis/*` (overview, exposure, overlap, risk, warnings, cost, sips, dividends, snapshots, settings, rebalance), `/screener/*` | `p6_snapshots`, `p6_screens_notices` | `internal/analysis`, `internal/analysis/store` |
| `reports/` | `/reports`, `/reports/{id}`, `/weekly-reports/*` | `report_cleanup`, `p6_weekly_report` | `internal/agent`, `internal/analysis/store` |
| `chat/` | `/ai/status`, `/chat` (SSE), `/chat/sessions*` | — | `internal/agent`, `internal/llm`, `internal/chat` |
| `premarket/` | `/premarket/today` | `premarket_outlook` | `internal/premarket` |
| `configuration/` | `/configuration` (integration status: Telegram bot + webhook, AI provider + usage, Angel One, email), `/configuration/ai-provider` (runtime switch, stored in `analytics_config`) | — | `internal/llm`, `internal/telegram` |
| `settings/` | `/notifications/settings`, `/notifications/mute`, `/notifications/test`, `/notifications/ai-prefs` | — | `internal/alerts` |
| `telegram/` | public `POST /telegram/webhook`; `/telegram/status`, `/telegram/link-code`, `/telegram/link` | — | `internal/telegram`, `internal/telegram/bot` |
| `audit/` | `/audit` (Activity log: `?entity=&action=&from=&to=&q=&limit=&before=`, own rows only; written by DB triggers, migration `20261204007200_audit_log.sql`) | — | `internal/audit` |
| `cron/` | public `POST /cron/tick`; `/system/heartbeat` | `heartbeat`, `job_failure_notifier` | `internal/cron`, `internal/notify` |

The `p6_*` job names are historical: they are the `job_run.job_name` values the web heartbeat and old rows use,
so they are kept.

## Layout of a module

```
internal/modules/<module>/
  routes.go     package doc (routes, jobs, files), init() → modules.Register, Routes / PublicRoutes
  <topic>.go    handlers (methods on `handlers`), views, helpers
  jobs.go       Jobs(d *modules.Deps) []cron.Job, when the module has scheduled jobs
  *_test.go     tests next to the code
```

- **Registration.** `routes.go` has
  `func init() { modules.Register(modules.Module{Name: "x", API: Routes, Public: PublicRoutes, Jobs: Jobs}) }`.
  `API` routes are mounted under `/api` behind `auth.Middleware`. `Public` routes are mounted at the root and
  must guard themselves (cron secret, webhook secret). Leave out what the module does not have.
- **Handlers.** `type handlers struct{ *modules.Deps }`; `Routes` builds `s := &handlers{d}` and mounts
  `s.method`. Handler names are plain (`listAccounts`, `feed`), no prefixes. `Deps` carries `Cfg`, `Pool`, `Q`
  (sqlc), `Auth`, `Cron` and `Cal` (trading calendar), and `Now()` (IST).
- **Shared helpers** live in `internal/httpx`: `WriteJSON`, `WriteError`, `ReadJSON`, `Fail` (500 db error),
  `NotFoundOrFail`, `UserID(r)`, `CronAuthorized`, and the `Date` / `DateStr` / `Dec` / `Pct` converters.
  Error mapping specific to one module (e.g. portfolio's `apiError`) stays in that module.
- **Scoping.** Every per-user query takes `httpx.UserID(r)`; another user's row answers 404, never 403.
- **Jobs.** `Jobs` returns `[]cron.Job` (name, `Due` schedule in IST, `Run`, `Timeout`; `Async: true` for work that
  outlasts a tick: it runs in the background, still logged to `job_run`, and never overlaps itself). Every job name must be
  listed in `modules.TickOrder` (`tickorder.go`): the tick runs jobs one after another in that order, and the
  server refuses to start if a job is missing from it or listed twice.
- **Queries.** SQL goes in `internal/db/queries/<module>.sql` (or the module whose tables it reads); run
  `make sqlc`. There is one generated `db` package; query names are plain (`ListAccounts`). Never change the
  schema from here: migrations live in `supabase/migrations`.
- **Cross-module use.** Import another module's exported helper directly (`market` uses `metals.Summary`,
  `review.StarOut` and `news.Humanize`; `settings` uses `telegram.Bot` / `telegram.LinkStatus`). Import cycles
  are not allowed, so keep shared pieces small and in the module that owns them.
- **Tests.** Handler tests call the handler methods with `auth.WithUser` on the request context.
  `modtest.Pool(t)` opens the local database (skips without one) and `modtest.GetJSON` calls a handler.
  A DB test may only write rows it created (throwaway users, deleted afterwards) or work inside a transaction
  it rolls back. Jobs over all users have a test-only scope (`alerts.Engine.Only`, `Evaluator.Only`,
  `store.Store.Only`, `impact.Processor.OnlyNews/OnlyUsers`, the news module's `testOnlyNews`); use it.

## Adding a module

1. Create `internal/modules/<name>/routes.go` with the package doc, `handlers`, `init()` and `Routes`.
2. Add handlers in topic files, and `jobs.go` if it has scheduled jobs (plus their names in `modules.TickOrder`).
3. Add `_ "prebell/api/internal/modules/<name>"` to `internal/modules/all/all.go`.
4. Put its queries in `internal/db/queries/<name>.sql` and run `make sqlc`.
5. Add a row to the table above.
