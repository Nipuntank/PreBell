"""`price_backfill`: yfinance daily history → price_daily, following the §17.3 retention rules:
tracked instruments (Nifty 500 + held + starred, view tracked_instrument) get 5 years, every other
active stock/ETF gets 1 year.

Idempotent: instrument.price_history_from remembers how far back history was requested, so a run only
downloads what is missing — e.g. a stock that gets starred later is topped up from 1y to 5y.
Bhavcopy rows always win (existing rows are never overwritten). Env BACKFILL_LIMIT caps instruments per run.
"""
from __future__ import annotations

import logging
import os
from datetime import datetime, timedelta

from ..adapters import yahoo
from ..analytics.market_stats import compute_stats
from ..common.config import IST
from ..common.db import connect
from ..registry import job

log = logging.getLogger(__name__)

TRACKED_YEARS = 5
OTHER_YEARS = 1
CHUNK = 50

TODO_SQL = """
select i.id, i.yahoo_symbol, (t.instrument_id is not null) as tracked
from instrument i
left join (select distinct instrument_id from tracked_instrument) t on t.instrument_id = i.id
where i.is_active and i.kind in ('stock', 'etf') and i.yahoo_symbol is not null
  and (i.price_history_from is null
       or i.price_history_from > case when t.instrument_id is not null then %(tracked_start)s
                                      else %(other_start)s end)
order by (t.instrument_id is not null) desc, i.id
"""


def _store(conn, iid_bars: list[tuple[int, list[yahoo.Bar]]]) -> int:
    conn.execute("""create temp table if not exists stage_px (instrument_id bigint, trade_date date,
        open numeric, high numeric, low numeric, close numeric, volume bigint) on commit drop""")
    with conn.cursor().copy("copy stage_px from stdin") as cp:
        for iid, bars in iid_bars:
            for b in bars:
                cp.write_row((iid, b.day, b.open, b.high, b.low, b.close, b.volume))
    n = conn.execute("""
        insert into price_daily (instrument_id, trade_date, open, high, low, close, volume, source)
        select instrument_id, trade_date, open, high, low, close, volume, 'yfinance' from stage_px
        on conflict (instrument_id, trade_date) do nothing""").rowcount
    conn.execute("truncate stage_px")
    return n


@job("price_backfill")
def price_backfill():
    today = datetime.now(IST).date()
    tracked_start = today - timedelta(days=365 * TRACKED_YEARS + 2)
    other_start = today - timedelta(days=365 * OTHER_YEARS + 7)
    limit = int(os.environ.get("BACKFILL_LIMIT", "0") or 0)
    written = done = no_data = 0
    with connect() as conn:
        todo = conn.execute(TODO_SQL, {"tracked_start": tracked_start, "other_start": other_start}).fetchall()
        if limit:
            todo = todo[:limit]
        log.info("price_backfill: %d instruments to fetch", len(todo))
        for i in range(0, len(todo), CHUNK):
            chunk = todo[i:i + CHUNK]
            for tracked in (True, False):
                part = [r for r in chunk if r[2] == tracked]
                if not part:
                    continue
                start = tracked_start if tracked else other_start
                bars = yahoo.drop_unsettled(yahoo.download_with_retry([r[1] for r in part], start=start,
                                                                      chunk=CHUNK))
                written += _store(conn, [(iid, bars[sym]) for iid, sym, _ in part if sym in bars])
                no_data += sum(1 for _, sym, _ in part if sym not in bars)
                conn.execute("update instrument set price_history_from = %s where id = any(%s)",
                             (start, [r[0] for r in part]))
                done += len(part)
            conn.commit()
            log.info("price_backfill: %d/%d instruments, %d rows", done, len(todo), written)
        stats = compute_stats(conn) if written else 0
        conn.commit()
    return written, {"instruments": done, "no_yahoo_data": no_data, "stats_rows": stats,
                     "tracked_start": tracked_start.isoformat(), "other_start": other_start.isoformat()}
