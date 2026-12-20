-- StockAgent — shared market data (Phase 1)

-- Instruments: NSE/BSE stocks, ETFs, indices (mutual funds live in mf_scheme)
create table public.instrument (
  id             bigint generated always as identity primary key,
  isin           text unique,                       -- null for indices
  nse_symbol     text unique,
  bse_code       text unique,
  name           text not null,
  kind           text not null check (kind in ('stock','etf','index','sgb','reit','invit')),
  series         text,                              -- NSE series, e.g. EQ, BE
  sector         text,
  industry       text,
  mcap_bucket    text check (mcap_bucket in ('large','mid','small','micro')),
  is_nifty500    boolean not null default false,
  angel_token    text,                              -- Angel One SmartAPI symbol token
  yahoo_symbol   text,                              -- e.g. INFY.NS, ^NSEI
  is_active      boolean not null default true,
  created_at     timestamptz not null default now(),
  updated_at     timestamptz not null default now()
);
create index instrument_name_trgm on public.instrument using gin (name gin_trgm_ops);
create index instrument_symbol_trgm on public.instrument using gin (nse_symbol gin_trgm_ops);
create trigger instrument_updated_at before update on public.instrument
  for each row execute function public.set_updated_at();

-- Market holidays (NSE yearly list + Upstox sync)
create table public.market_holiday (
  exchange     text not null check (exchange in ('NSE','BSE','MCX')),
  holiday_date date not null,
  description  text not null,
  segment      text not null default 'equity',      -- equity | commodity | currency
  is_special_session boolean not null default false, -- e.g. Muhurat trading (market OPEN)
  source       text not null check (source in ('nse_list','bse_list','upstox_api','manual')),
  primary key (exchange, segment, holiday_date)
);

-- End-of-day prices (bhavcopy). Retention: Nifty 500 + tracked = 5y, others 1y (see §17.3)
create table public.price_daily (
  instrument_id  bigint not null references public.instrument(id) on delete cascade,
  trade_date     date not null,
  open           numeric(14,4),
  high           numeric(14,4),
  low            numeric(14,4),
  close          numeric(14,4) not null,
  prev_close     numeric(14,4),
  volume         bigint,
  delivery_pct   numeric(6,2),
  source         text not null default 'nse_bhavcopy',
  primary key (instrument_id, trade_date)
);
create index price_daily_date_brin on public.price_daily using brin (trade_date);

-- Latest live quote (Go, every 5 min in market hours)
create table public.quote_latest (
  instrument_id  bigint primary key references public.instrument(id) on delete cascade,
  ltp            numeric(14,4) not null,
  change_abs     numeric(14,4),
  change_pct     numeric(8,4),
  day_open       numeric(14,4),
  day_high       numeric(14,4),
  day_low        numeric(14,4),
  prev_close     numeric(14,4),
  volume         bigint,
  quoted_at      timestamptz not null,
  source         text not null default 'angel'
);

-- Today's 5-minute points for tracked instruments (deleted next morning)
create table public.quote_intraday (
  instrument_id  bigint not null references public.instrument(id) on delete cascade,
  quoted_at      timestamptz not null,
  ltp            numeric(14,4) not null,
  primary key (instrument_id, quoted_at)
);

-- Index levels (daily close; live level comes via quote_latest on the index instrument)
create table public.index_value (
  index_code   text not null,           -- NIFTY50, SENSEX, BANKNIFTY, NIFTYMIDCAP100, INDIAVIX, NIFTY500TRI ...
  trade_date   date not null,
  open         numeric(14,4),
  high         numeric(14,4),
  low          numeric(14,4),
  close        numeric(14,4) not null,
  change_pct   numeric(8,4),
  primary key (index_code, trade_date)
);

-- Gold / silver (IBJA AM & PM, MCX)
create table public.metal_rate (
  metal       text not null check (metal in ('gold_999','gold_995','gold_916','silver_999')),
  rate_date   date not null,
  session     text not null check (session in ('am','pm','mcx_close')),
  rate_inr    numeric(14,2) not null,
  unit        text not null check (unit in ('10g','1kg')),
  source      text not null check (source in ('ibja','mcx','manual')),
  fetched_at  timestamptz not null default now(),
  primary key (metal, rate_date, session, source)
);

-- FII / DII cash-market flows (₹ crore)
create table public.fii_dii_flow (
  trade_date  date primary key,
  fii_buy     numeric(14,2),
  fii_sell    numeric(14,2),
  fii_net     numeric(14,2),
  dii_buy     numeric(14,2),
  dii_sell    numeric(14,2),
  dii_net     numeric(14,2)
);

-- Global cues (Dow, Nasdaq, crude, USD/INR, US10Y, GIFT Nifty)
create table public.global_quote (
  symbol      text not null,            -- ^DJI, ^IXIC, CL=F, INR=X, ^TNX, GIFTNIFTY
  quote_date  date not null,
  close       numeric(14,4) not null,
  change_pct  numeric(8,4),
  primary key (symbol, quote_date)
);
