-- StockAgent — per-user portfolio (Phase 2) + starred list (Phase 1)
-- Every row belongs to one user; RLS in 20261201000800_rls.sql.
-- A position is either an exchange instrument (instrument_id) or a mutual fund (scheme_code).

create table public.account (
  id            bigint generated always as identity primary key,
  user_id       uuid not null references auth.users(id) on delete cascade,
  kind          text not null check (kind in ('demat','mf_folio','manual')),
  provider      text not null,                    -- zerodha | groww | upstox | angel | cams | kfintech | nsdl | cdsl | manual ...
  label         text not null,
  external_ref_masked text,                       -- e.g. 'XXXX1234' (never full DP id / folio)
  created_at    timestamptz not null default now(),
  unique (user_id, provider, label)
);
create index account_user_idx on public.account (user_id);

create table public.broker_connection (
  id               bigint generated always as identity primary key,
  user_id          uuid not null references auth.users(id) on delete cascade,
  broker           text not null check (broker in ('angel','upstox','zerodha','fyers','dhan')),
  account_id       bigint references public.account(id) on delete set null,
  status           text not null default 'disconnected'
                     check (status in ('connected','expired','disconnected','error')),
  token_encrypted  bytea,                         -- AES-GCM, key in Secret Manager / .env
  token_expires_at timestamptz,
  last_sync_at     timestamptz,
  last_error       text,
  created_at       timestamptz not null default now(),
  updated_at       timestamptz not null default now(),
  unique (user_id, broker)
);
create trigger broker_connection_updated_at before update on public.broker_connection
  for each row execute function public.set_updated_at();

create table public.import_job (
  id            bigint generated always as identity primary key,
  user_id       uuid not null references auth.users(id) on delete cascade,
  source        text not null check (source in
                  ('cas_pdf','csv_zerodha','csv_groww','csv_upstox','csv_angel','broker_angel')),
  storage_path  text,                             -- uploaded file (deleted after import)
  status        text not null default 'uploaded'
                  check (status in ('uploaded','parsing','preview_ready','committed','failed','cancelled')),
  preview       jsonb,                            -- parsed rows + add/change/duplicate flags
  summary       jsonb,                            -- counts after commit
  error         text,
  created_at    timestamptz not null default now(),
  updated_at    timestamptz not null default now()
);
create index import_job_user_idx on public.import_job (user_id, created_at desc);
create trigger import_job_updated_at before update on public.import_job
  for each row execute function public.set_updated_at();

-- Transactions (detailed mode, CAS, CSV). Quick mode writes only a holding row.
create table public.portfolio_txn (
  id             bigint generated always as identity primary key,
  user_id        uuid not null references auth.users(id) on delete cascade,
  account_id     bigint not null references public.account(id) on delete cascade,
  instrument_id  bigint references public.instrument(id),
  scheme_code    integer references public.mf_scheme(scheme_code),
  txn_date       date not null,
  kind           text not null check (kind in
                   ('buy','sell','sip','redeem','switch_in','switch_out','dividend','bonus','split','opening')),
  qty            numeric(20,6) not null,          -- shares / units (positive)
  price          numeric(16,6),                   -- per share / NAV
  charges        numeric(14,2) not null default 0,
  amount         numeric(18,2),                   -- total ₹
  source         text not null check (source in ('manual','cas_pdf','csv','broker','sip_generator','corporate_action')),
  import_job_id  bigint references public.import_job(id) on delete set null,
  external_id    text,                            -- dedupe key from source
  note           text,
  created_at     timestamptz not null default now(),
  check ((instrument_id is null) <> (scheme_code is null)),
  unique (account_id, external_id)
);
create index portfolio_txn_user_idx on public.portfolio_txn (user_id, txn_date);

-- FIFO tax lots (open quantity per buy)
create table public.lot (
  id             bigint generated always as identity primary key,
  user_id        uuid not null references auth.users(id) on delete cascade,
  account_id     bigint not null references public.account(id) on delete cascade,
  instrument_id  bigint references public.instrument(id),
  scheme_code    integer references public.mf_scheme(scheme_code),
  buy_txn_id     bigint references public.portfolio_txn(id) on delete cascade,
  buy_date       date not null,
  qty_open       numeric(20,6) not null,
  cost_per_unit  numeric(16,6) not null,
  check ((instrument_id is null) <> (scheme_code is null))
);
create index lot_user_idx on public.lot (user_id);

