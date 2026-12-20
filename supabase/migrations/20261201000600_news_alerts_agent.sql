-- StockAgent — news & impact (Phase 4), alerts & Telegram (Phase 3), agent (Phase 5)
-- Created now so the schema is complete; filled in later phases.

-- News & filings (shared) ---------------------------------------------------
create table public.news_item (
  id            bigint generated always as identity primary key,
  source        text not null,                    -- et_markets | moneycontrol | bs | mint | google_news | web_search
  url           text not null,
  url_hash      text not null unique,
  title         text not null,
  published_at  timestamptz not null,
  summary       text,
  importance    smallint check (importance between 1 and 5),
  sentiment     text check (sentiment in ('positive','negative','neutral','mixed')),
  event_type    text,
  fetched_at    timestamptz not null default now()
);
create index news_item_published_brin on public.news_item using brin (published_at);
create index news_item_title_trgm on public.news_item using gin (title gin_trgm_ops);

create table public.news_company (
  news_id        bigint not null references public.news_item(id) on delete cascade,
  instrument_id  bigint not null references public.instrument(id) on delete cascade,
  match_method   text not null check (match_method in ('dictionary','ai')),
  primary key (news_id, instrument_id)
);

create table public.filing (
  id             bigint generated always as identity primary key,
  exchange       text not null check (exchange in ('NSE','BSE')),
  exchange_ref   text not null,
  instrument_id  bigint references public.instrument(id) on delete set null,
  category       text,
  subject        text not null,
  url            text,
  published_at   timestamptz not null,
  summary        text,
  importance     smallint check (importance between 1 and 5),
  event_type     text,
  fetched_at     timestamptz not null default now(),
  unique (exchange, exchange_ref)
);
create index filing_published_brin on public.filing using brin (published_at);

create table public.news_impact (
  id                 bigint generated always as identity primary key,
  news_id            bigint references public.news_item(id) on delete cascade,
  filing_id          bigint references public.filing(id) on delete cascade,
  instrument_id      bigint not null references public.instrument(id) on delete cascade,
  direction          text not null check (direction in ('positive','negative','neutral','mixed')),
  size               text not null check (size in ('small','medium','large')),
  horizon            text not null check (horizon in ('today','next_session','weeks','long_term')),
  confidence         text not null check (confidence in ('low','medium','high')),
  why                jsonb not null default '[]'::jsonb,
  already_priced_in  text,
  watch_next         text,
  action_hint        text check (action_hint in ('no_action','review','consider_adding','consider_trimming')),
  model              text not null,
  created_at         timestamptz not null default now(),
  check ((news_id is null) <> (filing_id is null))
);
create unique index news_impact_news_uq on public.news_impact (news_id, instrument_id) where news_id is not null;
create unique index news_impact_filing_uq on public.news_impact (filing_id, instrument_id) where filing_id is not null;

create table public.impact_check (
  impact_id        bigint primary key references public.news_impact(id) on delete cascade,
  check_date       date not null,
  stock_return     numeric(9,4),
  index_return     numeric(9,4),
  excess_return    numeric(9,4),
  direction_correct boolean
);

-- Alerts & Telegram (per user) ---------------------------------------------
create table public.notification_channel (
  user_id      uuid not null references auth.users(id) on delete cascade,
  channel      text not null check (channel in ('telegram','email','discord','whatsapp')),
  enabled      boolean not null default true,
  quiet_from   time not null default '22:30',
  quiet_to     time not null default '07:30',
  daily_cap    integer not null default 20,
  muted_until  timestamptz,
  primary key (user_id, channel)
);

create table public.telegram_link_code (
  code        text primary key,
  user_id     uuid not null references auth.users(id) on delete cascade,
  expires_at  timestamptz not null,
  used_at     timestamptz
);

create table public.alert_rule (
  id             bigint generated always as identity primary key,
  user_id        uuid not null references auth.users(id) on delete cascade,
  kind           text not null,                  -- price_move | target_price | nav_drop | metal_move | portfolio_move | 52w | news_impact | signal_change
  instrument_id  bigint references public.instrument(id) on delete cascade,
  scheme_code    integer references public.mf_scheme(scheme_code) on delete cascade,
  params         jsonb not null default '{}'::jsonb,
  severity       text not null default 'normal' check (severity in ('critical','normal','digest')),
  active         boolean not null default true,
  created_at     timestamptz not null default now()
);
create index alert_rule_user_idx on public.alert_rule (user_id) where active;

create table public.alert_event (
  id           bigint generated always as identity primary key,
  user_id      uuid not null references auth.users(id) on delete cascade,
  rule_id      bigint references public.alert_rule(id) on delete set null,
  impact_id    bigint references public.news_impact(id) on delete set null,
  dedupe_key   text not null,
  message      text not null,
  severity     text not null check (severity in ('critical','normal','digest')),
  status       text not null default 'queued' check (status in ('queued','sent','muted','failed','digested')),
  created_at   timestamptz not null default now(),
  sent_at      timestamptz,
  unique (user_id, dedupe_key)
);

create table public.message_log (
  id                   bigint generated always as identity primary key,
  user_id              uuid references auth.users(id) on delete cascade,
  channel              text not null,
  kind                 text not null,            -- alert | brief | reply | system
  provider_message_id  text,
  status               text not null,
  created_at           timestamptz not null default now()
);

-- Agent (per user) ------------------------------------------------------------
create table public.chat_session (
  id          bigint generated always as identity primary key,
  user_id     uuid not null references auth.users(id) on delete cascade,
  channel     text not null check (channel in ('web','telegram')),
  started_at  timestamptz not null default now()
);

create table public.chat_message (
  id          bigint generated always as identity primary key,
  session_id  bigint not null references public.chat_session(id) on delete cascade,
  user_id     uuid not null references auth.users(id) on delete cascade,
  role        text not null check (role in ('user','assistant')),
  content     jsonb not null,
  tokens_in   integer,
  tokens_out  integer,
  created_at  timestamptz not null default now()
);
create index chat_message_session_idx on public.chat_message (session_id, created_at);

create table public.report (
  id             bigint generated always as identity primary key,
  instrument_id  bigint not null references public.instrument(id) on delete cascade,
  created_by     uuid references auth.users(id) on delete set null,
  created_at     timestamptz not null default now(),
  content_md     text not null,
  score          jsonb
);

create table public.ai_usage (
  id             bigint generated always as identity primary key,
  usage_date     date not null default current_date,
  user_id        uuid references auth.users(id) on delete set null,   -- null = shared work (news analysis)
  model          text not null,
  purpose        text not null,                  -- news_summary | impact | chat | report | signal_explain
  tokens_in      integer not null default 0,
  tokens_out     integer not null default 0,
  web_searches   integer not null default 0,
  cost_estimate_usd numeric(10,4)
);
create index ai_usage_date_idx on public.ai_usage (usage_date, user_id);
