"""Derived per-instrument stats (instrument_stat) from price_daily: day change, 52-week high/low,
20-day average volume, 1M / 1Y returns. Called by `bhavcopy`; also runnable as `market_stats`."""
from __future__ import annotations

from ..common.db import connect
from ..registry import job

# Minimum trading days in the 52-week window before a stock can appear on the 52-week high/low lists
# (a stock listed last month trivially sits at its "52-week high").
MIN_HISTORY_DAYS = 200

STATS_SQL = """
with latest as (
  select max(trade_date) as d from price_daily where source = 'nse_bhavcopy'
)
insert into instrument_stat as s (
  instrument_id, trade_date, close, prev_close, change_pct, volume, delivery_pct,
  high_52w, low_52w, high_52w_date, low_52w_date, history_days, is_new_high_52w, is_new_low_52w,
  avg_volume_20d, return_1m, return_1y, updated_at)
select t.instrument_id, t.trade_date, t.close, t.prev_close,
       case when t.prev_close > 0 then round((t.close / t.prev_close - 1) * 100, 4) end,
       t.volume, t.delivery_pct,
       w.hi, w.lo, w.hi_date, w.lo_date, w.n,
       w.n >= %(min_days)s and coalesce(t.high, t.close) >= w.hi,
       w.n >= %(min_days)s and coalesce(t.low, t.close) <= w.lo,
       v.avgvol,
       case when m.close > 0 then round((t.close / m.close - 1) * 100, 4) end,
       case when y.close > 0 and w.first_date <= t.trade_date - 350 then round((t.close / y.close - 1) * 100, 4) end,
       now()
from price_daily t
cross join latest
cross join lateral (
  select max(coalesce(p.high, p.close)) as hi, min(coalesce(p.low, p.close)) as lo, count(*)::int as n,
         min(p.trade_date) as first_date,
         (array_agg(p.trade_date order by coalesce(p.high, p.close) desc, p.trade_date desc))[1] as hi_date,
         (array_agg(p.trade_date order by coalesce(p.low, p.close) asc, p.trade_date desc))[1] as lo_date
  from price_daily p
  where p.instrument_id = t.instrument_id and p.trade_date > t.trade_date - 365 and p.trade_date <= t.trade_date
) w
cross join lateral (
  select round(avg(volume))::bigint as avgvol from (
    select volume from price_daily p where p.instrument_id = t.instrument_id and p.trade_date <= t.trade_date
    order by p.trade_date desc limit 20) x
) v
left join lateral (
  select close from price_daily p where p.instrument_id = t.instrument_id and p.trade_date <= t.trade_date - 30
  order by p.trade_date desc limit 1
) m on true
left join lateral (
  select close from price_daily p where p.instrument_id = t.instrument_id and p.trade_date <= t.trade_date - 365
  order by p.trade_date desc limit 1
) y on true
where t.trade_date = latest.d
on conflict (instrument_id) do update set
  trade_date = excluded.trade_date, close = excluded.close, prev_close = excluded.prev_close,
  change_pct = excluded.change_pct, volume = excluded.volume, delivery_pct = excluded.delivery_pct,
  high_52w = excluded.high_52w, low_52w = excluded.low_52w, high_52w_date = excluded.high_52w_date,
  low_52w_date = excluded.low_52w_date, history_days = excluded.history_days,
  is_new_high_52w = excluded.is_new_high_52w, is_new_low_52w = excluded.is_new_low_52w,
  avg_volume_20d = excluded.avg_volume_20d, return_1m = excluded.return_1m, return_1y = excluded.return_1y,
  updated_at = now()
"""


def compute_stats(conn) -> int:
    return conn.execute(STATS_SQL, {"min_days": MIN_HISTORY_DAYS}).rowcount


@job("market_stats")
def market_stats():
    with connect() as conn:
        n = compute_stats(conn)
        conn.commit()
    return n, {"instruments": n}