-- Current position per account (maintained by Go after every change)
create table public.holding (
  id             bigint generated always as identity primary key,
  user_id        uuid not null references auth.users(id) on delete cascade,
  account_id     bigint not null references public.account(id) on delete cascade,
  instrument_id  bigint references public.instrument(id),
  scheme_code    integer references public.mf_scheme(scheme_code),
  qty            numeric(20,6) not null,
  avg_cost       numeric(16,6) not null,          -- weighted average per unit
  invested       numeric(18,2) generated always as (round(qty * avg_cost, 2)) stored,
  entry_mode     text not null check (entry_mode in ('quick','detailed','import')),
  updated_at     timestamptz not null default now(),
  check ((instrument_id is null) <> (scheme_code is null)),
  check (qty >= 0)
);
create unique index holding_account_instrument_uq on public.holding (account_id, instrument_id) where instrument_id is not null;
create unique index holding_account_scheme_uq on public.holding (account_id, scheme_code) where scheme_code is not null;
create index holding_user_idx on public.holding (user_id);
create trigger holding_updated_at before update on public.holding
  for each row execute function public.set_updated_at();

-- Other assets: physical gold, SGB, FD, PPF, EPF, NPS, property, cash
create table public.asset_manual (
  id          bigint generated always as identity primary key,
  user_id     uuid not null references auth.users(id) on delete cascade,
  kind        text not null check (kind in ('physical_gold','physical_silver','sgb','fd','ppf','epf','nps','property','cash','other')),
  label       text not null,
  qty         numeric(18,4),                     -- grams for metals, units for SGB
  purity      text check (purity in ('999','995','916')),
  invested    numeric(18,2),
  value       numeric(18,2),                     -- for non-market assets (FD etc.)
  as_of       date not null default current_date,
  meta        jsonb not null default '{}'::jsonb, -- e.g. FD rate, maturity date
  created_at  timestamptz not null default now(),
  updated_at  timestamptz not null default now()
);
create index asset_manual_user_idx on public.asset_manual (user_id);
create trigger asset_manual_updated_at before update on public.asset_manual
  for each row execute function public.set_updated_at();

create table public.portfolio_snapshot (
  user_id       uuid not null references auth.users(id) on delete cascade,
  snapshot_date date not null,
  total_value   numeric(18,2) not null,
  invested      numeric(18,2) not null,
  day_pnl       numeric(18,2),
  xirr          numeric(9,4),
  breakdown     jsonb not null default '{}'::jsonb,
  primary key (user_id, snapshot_date)
);

create table public.target_allocation (
  user_id     uuid not null references auth.users(id) on delete cascade,
  bucket      text not null,                     -- equity | debt | gold | cash | <sector>
  target_pct  numeric(6,2) not null check (target_pct between 0 and 100),
  primary key (user_id, bucket)
);

-- Starred review list (stocks/ETFs or mutual funds)
create table public.star (
  id             bigint generated always as identity primary key,
  user_id        uuid not null references auth.users(id) on delete cascade,
  instrument_id  bigint references public.instrument(id) on delete cascade,
  scheme_code    integer references public.mf_scheme(scheme_code) on delete cascade,
  target_price   numeric(14,4),
  note           text,
  created_at     timestamptz not null default now(),
  check ((instrument_id is null) <> (scheme_code is null))
);
create unique index star_user_instrument_uq on public.star (user_id, instrument_id) where instrument_id is not null;
create unique index star_user_scheme_uq on public.star (user_id, scheme_code) where scheme_code is not null;

-- What the data jobs must keep full history for (any user holds or stars it, or Nifty 500)
create view public.tracked_instrument as
  select id as instrument_id, 'nifty500'::text as reason from public.instrument where is_nifty500
  union
  select distinct instrument_id, 'held' from public.holding where instrument_id is not null and qty > 0
  union
  select distinct instrument_id, 'starred' from public.star where instrument_id is not null;

create view public.tracked_scheme as
  select distinct scheme_code, 'held'::text as reason from public.holding where scheme_code is not null and qty > 0
  union
  select distinct scheme_code, 'starred' from public.star where scheme_code is not null;
