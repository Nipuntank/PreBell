-- StockAgent — Phase 5: adjusted prices, valuation, signal track record, agent bookkeeping.
-- Additive only. New tables keep RLS on with NO policies (only the Go API / Python jobs touch them).

-- ---------------------------------------------------------------------------------------------
-- 1. Price adjustment factors (split / bonus / demerger, + gap heuristic)
--    price_daily stays raw (bhavcopy). Every close BEFORE ex_date is multiplied by `factor`
--    (cumulative product over all later applied rows) to get a continuous series for analytics.
-- ---------------------------------------------------------------------------------------------
create table if not exists public.adj_factor (
  instrument_id        bigint not null references public.instrument(id) on delete cascade,
  ex_date              date not null,
  factor               numeric(20,10) not null check (factor > 0),  -- e.g. 1:5 split => 0.2; 1:1 bonus => 0.5
  method               text not null check (method in ('corporate_action','gap_ratio','gap_flag','manual')),
  corporate_action_id  bigint references public.corporate_action(id) on delete set null,
  applied              boolean not null default true,   -- false = flagged only (not used in the adjusted series)
  needs_review         boolean not null default false,  -- heuristic / unexplained: a human should confirm
  observed_ratio       numeric(14,6),                   -- close(ex_date) / close(prior day) actually seen in data
  note                 text,
  updated_at           timestamptz not null default now(),
  primary key (instrument_id, ex_date)
);
create index if not exists adj_factor_review_idx on public.adj_factor (needs_review) where needs_review;
alter table public.adj_factor enable row level security;
revoke all on public.adj_factor from anon, authenticated;

-- Adjusted OHLCV for analytics (per-instrument reads; the lateral is cheap with the PK above).
create or replace view public.price_daily_adj as
select p.instrument_id, p.trade_date,
       p.open  * f.k as open,
       p.high  * f.k as high,
       p.low   * f.k as low,
       p.close * f.k as close,
       case when p.volume is null then null else round(p.volume / f.k)::bigint end as volume,
       p.close as raw_close,
       f.k     as adj_factor
from public.price_daily p
cross join lateral (
  select coalesce(exp(sum(ln(a.factor))), 1)::numeric as k
  from public.adj_factor a
  where a.instrument_id = p.instrument_id and a.applied and a.ex_date > p.trade_date
) f;
revoke all on public.price_daily_adj from anon, authenticated;

-- ---------------------------------------------------------------------------------------------
-- 2. Extra fundamentals needed for §20 quality/value factors (yfinance fills them)
-- ---------------------------------------------------------------------------------------------
alter table public.fundamental_annual
  add column if not exists ebit             numeric(18,2),
  add column if not exists interest_expense numeric(18,2),
  add column if not exists cash             numeric(18,2),
  add column if not exists total_assets     numeric(18,2);

alter table public.fundamental_quarterly
  add column if not exists ebitda numeric(18,2);

-- ---------------------------------------------------------------------------------------------
-- 3. Valuation (daily): multiples vs own 5-year median and sector median, fair-value band
-- ---------------------------------------------------------------------------------------------
create table if not exists public.valuation_daily (
  instrument_id           bigint not null references public.instrument(id) on delete cascade,
  val_date                date not null,
  price                   numeric(14,4),
  mcap_cr                 numeric(18,2),
  pe                      numeric(12,4),
  pb                      numeric(12,4),
  ev_ebitda               numeric(12,4),
  pe_5y_median            numeric(12,4),
  pb_5y_median            numeric(12,4),
  ev_ebitda_5y_median     numeric(12,4),
  sector_pe_median        numeric(12,4),
  sector_pb_median        numeric(12,4),
  sector_ev_ebitda_median numeric(12,4),
  fair_low                numeric(14,4),
  fair_mid                numeric(14,4),
  fair_high               numeric(14,4),
  basis                   jsonb not null default '{}'::jsonb,   -- which multiples/anchors fed the band
  primary key (instrument_id, val_date)
);
create index if not exists valuation_daily_date_idx on public.valuation_daily (val_date);
alter table public.valuation_daily enable row level security;
revoke all on public.valuation_daily from anon, authenticated;

-- ---------------------------------------------------------------------------------------------
-- 4. Signals: a few denormalised columns for the review list + track record
-- ---------------------------------------------------------------------------------------------
alter table public.signal_daily
  add column if not exists prev_signal  text check (prev_signal in ('buy','accumulate','hold','wait','avoid')),
  add column if not exists score_total  numeric(5,2),
  add column if not exists price        numeric(14,4),
  add column if not exists is_backfill  boolean not null default false,  -- computed point-in-time for history
  add column if not exists explained_at timestamptz,
  add column if not exists computed_at  timestamptz not null default now();
create index if not exists signal_daily_date_idx on public.signal_daily (signal_date, signal);

-- Paper result after each signal (forward returns from the signal-day close, adjusted prices).
create table if not exists public.signal_outcome (
  instrument_id  bigint not null references public.instrument(id) on delete cascade,
  signal_date    date not null,
  signal         text not null check (signal in ('buy','accumulate','hold','wait','avoid')),
  entry_close    numeric(14,4) not null,
  ret_1m         numeric(10,4),   -- % stock return after ~21 trading days
  ret_3m         numeric(10,4),
  ret_6m         numeric(10,4),
  ret_12m        numeric(10,4),
  bench_1m       numeric(10,4),   -- % Nifty 50 over the same window
  bench_3m       numeric(10,4),
  bench_6m       numeric(10,4),
  bench_12m      numeric(10,4),
  updated_at     timestamptz not null default now(),
  primary key (instrument_id, signal_date),
  foreign key (instrument_id, signal_date) references public.signal_daily(instrument_id, signal_date) on delete cascade
);
create index if not exists signal_outcome_signal_idx on public.signal_outcome (signal, signal_date);
alter table public.signal_outcome enable row level security;
revoke all on public.signal_outcome from anon, authenticated;

-- Editable weights / thresholds (key 'signal_weights', 'score_weights'); code defaults when absent.
create table if not exists public.analytics_config (
  key         text primary key,
  value       jsonb not null,
  updated_at  timestamptz not null default now()
);
alter table public.analytics_config enable row level security;
revoke all on public.analytics_config from anon, authenticated;

-- ---------------------------------------------------------------------------------------------
-- 5. Agent bookkeeping
-- ---------------------------------------------------------------------------------------------
alter table public.chat_session
  add column if not exists title      text,
  add column if not exists updated_at timestamptz not null default now();
create index if not exists chat_session_user_idx on public.chat_session (user_id, updated_at desc);

alter table public.report
  add column if not exists status      text not null default 'done' check (status in ('queued','running','done','failed')),
  add column if not exists title       text,
  add column if not exists signal      text,
  add column if not exists model       text,
  add column if not exists error       text,
  add column if not exists cost_usd    numeric(10,4),
  add column if not exists finished_at timestamptz;
create index if not exists report_user_idx on public.report (created_by, created_at desc);

alter table public.ai_usage
  add column if not exists web_fetches integer not null default 0,
  add column if not exists created_at  timestamptz not null default now();
