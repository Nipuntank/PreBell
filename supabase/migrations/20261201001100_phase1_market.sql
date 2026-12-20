-- StockAgent — Phase 1 additions (market dashboard)
-- Additive only: one column on instrument + one derived stats table.

-- Index instruments carry the code used in index_value (NIFTY50, SENSEX, BANKNIFTY, ...).
alter table public.instrument add column if not exists index_code text unique;

-- Per-instrument derived stats, recomputed by the `bhavcopy` job after each EOD load.
-- Drives top gainers/losers, 52-week highs/lows, sector heat map and the company page stats.
create table if not exists public.instrument_stat (
  instrument_id   bigint primary key references public.instrument(id) on delete cascade,
  trade_date      date not null,
  close           numeric(14,4) not null,
  prev_close      numeric(14,4),
  change_pct      numeric(8,4),
  volume          bigint,
  delivery_pct    numeric(6,2),
  high_52w        numeric(14,4),
  low_52w         numeric(14,4),
  high_52w_date   date,
  low_52w_date    date,
  history_days    integer not null default 0,     -- trading days in the 52-week window
  is_new_high_52w boolean not null default false, -- today's high reached the 52-week high
  is_new_low_52w  boolean not null default false,
  avg_volume_20d  bigint,
  return_1m       numeric(10,4),                  -- %, close vs ~1 month ago
  return_1y       numeric(10,4),                  -- %, close vs ~1 year ago
  updated_at      timestamptz not null default now()
);
create index if not exists instrument_stat_date_idx on public.instrument_stat (trade_date, change_pct);

alter table public.instrument_stat enable row level security;
create policy instrument_stat_read on public.instrument_stat for select to authenticated using (true);

-- Job-run lookups by status (failure notifier)
create index if not exists job_run_status_finished_idx on public.job_run (status, finished_at);
