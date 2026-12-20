-- StockAgent — fundamentals, ownership, corporate actions, technicals, scores, signals (shared)

create table public.fundamental_annual (
  instrument_id   bigint not null references public.instrument(id) on delete cascade,
  fiscal_year     integer not null,              -- FY ending year, e.g. 2026 = FY25-26
  revenue         numeric(18,2),                 -- ₹ crore
  ebitda          numeric(18,2),
  pat             numeric(18,2),
  eps             numeric(14,4),
  total_debt      numeric(18,2),
  equity          numeric(18,2),
  cfo             numeric(18,2),
  shares_out      numeric(18,2),                 -- crore shares
  published_on    date,
  source          text not null default 'yfinance',
  fetched_at      timestamptz not null default now(),
  primary key (instrument_id, fiscal_year)
);

create table public.fundamental_quarterly (
  instrument_id   bigint not null references public.instrument(id) on delete cascade,
  quarter_end     date not null,
  revenue         numeric(18,2),
  pat             numeric(18,2),
  eps             numeric(14,4),
  published_on    date,
  source          text not null default 'yfinance',
  fetched_at      timestamptz not null default now(),
  primary key (instrument_id, quarter_end)
);

create table public.shareholding (
  instrument_id   bigint not null references public.instrument(id) on delete cascade,
  quarter_end     date not null,
  promoter_pct    numeric(7,3),
  pledged_pct     numeric(7,3),                  -- % of promoter holding pledged
  fii_pct         numeric(7,3),
  dii_pct         numeric(7,3),
  mf_pct          numeric(7,3),
  public_pct      numeric(7,3),
  primary key (instrument_id, quarter_end)
);

create table public.corporate_action (
  id              bigint generated always as identity primary key,
  instrument_id   bigint not null references public.instrument(id) on delete cascade,
  kind            text not null check (kind in ('split','bonus','dividend','buyback','rights','demerger','merger')),
  ex_date         date not null,
  record_date     date,
  ratio_from      numeric(12,4),                 -- split/bonus: old : new  (e.g. 1 : 5 split => 1, 5)
  ratio_to        numeric(12,4),
  amount_per_share numeric(14,4),                -- dividend / buyback price
  description     text,
  applied_at      timestamptz,                   -- when holdings were adjusted
  unique (instrument_id, kind, ex_date)
);

create table public.technical_daily (
  instrument_id   bigint not null references public.instrument(id) on delete cascade,
  trade_date      date not null,
  dma50           numeric(14,4),
  dma200          numeric(14,4),
  rsi14           numeric(7,3),
  vol_ratio_20d   numeric(10,4),
  support         numeric(14,4),
  resistance      numeric(14,4),
  trend           text check (trend in ('up','down','sideways')),
  primary key (instrument_id, trade_date)
);

create table public.score_daily (
  instrument_id   bigint not null references public.instrument(id) on delete cascade,
  score_date      date not null,
  quality         numeric(5,2),
  value           numeric(5,2),
  growth          numeric(5,2),
  momentum        numeric(5,2),
  total           numeric(5,2),
  red_flags       jsonb not null default '[]'::jsonb,
  primary key (instrument_id, score_date)
);

create table public.signal_daily (
  instrument_id   bigint not null references public.instrument(id) on delete cascade,
  signal_date     date not null,
  signal          text not null check (signal in ('buy','accumulate','hold','wait','avoid')),
  buy_zone_low    numeric(14,4),
  buy_zone_high   numeric(14,4),
  reasons         jsonb not null default '{}'::jsonb,
  explanation     text,
  primary key (instrument_id, signal_date)
);
