-- StockAgent — Phase 7 add-ons: pre-market AI outlook + market-wide news picks. Additive only.
--
--   * market_outlook (NEW): one AI pre-market outlook per trading day (shared by every user). content =
--     the validated model output with the code-computed Nifty levels filled in; data_pack = exactly what
--     the model saw (audit trail). status/attempts let the 08:40 job retry a failed day at most 3 times.
--   * market_outlook_user (NEW): the per-user "your portfolio" paragraph (code-only, no AI cost).
--   * news_pick (NEW): a material AI impact on any liquid listed stock (not only held/starred ones),
--     turned into a Buy / Watch / Avoid idea with price_at_pick so its accuracy can be scored later.
--     impact_id links to news_impact, so the existing impact_check job scores the direction call too.
--   * news_item / filing: pick_state + pick_checked_at so the picks job screens each story once.
--   * notification_channel: two delivery preferences (default ON): premarket, news_picks.
--
-- RLS on, no policies (the API connects as the database owner).

create table if not exists public.market_outlook (
  id          bigint generated always as identity primary key,
  trade_date  date not null unique,
  status      text not null default 'ok' check (status in ('ok','failed')),
  attempts    integer not null default 0,
  content     jsonb not null default '{}'::jsonb,
  data_pack   jsonb not null default '{}'::jsonb,
  model       text,
  error       text,
  created_at  timestamptz not null default now(),
  updated_at  timestamptz not null default now()
);
alter table public.market_outlook enable row level security;
revoke all on public.market_outlook from anon, authenticated;

create table if not exists public.market_outlook_user (
  outlook_id  bigint not null references public.market_outlook(id) on delete cascade,
  user_id     uuid not null references public.app_user(id) on delete cascade,
  content     jsonb not null default '{}'::jsonb,  -- {"text": "...", "exposed": [{"symbol","weight_pct","reasons":[..]}]}
  created_at  timestamptz not null default now(),
  primary key (outlook_id, user_id)
);
create index if not exists market_outlook_user_user_idx on public.market_outlook_user (user_id);
alter table public.market_outlook_user enable row level security;
revoke all on public.market_outlook_user from anon, authenticated;

create table if not exists public.news_pick (
  id             bigint generated always as identity primary key,
  pick_date      date not null,                     -- IST date the pick was made
  instrument_id  bigint not null references public.instrument(id) on delete cascade,
  impact_id      bigint references public.news_impact(id) on delete set null,
  news_id        bigint references public.news_item(id) on delete set null,
  filing_id      bigint references public.filing(id) on delete set null,
  title          text not null,
  event_type     text,
  direction      text not null check (direction in ('positive','negative','neutral','mixed')),
  size           text not null check (size in ('small','medium','large')),
  confidence     text not null check (confidence in ('low','medium','high')),
  suggestion     text not null check (suggestion in ('buy','watch','avoid')),
  horizon        text not null check (horizon in ('today','tomorrow','weeks')),
  why            text not null,
  price_at_pick  numeric(14,4),
  price_source   text check (price_source in ('live','close')),
  published_at   timestamptz,
  created_at     timestamptz not null default now(),
  unique (pick_date, instrument_id)                 -- one pick per stock per day
);
create unique index if not exists news_pick_impact_uq on public.news_pick (impact_id) where impact_id is not null;
create index if not exists news_pick_date_idx on public.news_pick (pick_date desc, id desc);
alter table public.news_pick enable row level security;
revoke all on public.news_pick from anon, authenticated;

alter table public.news_item
  -- ai_picked | ai_not_material | ai_failed (an AI call was spent: counts against the daily cap) |
  -- reused_picked | reused_not_material (an impact row already existed) | ineligible | duplicate | capped
  add column if not exists pick_state      text,
  add column if not exists pick_checked_at timestamptz;
alter table public.filing
  add column if not exists pick_state      text,
  add column if not exists pick_checked_at timestamptz;
create index if not exists news_item_pick_unchecked_idx on public.news_item (published_at) where pick_checked_at is null;
create index if not exists filing_pick_unchecked_idx on public.filing (published_at) where pick_checked_at is null;
create index if not exists news_item_pick_ai_idx on public.news_item (pick_checked_at) where pick_state like 'ai%';
create index if not exists filing_pick_ai_idx on public.filing (pick_checked_at) where pick_state like 'ai%';

alter table public.notification_channel
  add column if not exists premarket  boolean not null default true,  -- 08:45 pre-market outlook on Telegram
  add column if not exists news_picks boolean not null default true;  -- market-wide news picks (max 5/day)
