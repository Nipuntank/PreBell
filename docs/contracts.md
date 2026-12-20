# Cross-phase contracts

Rules every phase follows so parallel work fits together.

## 1. Alerts outbox — `alert_event`
- **Any phase** (Go or Python) creates a notification by INSERTing one row per user:
  `user_id, kind, severity ('critical'|'normal'|'digest'), dedupe_key, message, payload, instrument_id/scheme_code, impact_id, status='queued'`.
  Use `on conflict (user_id, dedupe_key) do nothing` — the unique key is the dedupe.
- `message` = plain text fallback. `payload` = `{"title", "lines": [...], "buttons": [{"text","action"}], "url"}`; the Phase 3 formatter renders it for Telegram.
  `title`/`lines` are plain text (the formatter escapes them; the severity icon is added for you). Optional `html`: a
  pre-rendered Telegram-HTML body (the producer escapes its own text and stays under 4,096 chars) sent instead of title + lines
  — used by the pre-market outlook (kind `premarket`); `title` stays the plain digest line. Button `action`: `more:SYM` or `report:SYM` (Full analysis → agent), `mute:SYM` (mute 1 day), `unstar:SYM`, `star:SYM`, `url:/path` or `url:https://…` (link), `open:SYM` (company page). `url` adds an "Open on website" button. Details: docs/telegram.md.
- **Only the Phase 3 alert engine sends.** It applies channel settings, quiet hours, daily cap, mute, digest routing, rate limits; sets `status` to sent / muted / digested / failed and `sent_at`.
- Severity rules: §19 of PROJECT_SCOPE.md.

## 2. Briefs — `brief_item`
- Producers add sections for the morning (8:30 IST), evening (16:00 IST) and weekly (Sunday) briefs. `user_id null` = market-wide item for everyone.
- Phase 3 assembles and sends briefs; Phase 6 adds the weekly portfolio sections; Phase 4 adds news; Phase 5 adds signals.

## 3. Chat — `api/internal/chat`
- Phase 5 implements `chat.Responder` and sets `chat.Default` in an `init()`.
- Phase 3's Telegram webhook sends free text to `chat.Default.Reply(...)` (or answers "AI agent not configured" when nil). The web chat page (Phase 5) uses the same responder.

## 4. Ownership
| Phase | Go | Python | Angular module (routes file) | Migration prefix | Dev ports |
|---|---|---|---|---|---|
| 3 Telegram + alerts | `internal/telegram`, `internal/alerts`, `internal/briefs`, `internal/modules/{alerts,briefs,settings,telegram}/` | — | `features/{alerts,settings}/` (`alerts.routes.ts`, `settings.routes.ts`) | `20261201003100`+ | api 8084 |
| 4 News + impact | `internal/news`, `internal/impact`, `internal/modules/news/` | `pipelines/corporate_actions.py`, `analytics/impact_check.py` | `features/news/` (`news.routes.ts`) | `20261201004xxx` | api 8085 |
| 5 Signals + agent | `internal/agent`, `internal/llm` (shared AI client: Claude or Gemini), `internal/modules/{signals,chat,reports,review}/` | `analytics/{technicals,valuation,scores,signals,adjust}.py` | `features/{chat,reports,signals}/` (`chat.routes.ts`, `reports.routes.ts`), and takes over `features/review-list/` (URL `/starred`) | `20261201005xxx` | api 8086 |
| 6 Deep analysis | `internal/analysis`, `internal/modules/{analysis,reports}/` | `analytics/{exposure,risk,mf_portfolios,ter}.py`, `pipelines/mf_portfolios.py` | `features/analysis/{overview,rebalance,screener}/` (`analysis.routes.ts`), `features/reports/weekly-report.ts` | `20261201006xxx` | api 8087 |
| 7 Pre-market + news picks | `internal/premarket`, `internal/newspicks`, `internal/modules/premarket/`, `internal/modules/news/picks.go`, `internal/modules/settings/prefs.go` (+ `/premarket` in the bot) | — (picks are `news_impact` rows, so `analytics/impact_check.py` scores them) | `features/dashboard/premarket-card.ts`, `features/news/news-picks.ts`, `features/settings/ai-prefs.ts` | `20261203007xxx` | api 8092 |

- The web app is one folder per module (`web/src/app/features/<module>/` with `<module>.routes.ts`); the per-phase route files are gone. See `web/src/app/features/README.md`.
- Shared Go AI client lives in `internal/llm` (Phase 5 creates it first thing; Phase 4 may create it if absent — whoever is first, the other reuses it; keep it minimal: `New()`, `Complete(ctx, model, system, user, maxTokens)` + JSON helper + usage logging into `ai_usage`).
- New per-user foreign keys reference `public.app_user(id)`. Never add RLS policies (RLS stays on, no policies).
- The Go API is one folder per module too: `api/internal/modules/<module>/` (`routes.go`, handlers, `jobs.go`), mirroring the web modules. See `api/internal/modules/README.md`.
- sqlc queries: `api/internal/db/queries/<module>.sql` (one generated `db` package); query names have no phase prefix.
