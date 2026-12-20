-- Cross-phase contracts (see docs/contracts.md).
-- alert_event is the single outbox: any phase INSERTs status='queued'; only the Phase 3 alert engine sends.
alter table public.alert_event
  add column if not exists kind          text not null default 'generic',  -- price_move | target_price | nav_drop | metal_move | portfolio_move | week52 | news_impact | filing | signal_change | job_failure | generic
  add column if not exists instrument_id bigint references public.instrument(id) on delete set null,
  add column if not exists scheme_code   integer references public.mf_scheme(scheme_code) on delete set null,
  add column if not exists payload       jsonb not null default '{}'::jsonb, -- {"title":..,"lines":[..],"buttons":[{"text":..,"action":..}],"url":..}
  add column if not exists not_before    timestamptz;                        -- optional: don't send before this time

create index if not exists alert_event_queued_idx on public.alert_event (status, created_at) where status = 'queued';

-- Briefs (morning/evening/weekly) collect 'digest' items; each producer may also add freeform sections.
create table if not exists public.brief_item (
  id          bigint generated always as identity primary key,
  user_id     uuid references public.app_user(id) on delete cascade,  -- null = for everyone (market-wide)
  brief_kind  text not null check (brief_kind in ('morning','evening','weekly')),
  brief_date  date not null,
  section     text not null,            -- 'market' | 'portfolio' | 'news' | 'signals' | 'events' | ...
  priority    smallint not null default 5,
  content     jsonb not null,           -- {"text": "...", "symbol": "...", ...}
  created_at  timestamptz not null default now()
);
create index if not exists brief_item_lookup_idx on public.brief_item (brief_kind, brief_date, user_id);
alter table public.brief_item enable row level security;
revoke all on public.brief_item from anon, authenticated;
