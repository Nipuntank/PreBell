-- Phase 3 — Telegram + alert engine bookkeeping (additive only).
-- See docs/telegram.md and docs/contracts.md (alert_event outbox).

-- alert_event: retry bookkeeping for the sender, and "already put in a brief" for digest items.
alter table public.alert_event
  add column if not exists attempts         integer not null default 0,
  add column if not exists next_attempt_at  timestamptz,           -- retry backoff (null = now)
  add column if not exists last_error       text,
  add column if not exists status_reason    text,                  -- quiet_hours | daily_cap | muted | muted_symbol | routing | not_linked | expired | ...
  add column if not exists briefed_at       timestamptz;           -- digest item included in a brief

create index if not exists alert_event_user_created_idx on public.alert_event (user_id, created_at desc);
create index if not exists alert_event_digest_idx on public.alert_event (user_id, created_at)
  where status = 'digested' and briefed_at is null;

-- message_log: link outbound messages to their alert, record inbound updates (update_id dedupe),
-- and dedupe scheduled sends such as briefs ('brief:morning:2026-12-02').
alter table public.message_log
  add column if not exists direction       text not null default 'out' check (direction in ('in','out')),
  add column if not exists chat_id         bigint,
  add column if not exists alert_event_id  bigint references public.alert_event(id) on delete set null,
  add column if not exists update_id       bigint,
  add column if not exists dedupe_key      text,
  add column if not exists error           text;

create unique index if not exists message_log_update_uq on public.message_log (channel, update_id) where update_id is not null;
create unique index if not exists message_log_dedupe_uq on public.message_log (user_id, dedupe_key) where dedupe_key is not null;
create index if not exists message_log_user_created_idx on public.message_log (user_id, created_at desc);

-- notification_channel: per-user delivery preferences (§13.10 "which alerts instantly vs in brief").
alter table public.notification_channel
  add column if not exists critical_in_quiet boolean not null default true,  -- critical alerts may break quiet hours
  add column if not exists morning_brief     boolean not null default true,
  add column if not exists evening_brief     boolean not null default true,
  add column if not exists routing           jsonb   not null default '{}'::jsonb; -- {"<alert kind>": "instant"|"brief"|"off"}

-- One default rule of each kind per user (instrument_id / scheme_code null) — created lazily by Go.
create unique index if not exists alert_rule_user_default_uq on public.alert_rule (user_id, kind)
  where instrument_id is null and scheme_code is null;
create index if not exists alert_rule_kind_idx on public.alert_rule (kind) where active;
