-- Alerts: Telegram link, notification settings, alert rules, alert_event outbox, briefs.
-- Every per-user query filters by user_id.

-- ---------- Telegram link ----------

-- name: DeleteUnusedLinkCodes :exec
delete from telegram_link_code where user_id = sqlc.arg(user_id) and used_at is null;

-- name: CreateLinkCode :exec
insert into telegram_link_code (code, user_id, expires_at) values (sqlc.arg(code), sqlc.arg(user_id), sqlc.arg(expires_at));

-- name: ConsumeLinkCode :one
-- Single use: only an unused, unexpired code matches; the update marks it used atomically.
update telegram_link_code set used_at = now()
where code = sqlc.arg(code) and used_at is null and expires_at > sqlc.arg(now)::timestamptz
returning user_id;

-- name: ClearChatID :exec
update profile set telegram_chat_id = null, telegram_linked_at = null where telegram_chat_id = sqlc.arg(chat_id);

-- name: SetChatID :execrows
update profile set telegram_chat_id = sqlc.arg(chat_id), telegram_linked_at = now() where user_id = sqlc.arg(user_id);

-- name: UnlinkUser :one
-- Returns the chat id that was linked (null when none).
with old as (select p.telegram_chat_id from profile p where p.user_id = sqlc.arg(user_id))
update profile set telegram_chat_id = null, telegram_linked_at = null
where profile.user_id = sqlc.arg(user_id)
returning coalesce((select old.telegram_chat_id from old), 0)::bigint as old_chat_id;

-- name: UserByChatID :one
select u.id, u.email, coalesce(p.display_name, u.display_name, '')::text as display_name, p.telegram_chat_id
from profile p join app_user u on u.id = p.user_id
where p.telegram_chat_id = sqlc.arg(chat_id) and u.is_active;

-- name: LinkState :one
select p.telegram_chat_id, p.telegram_linked_at from profile p where p.user_id = sqlc.arg(user_id);

-- name: LinkedUsers :many
select u.id, coalesce(p.display_name, u.display_name, '')::text as display_name, p.telegram_chat_id::bigint as chat_id
from profile p join app_user u on u.id = p.user_id
where p.telegram_chat_id is not null and u.is_active
order by u.created_at;

-- name: AlertUsers :many
-- Users who can receive alerts: they hold, star, or have linked Telegram.
select u.id from app_user u
where u.is_active and (
  exists (select 1 from holding h where h.user_id = u.id and h.qty > 0)
  or exists (select 1 from star s where s.user_id = u.id)
  or exists (select 1 from profile p where p.user_id = u.id and p.telegram_chat_id is not null))
order by u.created_at;

-- ---------- message_log ----------

-- name: InsertInbound :execrows
-- update_id dedupe: 0 rows = Telegram re-delivered an update we already handled.
insert into message_log (user_id, channel, kind, status, direction, chat_id, update_id)
values (sqlc.narg(user_id), 'telegram', sqlc.arg(kind), 'received', 'in', sqlc.arg(chat_id), sqlc.arg(update_id))
on conflict (channel, update_id) where update_id is not null do nothing;

-- name: LogMessage :one
insert into message_log (user_id, channel, kind, status, direction, chat_id, alert_event_id, provider_message_id, error, dedupe_key)
values (sqlc.narg(user_id), 'telegram', sqlc.arg(kind), sqlc.arg(status), 'out', sqlc.narg(chat_id), sqlc.narg(alert_event_id),
        sqlc.narg(provider_message_id), sqlc.narg(error), sqlc.narg(dedupe_key))
returning id;

-- name: ClaimDedupe :one
-- Claims a scheduled send (e.g. 'brief:morning:2026-12-02') once per user. No row = already claimed.
insert into message_log (user_id, channel, kind, status, direction, chat_id, dedupe_key)
values (sqlc.arg(user_id), 'telegram', sqlc.arg(kind), 'pending', 'out', sqlc.narg(chat_id), sqlc.arg(dedupe_key))
on conflict (user_id, dedupe_key) where dedupe_key is not null do nothing
returning id;

-- name: FinishMessage :exec
update message_log set status = sqlc.arg(status), provider_message_id = sqlc.narg(provider_message_id), error = sqlc.narg(error)
where id = sqlc.arg(id);

-- name: ReleaseDedupe :exec
delete from message_log where id = sqlc.arg(id) and status = 'pending';

