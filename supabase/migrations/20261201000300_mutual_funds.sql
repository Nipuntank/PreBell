-- StockAgent — mutual funds (shared)
-- Latest NAV for every scheme lives on mf_scheme; mf_nav keeps full history only
-- for held/starred schemes (backfilled from mfapi.in when first tracked).

create table public.mf_scheme (
  scheme_code      integer primary key,         -- AMFI scheme code
  isin_growth      text unique,
  isin_reinvest    text unique,
  name             text not null,
  amc              text,
  category         text,                        -- e.g. 'Equity Scheme - Large Cap Fund'
  plan             text check (plan in ('direct','regular')),
  option_type      text check (option_type in ('growth','idcw','idcw_reinvest','bonus')),
  expense_ratio    numeric(6,3),                -- %, TER
  aum_cr           numeric(16,2),
  latest_nav       numeric(16,6),
  latest_nav_date  date,
  is_active        boolean not null default true,
  updated_at       timestamptz not null default now()
);
create index mf_scheme_name_trgm on public.mf_scheme using gin (name gin_trgm_ops);
create trigger mf_scheme_updated_at before update on public.mf_scheme
  for each row execute function public.set_updated_at();

create table public.mf_nav (
  scheme_code  integer not null references public.mf_scheme(scheme_code) on delete cascade,
  nav_date     date not null,
  nav          numeric(16,6) not null,
  primary key (scheme_code, nav_date)
);
create index mf_nav_date_brin on public.mf_nav using brin (nav_date);

-- Monthly portfolio disclosure: what each fund holds (Phase 6 look-through)
create table public.mf_holding (
  scheme_code    integer not null references public.mf_scheme(scheme_code) on delete cascade,
  as_of_month    date not null,                 -- first day of month
  instrument_id  bigint references public.instrument(id) on delete set null,
  security_name  text not null,
  isin           text,
  weight_pct     numeric(8,4) not null,
  primary key (scheme_code, as_of_month, security_name)
);
