-- Pre-market outlook + news picks (read side shared by HTTP and the Telegram bot).

-- name: OutlookForDate :one
select id, trade_date, status, attempts, content, model, error, created_at, updated_at
from market_outlook where trade_date = sqlc.arg(trade_date)::date;

-- name: LatestOutlook :one
-- Newest successful outlook on or before the given date.
select id, trade_date, status, attempts, content, model, error, created_at, updated_at
from market_outlook where status = 'ok' and trade_date <= sqlc.arg(on_or_before)::date
order by trade_date desc limit 1;

-- name: OutlookUser :one
select content from market_outlook_user where outlook_id = sqlc.arg(outlook_id) and user_id = sqlc.arg(user_id);

-- name: UserStockExposure :many
-- The user's listed-stock holdings valued at the last close (instrument_stat), largest first.
select i.id as instrument_id, coalesce(i.nse_symbol, i.bse_code, '')::text as symbol, i.name,
       coalesce(i.sector, '')::text as sector, sum(h.qty)::numeric as qty,
       coalesce(sum(h.qty * coalesce(s.close, h.avg_cost)), 0)::numeric as value
from holding h
join instrument i on i.id = h.instrument_id
left join instrument_stat s on s.instrument_id = i.id
where h.user_id = sqlc.arg(user_id) and h.instrument_id is not null and h.qty > 0
group by i.id, i.nse_symbol, i.bse_code, i.name, i.sector
order by value desc;

-- name: GetPrefs :one
select premarket, news_picks from notification_channel where user_id = sqlc.arg(user_id) and channel = 'telegram';

-- name: SetPrefs :one
insert into notification_channel (user_id, channel, premarket, news_picks)
values (sqlc.arg(user_id), 'telegram', sqlc.arg(premarket), sqlc.arg(news_picks))
on conflict (user_id, channel) do update set premarket = excluded.premarket, news_picks = excluded.news_picks
returning premarket, news_picks;