-- ---------- notification settings ----------

-- name: EnsureChannel :exec
insert into notification_channel (user_id, channel) values (sqlc.arg(user_id), 'telegram')
on conflict (user_id, channel) do nothing;

-- name: GetChannel :one
select * from notification_channel where user_id = sqlc.arg(user_id) and channel = 'telegram';

-- name: ChannelsForUsers :many
select * from notification_channel where channel = 'telegram' and user_id = any(sqlc.arg(user_ids)::uuid[]);

-- name: UpdateChannel :one
update notification_channel set enabled = sqlc.arg(enabled), quiet_from = sqlc.arg(quiet_from), quiet_to = sqlc.arg(quiet_to),
  daily_cap = sqlc.arg(daily_cap), critical_in_quiet = sqlc.arg(critical_in_quiet), morning_brief = sqlc.arg(morning_brief),
  evening_brief = sqlc.arg(evening_brief), routing = sqlc.arg(routing)
where user_id = sqlc.arg(user_id) and channel = 'telegram'
returning *;

-- name: SetMutedUntil :exec
update notification_channel set muted_until = sqlc.narg(muted_until) where user_id = sqlc.arg(user_id) and channel = 'telegram';

-- ---------- alert rules ----------

-- name: InsertDefaultRule :exec
insert into alert_rule (user_id, kind, params, severity) values (sqlc.arg(user_id), sqlc.arg(kind), sqlc.arg(params), sqlc.arg(severity))
on conflict (user_id, kind) where instrument_id is null and scheme_code is null do nothing;

-- name: UpdateDefaultRule :exec
update alert_rule set params = sqlc.arg(params), active = sqlc.arg(active)
where user_id = sqlc.arg(user_id) and kind = sqlc.arg(kind) and instrument_id is null and scheme_code is null;

-- name: ListRules :many
select r.id, r.user_id, r.kind, r.instrument_id, r.scheme_code, r.params, r.severity, r.active, r.created_at,
       i.nse_symbol, i.name as instrument_name, m.name as scheme_name
from alert_rule r
left join instrument i on i.id = r.instrument_id
left join mf_scheme m on m.scheme_code = r.scheme_code
where r.user_id = sqlc.arg(user_id)
order by (r.instrument_id is null and r.scheme_code is null) desc, r.created_at desc;

-- name: RulesForUsers :many
-- Active rules of the given users (evaluators load them once per run).
select r.id, r.user_id, r.kind, r.instrument_id, r.scheme_code, r.params, r.severity, r.active
from alert_rule r where r.active and r.user_id = any(sqlc.arg(user_ids)::uuid[]);

-- name: CreateRule :one
insert into alert_rule (user_id, kind, instrument_id, scheme_code, params, severity)
values (sqlc.arg(user_id), sqlc.arg(kind), sqlc.narg(instrument_id), sqlc.narg(scheme_code), sqlc.arg(params), sqlc.arg(severity))
returning *;

-- name: UpdateRule :one
update alert_rule set params = sqlc.arg(params), active = sqlc.arg(active), severity = sqlc.arg(severity)
where id = sqlc.arg(id) and user_id = sqlc.arg(user_id)
returning *;

-- name: GetRule :one
select * from alert_rule where id = sqlc.arg(id) and user_id = sqlc.arg(user_id);

-- name: DeleteRule :execrows
delete from alert_rule where id = sqlc.arg(id) and user_id = sqlc.arg(user_id)
  and (instrument_id is not null or scheme_code is not null);

-- name: DeleteSymbolMute :exec
delete from alert_rule where user_id = sqlc.arg(user_id) and kind = 'mute' and instrument_id = sqlc.arg(instrument_id);

-- name: ActiveSymbolMutes :many
select instrument_id::bigint as instrument_id, (params->>'until')::timestamptz as until from alert_rule
where user_id = sqlc.arg(user_id) and kind = 'mute' and active and instrument_id is not null
  and (params->>'until')::timestamptz > sqlc.arg(now)::timestamptz;

-- ---------- alert_event outbox ----------

-- name: InsertEvent :execrows
insert into alert_event (user_id, rule_id, kind, severity, dedupe_key, message, payload, instrument_id, scheme_code, not_before)
values (sqlc.arg(user_id), sqlc.narg(rule_id), sqlc.arg(kind), sqlc.arg(severity), sqlc.arg(dedupe_key), sqlc.arg(message),
        sqlc.arg(payload), sqlc.narg(instrument_id), sqlc.narg(scheme_code), sqlc.narg(not_before))
