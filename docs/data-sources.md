# Data sources

## Evening chain — EOD data from `/cron/tick` (`evening_chain`)

Locally there is no GitHub Actions cron, so the Go job `evening_chain` (`api/internal/evening`, registered by the
market module) runs the evening Python jobs from the 5-minute tick, in the background (`cron.Job.Async`):

```
instrument_master
for each NSE trading day not loaded yet, oldest first: bhavcopy (BHAV_DATE=day) → index_history → analytics_nightly
fii_dii, price_backfill            (after new days loaded)
amfi_nav                           (when the tracked schemes' NAV is behind)
```

- **When.** Mon–Fri from **19:30 IST**. Due compares the DB (latest bhavcopy day, latest `signal_daily` day, NAV
  date of the tracked schemes) with what should exist, so a late tick (Mac asleep at 19:30) or a machine that was
  off for days catches up on the next tick, up to 14 days back. Weekends and NSE holidays load no prices; on a
  weekday NSE holiday `amfi_nav` is tried once.
- **Retries.** Not published yet (bhavcopy `skipped`, NAV date unchanged) → the run ends `skipped` and the next
  attempt is 15 min later; at most 20 runs and 3 failed runs per evening (each failure is a `job_run` row that
  `job_failure_notifier` Telegrams to the admin).
- **Never twice.** The dispatcher does not start it while a run is in progress, and a Postgres advisory lock
  guards against a second API process. Each step is `uv run prebelljobs <job>` in `jobs/` (20 min timeout).
- **Log.** `var/api.log` gets one `evening_chain` line whenever its status changes ("up to date … next window",
  "due: …", "retry after …"); every run and step is in `job_run`.
- `alert_eval_eod` runs at 19:30 and again after every later bhavcopy load, so EOD price / 52-week alerts use the
  new closes. `index_history` and `price_backfill` drop Yahoo's partial bar for today before 16:00 IST.
- **Where.** On by default only when `APP_ENV` is local/dev/test; `EVENING_CHAIN=on|off` overrides. Production keeps
  the GitHub workflows (`phase1-market-data.yml`, `phase5-analytics.yml`). Morning / weekly Python jobs
  (`corporate_actions`, `global_quotes`, `fundamentals`, maintenance) are not part of the chain.

## Phase 6 — MF portfolios (look-through) and TER

### `mf_portfolios` → `mf_holding` (monthly, 12th)

No free consolidated source exists: AMFI's *Portfolio Disclosure* page
(amfiindia.com/online-center/portfolio-disclosure) only links out to each AMC's website, and the NSE/BSE
filings are PDFs. So each AMC has an adapter (`jobs/src/prebelljobs/adapters/amc_portfolios.py`) that finds
the month's file. All files use the SEBI table (Name of the Instrument | ISIN | Industry/Rating | Quantity |
Market value (Rs. lakh) | % to NAV). One generic parser finds the header row on each sheet. It then works
out the fund name and as-of date, and handles fractions (PPFAS/Axis/ICICI: 0.0749) as well as percents
(SBI/HDFC: 7.49).

