-- Market data reads (dashboard, company page, metals, holidays, search) + live quote writes.

-- name: IndexInstruments :many
select id, index_code::text as index_code, nse_symbol::text as nse_symbol, name
from instrument where kind = 'index' and is_active and index_code is not null order by id;

-- name: RecentIndexValues :many
-- Last few closes per index (newest first); the API takes the first two per code.
select index_code, trade_date, close, change_pct from index_value
where trade_date >= sqlc.arg(since)::date
order by index_code, trade_date desc;

-- name: QuotesForInstruments :many
select * from quote_latest where instrument_id = any(sqlc.arg(ids)::bigint[]);

-- name: LatestStatDate :one
select max(trade_date)::date as trade_date from instrument_stat;

-- name: TopMovers :many
-- Gainers when sqlc.arg(gainers) is true, else losers. Universe: Nifty 500 stocks.
select i.id, i.nse_symbol, i.name, s.close, s.prev_close, s.change_pct, s.volume
from instrument_stat s join instrument i on i.id = s.instrument_id
where s.trade_date = sqlc.arg(trade_date)::date and i.kind = 'stock' and i.is_nifty500
  and s.change_pct is not null
order by case when sqlc.arg(gainers)::boolean then s.change_pct end desc nulls last,
         case when not sqlc.arg(gainers)::boolean then s.change_pct end asc nulls last
limit sqlc.arg(lim)::int;

-- name: Week52Extremes :many
-- Stocks that touched a 52-week high (highs = true) or low on the stats date; Nifty 500 first.
select i.id, i.nse_symbol, i.name, i.is_nifty500, s.close, s.change_pct, s.high_52w, s.low_52w
from instrument_stat s join instrument i on i.id = s.instrument_id
where s.trade_date = sqlc.arg(trade_date)::date and i.kind = 'stock'
  and ((sqlc.arg(highs)::boolean and s.is_new_high_52w) or (not sqlc.arg(highs)::boolean and s.is_new_low_52w))
order by i.is_nifty500 desc, s.change_pct desc nulls last
limit sqlc.arg(lim)::int;

-- name: Week52Counts :one
select count(*) filter (where s.is_new_high_52w)::int as highs,
       count(*) filter (where s.is_new_low_52w)::int as lows,
       count(*) filter (where s.change_pct > 0)::int as advances,
       count(*) filter (where s.change_pct < 0)::int as declines,
       count(*) filter (where s.change_pct = 0)::int as unchanged
from instrument_stat s join instrument i on i.id = s.instrument_id
where s.trade_date = sqlc.arg(trade_date)::date and i.kind = 'stock';

-- name: SectorHeatmap :many
select i.sector::text as sector, count(*)::int as stocks,
       round(avg(s.change_pct), 2)::numeric as avg_change_pct,
       count(*) filter (where s.change_pct > 0)::int as advances,
       count(*) filter (where s.change_pct < 0)::int as declines
from instrument_stat s join instrument i on i.id = s.instrument_id
where s.trade_date = sqlc.arg(trade_date)::date and i.is_nifty500 and i.sector is not null
  and s.change_pct is not null
group by i.sector
order by avg_change_pct desc;

-- name: FiiDiiRecent :many
select * from fii_dii_flow order by trade_date desc limit sqlc.arg(lim)::int;

-- name: GlobalLatest :many
select distinct on (symbol) symbol, quote_date, close, change_pct
from global_quote order by symbol, quote_date desc;

-- name: MetalRatesSince :many
select metal, rate_date, session, rate_inr, unit from metal_rate
where source = 'ibja' and rate_date >= sqlc.arg(since)::date
order by metal, rate_date, session;

-- name: HolidaysBetween :many
select holiday_date, description, is_special_session, source from market_holiday
where exchange = 'NSE' and segment = 'equity' and holiday_date between sqlc.arg(from_date)::date and sqlc.arg(to_date)::date
order by holiday_date;

-- name: SearchInstruments :many
select i.id, i.nse_symbol, i.name, i.kind, i.sector, i.isin, i.index_code,
       (case when upper(i.nse_symbol) = upper(sqlc.arg(q)::text) then 3
             when i.nse_symbol ilike sqlc.arg(q)::text || '%' then 2 else 0 end
        + greatest(similarity(i.nse_symbol, sqlc.arg(q)::text), word_similarity(sqlc.arg(q)::text, i.name))
        + case when i.is_nifty500 or i.kind = 'index' then 0.3 else 0 end)::float8 as score