on conflict (user_id, dedupe_key) do nothing;

-- name: DedupeKeysWithPrefix :many
select dedupe_key from alert_event where user_id = sqlc.arg(user_id) and dedupe_key like sqlc.arg(prefix)::text || '%';

-- name: ExpireQueued :execrows
-- Queue age cap: anything still queued after 24 h goes to the next brief instead.
update alert_event set status = 'digested', status_reason = 'expired'
where status = 'queued' and created_at < sqlc.arg(before)::timestamptz;

-- name: DueEvents :many
select e.*, p.telegram_chat_id, i.nse_symbol
from alert_event e
left join profile p on p.user_id = e.user_id
left join instrument i on i.id = e.instrument_id
where e.status = 'queued'
  and (e.not_before is null or e.not_before <= sqlc.arg(now)::timestamptz)
  and (e.next_attempt_at is null or e.next_attempt_at <= sqlc.arg(now)::timestamptz)
order by (e.severity = 'critical') desc, e.created_at
limit sqlc.arg(lim)::int;

-- name: ExpireQueuedForUsers :execrows
-- ExpireQueued limited to some users. Only used when alerts.Engine.Only is set (DB tests), so a test
-- never touches another user's queue.
update alert_event set status = 'digested', status_reason = 'expired'
where status = 'queued' and created_at < sqlc.arg(before)::timestamptz
  and user_id = any(sqlc.arg(users)::uuid[]);

-- name: DueEventsForUsers :many
-- DueEvents limited to some users (alerts.Engine.Only; DB tests only).
select e.*, p.telegram_chat_id, i.nse_symbol
from alert_event e
left join profile p on p.user_id = e.user_id
left join instrument i on i.id = e.instrument_id
where e.status = 'queued'
  and e.user_id = any(sqlc.arg(users)::uuid[])
  and (e.not_before is null or e.not_before <= sqlc.arg(now)::timestamptz)
  and (e.next_attempt_at is null or e.next_attempt_at <= sqlc.arg(now)::timestamptz)
order by (e.severity = 'critical') desc, e.created_at
limit sqlc.arg(lim)::int;

-- name: SetEventStatus :exec
update alert_event set status = sqlc.arg(status), status_reason = sqlc.narg(status_reason), sent_at = sqlc.narg(sent_at)
where id = sqlc.arg(id);

-- name: HoldEvent :exec
-- Quiet hours: keep it queued, look again at not_before.
update alert_event set not_before = sqlc.arg(not_before), status_reason = sqlc.arg(status_reason) where id = sqlc.arg(id);

-- name: EventSendFailed :exec
update alert_event set attempts = sqlc.arg(attempts), next_attempt_at = sqlc.narg(next_attempt_at),
  last_error = sqlc.arg(last_error), status = sqlc.arg(status), status_reason = sqlc.narg(status_reason)
where id = sqlc.arg(id);

-- name: SentSince :one
-- Instant messages sent to the user since (daily cap).
select count(*)::int from alert_event where user_id = sqlc.arg(user_id) and status = 'sent' and sent_at >= sqlc.arg(since)::timestamptz;

-- name: RecentEvents :many
select e.id, e.kind, e.severity, e.status, e.status_reason, e.message, e.payload, e.created_at, e.sent_at,
       e.attempts, e.last_error, e.instrument_id, e.scheme_code, i.nse_symbol
from alert_event e left join instrument i on i.id = e.instrument_id
where e.user_id = sqlc.arg(user_id)
order by e.created_at desc
limit sqlc.arg(lim)::int;

-- name: PendingDigest :many
select e.id, e.kind, e.severity, e.message, e.payload, e.created_at, i.nse_symbol
from alert_event e left join instrument i on i.id = e.instrument_id
where e.user_id = sqlc.arg(user_id) and e.status = 'digested' and e.briefed_at is null
  and e.created_at >= sqlc.arg(since)::timestamptz
order by e.created_at;

-- name: MarkBriefed :exec
update alert_event set briefed_at = now() where user_id = sqlc.arg(user_id) and id = any(sqlc.arg(ids)::bigint[]);

-- ---------- evaluator inputs ----------