| AMC | Discovery (free, no login) | File |
|---|---|---|
| PPFAS | GET `https://amc.ppfas.com/downloads/portfolio-disclosure/`, then pick the `href`s matching `<Month>_<dd>_<yyyy>` that end in `.xlsx` | One xlsx per scheme (`PPFCF_PPFAS_Monthly_Portfolio_Report_October_31_2026.xlsx`). The combined `.xls` is skipped, so no xlrd is needed |
| SBI | POST JSON `{"FundId":0,"PSYear":"2026","PSMonth":"October","PSFrequency":"Monthly"}` to `https://www.sbimf.com/ajaxcall/CMS/GetSchemePortfolioSheets`. The HTML that comes back links to `all-schemes-monthly-portfolio---as-on-31st-october-2026.xlsx` | One workbook (~2.6 MB) with an `Index` sheet and one sheet per scheme |
| HDFC | POST **multipart** `year=<fiscal-year start>&month=<1-12>&type=monthly` to `https://cms.hdfcfund.com/en/hdfc/api/v2/disclosures/monthfortportfolio`. Needs `Origin`/`Referer: https://www.hdfcfund.com`. www.hdfcfund.com itself returns 403 to scripts, but the CMS API does not | JSON list of one xlsx per scheme on `files.hdfcfund.com/s3fs-public/...`. Only the files for the funds we need are downloaded |
| ICICI Prudential | Predictable URL: `https://www.icicipruamc.com/blob/downloads/Files/Monthly Portfolio Disclosures/<yyyy>/<Mon>/Monthly-Portfolio-Disclosure-<Month>-<yyyy>.zip`. A HEAD request answers 404 until the month is published. The site's own listing API (`apimf.icicipruamc.com/nms/v1/downloads/files`) returns 405 to scripts | Zip (~26 MB, 150 xlsx, one per scheme). Only the members we need are parsed |
| Nippon India | GET `https://mf.nipponindiaim.com/investor-service/downloads/factsheet-portfolio-and-other-disclosures`, then pick the `href` `NIMF-MONTHLY-PORTFOLIO-<dd>-<Mon or Month>-<yy>.xls` (fortnightly files are skipped) | One consolidated workbook (~1.4 MB), one sheet per scheme. Named `.xls` but it is an xlsx, so openpyxl reads it |
| Invesco India | The site is Next.js over Sitefinity, whose public OData API lists the document library: GET `https://www.invescomutualfund.com/api/default/documents?$filter=ParentId eq cd48d007-eee8-616a-aa28-ff00007d74af and PublicationDate ge <next month> and PublicationDate lt <month after>&$orderby=PublicationDate desc&$top=50&$skip=…` (`$top` is capped at 50). The ParentId is the `completes-monthly-holding` folder | One xlsx per scheme (~100 KB). Titles are free text typed by the AMC ('Midcap', 'GOLD ETF', or a slug with a GUID tail); the newest per title wins. Titles are only hints: if a wanted fund has no file by title, every file of the month is read and the sheet's own fund name decides |
| Tata | GET `https://www.tatamutualfund.com/schemes-related/portfolio`. The Next.js HTML embeds the Drupal file list; pick the `https://www.tatamutualfund.com/system/files/<yyyy-mm>/Monthly Portfolio as on 31st October 2026….xlsx` link (half-yearly and fortnightly skipped) | One workbook (~1.8 MB), one sheet per scheme (short codes like `TGLDETF`). Header says `ISIN CODE`, the header row repeats above the debt half, subtotals end in `… TOTAL` |
| Bandhan | **Not discoverable.** bandhanmutual.com is a React app. Its CMS call (`…/encdec/investor/v1/dashboard/cms-call`, type `SCHEME_PORTFOLIOS`) goes through an API gateway that encrypts and signs request and response bodies in the browser, and the WordPress REST API behind it (`cmsnew.bandhanmutual.com/wp-json`) answers 401 | Pass the URL with `--file bandhan=<url>`, copied from bandhanmutual.com → Statutory Disclosures → Scheme Portfolios → Monthly |
| Axis | **Not discoverable.** The file URL carries a random hash (`/1/5/464/560/3622/4645/Final_Monthly_Portfolio_31_10_2026_53a599066b.xlsx`). The listing API `POST https://www.axismf.com/cms/get-scheme-documents` (`{"sdType":"yearMonthSchemeDocs","sdID":"sdMonthSchemePortfolio","year":"2026","month":"October","schemeCode":"Consolidated"}`) needs a session bearer token from an encrypted init handshake, and returns 403 without it | Consolidated xlsx, one sheet per scheme. It parses fine: pass the URL with `--file axis=<url>`, copied from axismf.com → Statutory Disclosures → 8. Portfolios |

Not supported yet (gaps): Mirae Asset, Aditya Birla Sun Life, and every other AMC. Each needs its own
discovery function; the parser is generic. Axis and Bandhan load only with `--file`.