from instrument i
where i.is_active and i.nse_symbol is not null
  and (i.nse_symbol ilike sqlc.arg(q)::text || '%' or i.name ilike '%' || sqlc.arg(q)::text || '%'
       or word_similarity(sqlc.arg(q)::text, i.name) > 0.4)
order by score desc, i.nse_symbol
limit sqlc.arg(lim)::int;

-- name: SearchSchemes :many
select m.scheme_code, m.name, m.amc, m.category, m.plan, m.option_type, m.latest_nav, m.latest_nav_date,
       (word_similarity(sqlc.arg(q)::text, m.name)
        + case when m.plan = 'direct' then 0.05 else 0 end
        + case when m.option_type = 'growth' then 0.05 else 0 end)::float8 as score
from mf_scheme m
where m.is_active and m.latest_nav_date >= current_date - 30
  and (m.name ilike '%' || sqlc.arg(q)::text || '%' or word_similarity(sqlc.arg(q)::text, m.name) > 0.5)
order by score desc, m.name
limit sqlc.arg(lim)::int;

-- name: GetInstrumentBySymbol :one
select * from instrument where nse_symbol = sqlc.arg(symbol)::text or index_code = sqlc.arg(symbol)::text
order by (nse_symbol = sqlc.arg(symbol)::text) desc limit 1;

-- name: GetInstrumentStat :one
select * from instrument_stat where instrument_id = $1;

-- name: GetQuoteLatest :one
select * from quote_latest where instrument_id = $1;

-- name: PriceHistory :many
select trade_date, open, high, low, close, volume from price_daily
where instrument_id = sqlc.arg(instrument_id) and trade_date >= sqlc.arg(since)::date
order by trade_date;

-- name: IndexHistory :many
select trade_date, open, high, low, close from index_value
where index_code = sqlc.arg(index_code)::text and trade_date >= sqlc.arg(since)::date
order by trade_date;

-- name: GetMfScheme :one
select * from mf_scheme where scheme_code = $1;

-- name: MfNavHistory :many
select nav_date, nav from mf_nav
where scheme_code = sqlc.arg(scheme_code) and nav_date >= sqlc.arg(since)::date
order by nav_date;

-- name: LiveQuoteTargets :many
-- Indices + tracked instruments (Nifty 500, held, starred) that have an Angel One token.
select i.id, i.angel_token::text as angel_token, i.nse_symbol, i.kind
from instrument i
where i.is_active and i.angel_token is not null
  and (i.kind = 'index' or i.id in (select t.instrument_id from tracked_instrument t where t.instrument_id is not null))
order by i.kind = 'index' desc, i.id;

-- name: UpsertQuoteLatest :exec
insert into quote_latest (instrument_id, ltp, change_abs, change_pct, day_open, day_high, day_low, prev_close,
                          volume, quoted_at, source)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 'angel')
on conflict (instrument_id) do update set
  ltp = excluded.ltp, change_abs = excluded.change_abs, change_pct = excluded.change_pct,
  day_open = excluded.day_open, day_high = excluded.day_high, day_low = excluded.day_low,
  prev_close = excluded.prev_close, volume = excluded.volume, quoted_at = excluded.quoted_at,
  source = excluded.source;

-- name: InsertQuoteIntraday :exec
insert into quote_intraday (instrument_id, quoted_at, ltp) values ($1, $2, $3)
on conflict (instrument_id, quoted_at) do nothing;

-- name: LastJobRunAt :one
-- Start of the most recent finished run of a job with the given status ('ok' / 'skipped' ...).
select max(started_at)::timestamptz as started_at from job_run
where job_name = sqlc.arg(job_name)::text and status = sqlc.arg(status)::text;

-- name: FailedJobsSince :many
select id, job_name, runner, started_at, finished_at, error from job_run
where status = 'failed' and finished_at > sqlc.arg(since)::timestamptz and job_name <> sqlc.arg(exclude)::text
order by finished_at;