-- name: WatchedInstruments :many
-- Every (user, instrument) a user holds (qty > 0) or stars, with live quote + EOD stats.
with x as (
  select u.user_id, u.instrument_id, bool_or(u.held) as held, bool_or(u.starred) as starred, max(u.target) as target,
         sum(u.qty) as qty
  from (
    select h.user_id, h.instrument_id, true as held, false as starred, null::numeric as target, h.qty
    from holding h where h.instrument_id is not null and h.qty > 0
    union all
    select s.user_id, s.instrument_id, false, true, s.target_price, 0::numeric from star s where s.instrument_id is not null
  ) u group by u.user_id, u.instrument_id
)
select x.user_id, x.instrument_id::bigint as instrument_id, x.held::boolean as held, x.starred::boolean as starred,
       coalesce(x.target, 0)::numeric as star_target, coalesce(x.qty, 0)::numeric as held_qty,
       i.nse_symbol, i.name, i.kind,
       q.ltp, q.change_pct as q_change_pct, q.prev_close as q_prev_close, q.day_high, q.day_low, q.quoted_at,
       st.close, st.prev_close, st.change_pct, st.trade_date, st.is_new_high_52w, st.is_new_low_52w, st.high_52w, st.low_52w
from x
join instrument i on i.id = x.instrument_id
join app_user au on au.id = x.user_id and au.is_active
left join quote_latest q on q.instrument_id = x.instrument_id
left join instrument_stat st on st.instrument_id = x.instrument_id
order by x.user_id, x.instrument_id;

-- name: InstrumentsByIDs :many
select i.id, i.nse_symbol, i.name, q.ltp, q.change_pct as q_change_pct, q.prev_close as q_prev_close, q.day_high, q.day_low,
       q.quoted_at, st.close, st.prev_close, st.change_pct, st.trade_date
from instrument i
left join quote_latest q on q.instrument_id = i.id
left join instrument_stat st on st.instrument_id = i.id
where i.id = any(sqlc.arg(ids)::bigint[]);

-- name: MetalRecent :many
-- Recent IBJA rates, newest first per metal (pm before am on the same day).
select metal, rate_date, session, rate_inr, unit from metal_rate
where source = 'ibja' and rate_date >= sqlc.arg(since)::date
order by metal, rate_date desc, session desc;

-- name: IndexLatest :many
-- Last two closes per index code.
select index_code, trade_date, close, change_pct from (
  select v.*, row_number() over (partition by v.index_code order by v.trade_date desc) as rn
  from index_value v where v.trade_date >= current_date - 20 and v.index_code = any(sqlc.arg(codes)::text[])
) t where t.rn <= 2
order by index_code, trade_date desc;

-- ---------- brief inputs ----------

-- name: BriefItems :many
select id, user_id, section, priority, content from brief_item
where brief_kind = sqlc.arg(brief_kind) and brief_date = sqlc.arg(brief_date)::date
  and (user_id is null or user_id = sqlc.arg(user_id))
order by priority, section, id;

-- name: UserCorpActions :many
-- Corporate actions with an ex-date in [from, to] for instruments the user holds or stars.
select ca.kind, ca.ex_date, ca.record_date, ca.amount_per_share, ca.ratio_from, ca.ratio_to, ca.description, i.nse_symbol
from corporate_action ca join instrument i on i.id = ca.instrument_id
where ca.ex_date between sqlc.arg(from_date)::date and sqlc.arg(to_date)::date
  and ca.instrument_id in (
    select h.instrument_id from holding h where h.user_id = sqlc.arg(user_id) and h.qty > 0 and h.instrument_id is not null
    union select s.instrument_id from star s where s.user_id = sqlc.arg(user_id) and s.instrument_id is not null)
order by ca.ex_date, i.nse_symbol;

-- name: UserFilings :many
-- Filings since a time for instruments the user holds or stars (results, board meetings, ...).
select f.subject, f.category, f.event_type, f.published_at, f.url, i.nse_symbol
from filing f join instrument i on i.id = f.instrument_id
where f.published_at >= sqlc.arg(since)::timestamptz
  and f.instrument_id in (
    select h.instrument_id from holding h where h.user_id = sqlc.arg(user_id) and h.qty > 0 and h.instrument_id is not null
    union select s.instrument_id from star s where s.user_id = sqlc.arg(user_id) and s.instrument_id is not null)
order by f.published_at desc
limit 10;