Parsing rules:
- **Buckets.** The ISIN is checked first. `INE…01…` is equity; `IN9…` (partly paid) is equity; `INE…25/23/26…` is REIT/InvIT (`other`); `INF…` is MF/ETF units (`other`); `IN<digit>…` is G-sec/SDL/T-bill (`debt`); other `INE…` codes (CD 16, CP 14, NCD 07/08) are `debt`. Foreign ISINs are bucketed by section (foreign equity counts as `equity` but keeps `instrument_id` null). Holdings in an "Arbitrage" section are hedged, so they go to `other`.
- **Cash.** Rows with no ISIN in TREPS / repo / net receivables / margin rows (including Axis's "Clearing Corporation of India Ltd" legs) collapse into one `Cash & equivalents` row.
- **Section headers.** ICICI's section rows carry subtotals ("Reverse Repo 95.11" above its ISIN-less legs). A row is treated as a header, not a holding, when the next row has an ISIN or the following legs add up to it exactly.
- **Skipped rows.** Covered-call and derivative rows (no ISIN), "^"/"$0.00%" weights, footnotes and the derivatives table after GRAND TOTAL are all skipped.
- **Duplicate names.** The same security name with a different ISIN (several T-bills) gets ` [ISIN]` appended, to satisfy the mf_holding primary key.
- **Bullion.** Gold/silver ETFs list the metal without an ISIN ('GOLD .995 1KG BAR - Mumbai', 'GOLD PHYSICAL - -PURITY 995', SBI's pseudo-ISIN 'Gold'). An ISIN-less line with a weight whose name says gold/silver (not futures/options/ETF/fund units) is a holding, stored as `other`. Invesco's gold ETF table has no ISIN column at all; a header without ISIN is accepted only if it also has a Quantity column, so 'Top 10 issuers' summary sheets are not read as portfolios.
- **Other layouts.** `ISIN CODE` / `MKT VAL` headers; a repeated identical header row continues the table (a different one ends it); rows ending in `TOTAL` are subtotals; Tata's interest-rate-swap notionals (pseudo-ISIN `IRSSWAP…`, outside the portfolio total) are skipped; fund names drop nested parentheticals; the 'as on' row's date wins over other dates above the header (and `31-10-26` reads as 2026).
- **Weight check.** The weight sum is checked against 95–105 for each fund. Known outliers are Axis hybrid/arbitrage funds, whose net receivables include derivative margin, and Tata's arbitrage fund (short futures legs are in the equity block).
- **Gold/silver in the look-through.** `mf_holding.asset_type` stays equity | debt | cash | other. The API (`analysis.LookThrough`) moves an `other` line to `gold`/`silver` when its name says gold/silver (bullion, or the ETF units a FoF holds: 'SBI Gold ETF', 'ICICI Prudential Silver ETF'), or when the fund itself is a gold/silver fund. So gold/silver ETFs and FoFs show as Gold / Silver on the Analysis page.

Scheme mapping: `norm_fund_key` lower-cases the name and strips parentheticals ("(erstwhile Bluechip Fund)"),
plan/option words and punctuation, and maps "&" to "and". An alias table handles renames (`bluechip → largecap`).
Every active `mf_scheme` row with the same key in the same AMC gets the same rows, i.e. all plans and options.
Rows are written only for `tracked_scheme`, `--scheme-codes` (expanded to sibling plans) or `--all`.
Writes are idempotent: delete+insert per (scheme_code, as_of_month).
Retention: rows older than 12 months are deleted, and so are rows of schemes neither tracked nor loaded in
the current run.
Raw files are cached under `var/raw/amc_portfolio/<amc>/<month>/` with `raw_blob` rows.

```
cd jobs
uv run prebelljobs mf_portfolios                                   # tracked funds, previous month (falls back one)
uv run prebelljobs mf_portfolios --month 2026-10 --scheme-codes 122639,120586
uv run prebelljobs mf_portfolios --file "axis=https://www.axismf.com/…/Final_Monthly_Portfolio_31_10_2026_….xlsx"
uv run prebelljobs mf_portfolios --file "bandhan=https://…/<monthly portfolio file>.xlsx"
uv run prebelljobs mf_portfolios --all --amc ppfas,sbi,hdfc,icici,nippon,tata  # testing: every mapped scheme
```

### `mf_ter` → `mf_scheme.expense_ratio`

Source: AMFI *TER of MF Schemes* (amfiindia.com/ter-of-mf-schemes). The page is backed by
`GET https://www.amfiindia.com/api/populate-te-rdata-revised?MF_ID=All&Month=MM-YYYY&strCat=-1&strType=-1`.
The JSON is paged at 100 rows (~61k rows a month). Adding `&excel=true` returns the whole month as one xlsx
(~4 MB), and the job uses that.
There is one row per scheme **per day**, with Regular-plan and Direct-plan BER, brokerage, transaction
cost, statutory levies and Total TER. The job keeps the latest day for each scheme.
The month list is at `/api/populate-ter-month?year=2026-2027`.
The file has no AMFI scheme code, only the NSDL code (`HDFC/O/E/FCF/94/12/0002`) and the scheme name, which
matches `mf_scheme.name`. Matching tries the exact name first, then `norm_fund_key`. When a name exists in
several AMCs, the AMC is inferred from the NSDL prefix.
Direct-plan schemes get `Direct Plan - Total TER`; regular-plan schemes get `Regular Plan - Total TER`.
Per-AMC TER files are not needed.
Coverage (Nov 2026): 99% of live schemes (NAV in the last 15 days). The ~5k stale or closed-ended codes
in `mf_scheme` have no TER.

```
uv run prebelljobs mf_ter                 # current month, falls back to previous
uv run prebelljobs mf_ter --month 2026-10
```

## Phase 4 — News, filings, corporate actions, shareholding

Confirmed working on 2026-12-01 from a home connection with a normal desktop-browser User-Agent.
Code: `api/internal/news/` (Go, every 15 min) and `jobs/src/prebelljobs/pipelines/corporate_actions.py` (Python, daily/weekly).

### RSS feeds (`news_fetch`, every 15 min, conditional GET with ETag / Last-Modified)

| Key (`news_source_state`) | `news_item.source` | URL | Items | Notes |
|---|---|---|---|---|
| `rss:et_markets` | `et_markets` | https://economictimes.indiatimes.com/markets/rssfeeds/1977021501.cms | 50 | ~⅔ are auto-generated "X Share Price Highlights / Live Updates" pages — dropped by `junkTitle` |
| `rss:et_stocks` | `et_markets` | https://economictimes.indiatimes.com/markets/stocks/rssfeeds/2146842.cms | 50 | Overlaps `et_markets` heavily (URL dedupe) |
| `rss:bs_markets` | `bs` | https://www.business-standard.com/rss/markets-106.rss | 35 | |
| `rss:bs_companies` | `bs` | https://www.business-standard.com/rss/companies-101.rss | 35 | |
| `rss:mint_markets` | `mint` | https://www.livemint.com/rss/markets | 35 | |
| `rss:mint_companies` | `mint` | https://www.livemint.com/rss/companies | 35 | |
| `rss:moneycontrol` | `moneycontrol` | Google News search `site:moneycontrol.com stocks when:1d` | 100 | **Moneycontrol's own `/rss/*.xml` feeds return 403 (Akamai) to non-browser clients** — read through Google News instead. Links are `news.google.com/rss/articles/...` redirects. |

Google News titles end in ` - Publisher`; the parser splits that into `news_item.publisher`. Descriptions in
Google feeds are just the title again as HTML, so they are dropped.

### Google News per company (`news_google`, every 15 min at :05–:10)

`https://news.google.com/rss/search?q="<core name>" share OR stock when:2d&hl=en-IN&gl=IN&ceid=IN:en`

- Only stocks someone **holds or starred**; at most **8 companies per run**, each at most every **45 min**
  (`news_source_state` key `gnews:<instrument_id>`), first 25 results, 0.7 s between requests.
- A result is kept only when its headline names that company (dictionary match, or the company's
  distinctive first word) and no *other* company — "ITC Hotels ..." from the ITC query is not linked to ITC.
- Posts from Facebook / YouTube / Instagram / X / LinkedIn are skipped.

### NSE corporate announcements (`news_fetch`)

- `GET https://www.nseindia.in/api/corporate-announcements?index=equities` (latest 20) with Referer
  `/companies-listing/corporate-filings-announcements`, after a homepage warm-up for cookies (the homepage
  itself answers 403 but still sets them). If all 20 are new, the job also reads
  `&from_date=DD-MM-YYYY&to_date=DD-MM-YYYY` for yesterday + today (≈ 400 rows, 600 KB).
- Fields used: `seq_id` (→ `filing.exchange_ref`), `symbol`, `sm_isin`, `sm_name`, `desc` (category),
  `attchmntText` (shortened into the subject), `voiceSummary` (NSE's own summary, → `filing.body`),
  `attchmntFile` (PDF), `sort_date` (IST).
- Matching: ISIN, then NSE symbol (406 of 407 matched on the first run).

### BSE corporate announcements (`news_fetch`)

- `GET https://api.bseindia.com/BseIndiaAPI/api/AnnSubCategoryGetData/w?pageno=1&strCat=-1&strPrevDate=YYYYMMDD&strScrip=&strSearch=P&strToDate=YYYYMMDD&strType=C&subcategory=-1`
  with Referer/Origin `https://www.bseindia.com`.
- **Unreliable for scripts:** BSE's Akamai front answers `403 Access Denied` or an empty `{}` depending on
  network/time; when it does answer, page 1 holds the latest rows. Status is recorded in
  `news_source_state` (`http_403`, `empty_response`); it is never treated as a job failure. We do not try to
  get around the bot protection. Dual-listed companies file the same text on NSE, which is the primary source.
- No ISIN in the response and most instruments have no `bse_code` yet, so BSE rows match by scrip code,
  else by the filed company name (accepted only when it names exactly one company).
- A BSE filing for an instrument that has an NSE filing of the same event type within ±1 day does not alert.
- Attachments: `https://www.bseindia.com/xml-data/corpfiling/AttachLive/<ATTACHMENTNAME>`.

### NSE corporate actions + board meetings (`corporate_actions`, Python, 06:30 IST Mon–Fri)

- `GET /api/corporates-corporateActions?index=equities&from_date=…&to_date=…` (ex-dates 14 days back → 60 ahead).
  `subject` strings parsed into `corporate_action` with Phase 2's **"old : new"** ratio convention:
  - `Face Value Split (Sub-Division) - From Rs 10/- Per Share To Rs 2/- Per Share` → split (1, 5)
  - `Bonus 1:2` (1 new for 2 held) → bonus (2, 1); `Rights 5:12 @ Premium Rs 855/-` → rights (12, 5), amount = premium
  - `Interim Dividend - Rs 2 Per Share / Special Dividend - Rs 3 Per Share` → one dividend row, amount 5
  - `Distribution - Rs 1.625 Per Unit Consists Of …` (REIT/InvIT) → dividend 1.625; `Buy Back` → buyback; `Interest Payment` skipped
  - Rows already applied to holdings (`applied_at` set) keep their ratios on re-runs.
- `GET /api/corporate-board-meetings?index=equities&from_date=today&to_date=+45d` → `filing` rows with
  `category='board_meeting_scheduled'`, `event_date` = meeting date, `exchange_ref='BM:<SYMBOL>:<date>'`, already
  `processed_at` so they never alert by themselves. Read them through the view **`upcoming_corporate_event`**
  (company page "upcoming" list, morning brief "Board meeting today" via `news_brief_events`).
- Raw JSON saved under `var/raw/nse_corporate_actions/` and `var/raw/nse_board_meetings/`.

### Shareholding (`shareholding`, Python, Saturday 11:00 IST)

- `GET /api/corporate-share-holdings-master?index=equities` (≈ 2,400 rows, 2.5 MB): `pr_and_prgrp` = promoter %,
  `public_val` = public %, `date` = quarter end (e.g. `30-SEP-2026`). Matched by ISIN/symbol.
- `GET /api/corporate-pledgedata?index=equities` (≈ 1,560 rows): `percPromoterShares` = % of promoter holding
  pledged → `shareholding.pledged_pct`. The pledge list has **no symbol or ISIN**: matched on normalised company
  name + quarter (1,403 of 2,343 on the first run).
- **FII / DII / MF percentages are not in NSE's master list** (they are only in each company's XBRL
  shareholding filing). `fii_pct`, `dii_pct`, `mf_pct` stay null until an XBRL parser is added.

### Gotchas

- Everything NSE lives on `www.nseindia.in` now (`nseindia.com` API calls redirect there); archives stay on
  `nsearchives.nseindia.com`/`nsearchives.nseindia.in`.
- Feed times: ET/BS/Mint use RFC 1123 with `+0530`; Google uses `GMT`. Stored as `timestamptz`.
- De-duplication: URL hash (tracking params, `m.` host, fragments removed) **and** pg_trgm `similarity(title) ≥ 0.6`
  within ±2 days **about the same companies** (or the identical headline). Without the company condition, template
  headlines ("<Company> Share Price Highlights") collapsed into one story.
