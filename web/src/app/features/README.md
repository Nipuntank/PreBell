# Feature modules

One folder per module. A module owns its screens, its widgets, its API calls and its types.

| Module | URLs | What's in it |
|---|---|---|
| `auth/` | `/login`, `/signup`, `/forgot` | Sign-in screens and their widgets (auth card, brand chart, code input, password field). Outside the shell, `guestGuard`. |
| `dashboard/` | `/dashboard` | Dashboard, Top stories news carousel (`news-carousel.ts`, uses `shared/carousel`), pre-market card. |
| `market/` | `/company/:symbol?tab=` | Company / index page: plain top row (name + tags, Bookmark right), tabs Overview · Chart · Financials · Signals · News · Events (`company-overview` incl. Key stats with the 52-week range bar, `price-chart` with the Groww-style price block in its top-left corner: price, 1D + range change, hover = that day, `company-financials`, `company-events`; `company-position` = Groww-style "Your holding" card under the Overview chart (owned only; qty/avg · value/P&L, divider, ₹ coin + Today chip), maths in `position.ts`), global search (used by the shell), market status pill. |
| `portfolio/` | `/portfolio`, `/holdings`, `/holdings/:id`, `/transactions`, `/add-portfolio`, `/accounts?account=` | Overview, holdings = the **Stocks** page at `/holdings` (every non-mutual-fund holding: stocks, ETFs, SGBs, REITs/InvITs — funds live on `/mutual-funds`; "STOCKS (n) ▾" scope = All stocks / Shares / ETFs, shown only when both kinds are held; "% of portfolio" stays the share of the whole portfolio incl. funds; empty state links to `/mutual-funds` when only funds are held) (Groww-style summary card `p2-holdings-summary` in `holdings-summary.ts`, shared with Mutual funds; menu rows = `menu-row.ts`; pure sort / weight / CSV helpers in `holdings-rows.ts`: current value, round eye / analysis / ⋮ (import, add stock, activity log, Download CSV of the listed rows) buttons, dashed divider, 1D returns · Total returns · Invested; under it "Sort ⇅" menu + search icon and the "<> Returns (%)" metric switch that cycles each card's right value, kept in localStorage `prebell.holdingsMetric`; a card / row opens the stock (`/company/SYM`) or fund (`/fund/code`) page via `holdingLink()` in `holding-actions.ts`, else `/holdings/:id`; Cards view (default: name/qty·avg | value/returns, divider, `app-rupee-coin` + LTP + 1D | % of portfolio) or Table view, choice in localStorage `prebell.holdingsView`; `holding-actions.ts` = reusable "⋮" menu per holding: edit qty & avg in place / edit transactions, add buy dates, Holding details (lots & transactions), delete — also used in `account-detail.ts`; the holding detail opens a dialog from `?action=edit|buy-dates`), transactions, add portfolio + import, accounts & brokers (master–detail: account list + broker links on the left, `account-detail.ts` with KPIs, sector mix and the account's holdings on the right; per-account maths in `account-summary.ts` + spec). `PortfolioService`. |
| `mutual-funds/` | `/mutual-funds`, `/fund/:code?tab=` | MF holdings (uses `PortfolioService`): the Holdings summary card (`portfolio/holdings-summary.ts`, "MUTUAL FUNDS (n) ▾" scope = category bucket Equity / Debt / Hybrid / Gold & silver / Other; ⋮ = add fund, import, Download CSV; 1D shows "—" when no fund has a NAV day change) + "Sort ⇅" (localStorage `prebell.mfSort`) + search (name / AMC / category) + account filter (2+ accounts) over the fund cards; every filter narrows both cards and summary; pure helpers in `fund-filters.ts` + spec. Fund page (tabs Overview · Performance · Holdings · Costs). |
| `metals/` | `/metals` | Gold & silver. |
| `holidays/` | `/holidays` | Market holidays. |
| `review-list/` | `/starred` | Review list (URL kept as `/starred`), star button. `ReviewListService`. |
| `news/` | `/news`, `/news/scorecard`, `/news/impact/:id` | Feed (tabs All · My stocks · Filings · News picks · Impact scorecard, `news-tabs.ts`; cards show a gist + "Why it matters"; 20 per page over the cursor API, `?page=N`), news picks, impact detail, impact scorecard, `<app-instrument-news>`. `NewsService`. |
| `alerts/` | `/alerts` | Alerts and alert rules. |
| `signals/` | — | `<app-signal-card>` for the company page. No routes of its own. |
| `chat/` | `/chat` | AI chat (SSE). |
| `reports/` | `/reports`, `/reports/:id`, `/weekly-report` | "Should I invest?" reports, weekly report. `ReportsService`. |
| `analysis/` | `/analysis`, `/rebalance`, `/screener` | Sub-folders `overview/`, `rebalance/`, `screener/`. `AnalysisService`. |
| `audit/` | `/activity?entity=&action=&from=&to=&q=` | Activity log: every change (written by DB triggers on `audit_log`), grouped by day, bulk changes of one transaction folded, field · before · after diffs. `AuditService`; pure helpers + spec in `audit.types.ts`. |
| `settings/` | `/settings` | Settings: appearance, Telegram connect, delivery, thresholds, AI prefs. |

