-- StockAgent — Phase 6 (deep analysis). Additive only.
--
--   * mf_holding gets the extra columns the look-through needs (asset bucket, AMC-reported sector,
--     where the row came from). Rows are loaded monthly by the Python job `mf_portfolios`.
--   * saved_screen (NEW TABLE): a user's saved screener filters + "alert me on new matches".
--     Why a table: saved screens are per-user records with their own lifecycle (create / rename /
--     delete / toggle alerts) and need the previous run's matches to detect *new* matches daily.
--     No existing table holds per-user named filter sets (alert_rule is Phase 3's per-instrument
--     rules table with a different shape and sender semantics).
--   * profile.analysis_prefs: the user's concentration thresholds and risk-free rate (jsonb, so
--     adding a knob needs no migration). Defaults live in Go (internal/analysis.DefaultPrefs).
--   * Weekly reports need no table: they are brief_item rows (brief_kind='weekly'), which the
--     website reads back (docs/contracts.md §2).

alter table public.mf_holding
  add column if not exists asset_type      text not null default 'equity'
                                            check (asset_type in ('equity','debt','cash','other')),
  add column if not exists sector          text,            -- industry as the AMC reports it
  add column if not exists market_value_cr numeric(18,4),   -- ₹ crore, when the file gives it
  add column if not exists source          text,            -- adapter, e.g. 'ppfas_xls'
  add column if not exists loaded_at       timestamptz not null default now();

create index if not exists mf_holding_instrument_idx on public.mf_holding (instrument_id) where instrument_id is not null;
create index if not exists mf_holding_month_idx on public.mf_holding (as_of_month);

create table if not exists public.saved_screen (
  id              bigint generated always as identity primary key,
  user_id         uuid not null references public.app_user(id) on delete cascade,
  name            text not null check (length(name) between 1 and 80),
  filters         jsonb not null default '[]'::jsonb,   -- [{"field":"pe","op":"lte","value":25}, ...]
  sort            text,                                 -- e.g. 'mcap_desc'
  alerts_enabled  boolean not null default false,
  last_match_ids  bigint[] not null default '{}',       -- instrument ids matched on the last daily run
  last_run_at     timestamptz,
  created_at      timestamptz not null default now(),
  updated_at      timestamptz not null default now(),
  unique (user_id, name)
);
create index if not exists saved_screen_user_idx on public.saved_screen (user_id);
create index if not exists saved_screen_alerts_idx on public.saved_screen (user_id) where alerts_enabled;
drop trigger if exists saved_screen_updated_at on public.saved_screen;
create trigger saved_screen_updated_at before update on public.saved_screen
  for each row execute function public.set_updated_at();
alter table public.saved_screen enable row level security;
revoke all on public.saved_screen from anon, authenticated;

alter table public.profile
  add column if not exists analysis_prefs jsonb not null default '{}'::jsonb;

-- Weekly report reads: one user's weekly rows by date.
create index if not exists brief_item_user_kind_idx on public.brief_item (user_id, brief_kind, brief_date desc);
