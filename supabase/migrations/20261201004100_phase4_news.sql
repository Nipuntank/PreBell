-- StockAgent — Phase 4 (news, filings, AI impact). Additive only.
-- Tables news_item / news_company / filing / news_impact / impact_check / shareholding /
-- corporate_action already exist (20261201000400, 20261201000600); this adds the pipeline state and
-- context columns Phase 4 needs, plus one small table that remembers per-source fetch state.

-- news_item: article body snippet + pipeline state ---------------------------------------------
alter table public.news_item
  add column if not exists description  text,                 -- RSS <description>, plain text, ≤ 1,000 chars
  add column if not exists publisher    text,                 -- e.g. "Moneycontrol" for Google News items
  add column if not exists event_method text check (event_method in ('rule','ai')),
  -- impact pipeline: null = not looked at yet; irrelevant = no holder/starrer (store only);
  -- no_ai = relevant but AI not configured (code-only alert sent); done = impact rows written; failed
  add column if not exists impact_state text check (impact_state in ('irrelevant','no_ai','done','failed')),
  add column if not exists processed_at timestamptz;
create index if not exists news_item_unprocessed_idx on public.news_item (fetched_at) where processed_at is null;
create index if not exists news_item_published_idx on public.news_item (published_at desc);
create index if not exists news_company_instrument_idx on public.news_company (instrument_id, news_id);

-- filing: identifiers as filed, the "event date" for scheduled items (board meetings), state -----
alter table public.filing
  add column if not exists symbol       text,                 -- NSE symbol / BSE scrip code as filed
  add column if not exists isin         text,
  add column if not exists company_name text,
  add column if not exists body         text,                 -- exchange's one-line text / summary
  add column if not exists event_date   date,                 -- board meeting date (category 'board_meeting_scheduled')
  add column if not exists event_method text check (event_method in ('rule','ai')),
  add column if not exists impact_state text check (impact_state in ('irrelevant','no_ai','done','failed')),
  add column if not exists processed_at timestamptz;
create index if not exists filing_unprocessed_idx on public.filing (fetched_at) where processed_at is null;
create index if not exists filing_instrument_idx on public.filing (instrument_id, published_at desc);
create index if not exists filing_event_date_idx on public.filing (event_date) where event_date is not null;

-- news_impact: the analyst's summary/importance and the context it saw --------------------------
alter table public.news_impact
  add column if not exists summary        text,
  add column if not exists importance     smallint check (importance between 1 and 5),
  add column if not exists event_type     text,
  add column if not exists published_at   timestamptz,        -- of the news/filing (for the accuracy job)
  add column if not exists price_at_news  numeric(14,4),
  add column if not exists context        jsonb not null default '{}'::jsonb;
create index if not exists news_impact_instrument_idx on public.news_impact (instrument_id, created_at desc);

-- Per-source fetch state: conditional GET headers + Google News per-company pacing -----------
create table if not exists public.news_source_state (
  source_key       text primary key,                        -- 'rss:et_markets' | 'nse_announcements' | 'gnews:<instrument_id>' ...
  last_fetched_at  timestamptz,
  last_status      text,                                    -- ok | not_modified | http_403 | error: ...
  etag             text,
  last_modified    text,
  items_last       integer not null default 0
);
alter table public.news_source_state enable row level security;
revoke all on public.news_source_state from anon, authenticated;

-- Upcoming results / board-meeting dates for briefs and the company page.
create or replace view public.upcoming_corporate_event as
  select f.instrument_id, f.event_date, f.event_type, f.subject, f.exchange, f.url
  from public.filing f
  where f.category = 'board_meeting_scheduled' and f.event_date is not null and f.instrument_id is not null;
revoke all on public.upcoming_corporate_event from anon, authenticated;