## Conventions

- **Routes.** `<module>.routes.ts` exports `<MODULE>_ROUTES: Routes`. `app.routes.ts` spreads them into the Shell's
  `children` (auth routes go at the top level). Every screen uses `loadComponent`, so each one stays lazy.
  Do not switch to `loadChildren`: the sidebar reads `data.nav` from the Shell's direct children.
- **Sidebar.** A route shows in the sidebar when it has `data: { nav: { label, icon, order } }` (`core/nav.ts`).
  Lower `order` is higher in the menu; the menu is sorted by `order`, not by module.
- **API calls.** When several components in a module call the same endpoints, put them in `<module>.service.ts`
  (`providedIn: 'root'`, wraps `core/api.service.ts`). A one-off call can stay in its component.
- **Types.** Interfaces used by more than one file go in `<module>.types.ts`. Types used by only one component stay in it.
  Wire types used by several modules (`Num`, `n()`, `PricePoint`) live in `shared/api-types.ts`.
- **Errors.** Use `apiError(e, 'Could not load …')` from `core/api.service.ts` for the API's `{error}` message (the fallback
  is used when the API sent none). Show page/panel errors with `<app-error-banner [message]="error()" />`.
- **Lists.** Anything that can pass 20 rows is paged with `<app-paginator>`, 20 per page, page in the URL (`?page=N`):
  `injectClientPager(() => rows())` for loaded lists, `CursorPager` + `loadCursorPage` for cursor APIs (`shared/pagination.ts`).
  No "Load more". Reset to page 1 when a filter changes (drop `page` from the navigation, or `go(1)`).
- **Feedback.** Action results go to toasts (`NotifyService`), deletes ask through `ConfirmService`, create/edit flows open an
  `<app-form-dialog>`; dropdowns are `<app-select>`, dates `<app-date-field>`, navigation tabs `<app-tabs>`. No native
  `<select>`/date inputs, no `window.confirm`/`alert`. See `docs/design-system.md` → "Controls, forms, dialogs, feedback".
- **Form actions.** Page-level forms and long lists end with `<app-action-bar>` (`shared/action-bar.ts`, last child of the
  form/card, `[flush]="true"` inside a padded card): it sticks to the viewport bottom, status on the left, secondary then
  primary on the right. Never leave Save/Confirm at the end of a long page or left-aligned. Dialogs get the same footer
  from `<app-form-dialog>`. See `docs/design-system.md` → "Action bar".
- **Cross-module use.** Import another module's widget, service or types directly
  (e.g. `market/company.ts` uses `news/instrument-news`, `signals/signal-card`, `review-list/star-editor`).
  Whole-row links: put `[appRowLink]="link"` (`shared/row-link.ts`) on the row and keep a real `<a routerLink>` inside it.
  Anything used by two or more modules goes in `shared/` or `core/` (auth, api, interceptor, guards, nav, theme service);
  don't copy a helper into a second module. Shared catalogue (name, inputs, example): `docs/design-system.md` → "Shared
  library". Highlights: `<app-page-header>`, `<app-card-header>` (icon chip + title + `[actions]`), `<app-error-banner>`, `<app-action-bar>`,
  `<app-paginator>`, `<app-empty-state>`, `<app-skeleton>`; `shared/format.ts` (`fmtInr`, `fmtRupees`, `fmtPct`, `fmtChange`,
  `fmtSigned`, `fmtCrore`, `changeArrow`, `changeClass`, `plusSign`, `timeAgo`) + pipes `inr` `pct` `num` `change` `ago`;
  `shared/tone.ts` (`TONE_PILL`, `signalTone`, `directionTone`, …). Hide my values: chain `| mask` (`| mask:'qty'`, `'pct'`, `'prose'`) after
  `inr`/`num` on every binding of the user's own money or quantities (`shared/privacy.ts`, `core/privacy.service.ts`). `shared/index.ts` re-exports everything.
- **Design system.** Tokens, Tailwind theme and motion live in `src/styles/theme/` (see `docs/design-system.md`).
