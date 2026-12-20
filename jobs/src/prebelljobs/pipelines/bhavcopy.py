"""`bhavcopy`: NSE capital-market EOD bhavcopy (UDiFF format) → price_daily, then instrument_stat
(top gainers/losers, 52-week highs/lows) from the DB.

Loads every trading day since the last loaded bhavcopy (max LOOKBACK_DAYS back), so a missed run
self-heals. Delivery % comes from sec_bhavdata_full (optional). Env BHAV_DATE=YYYY-MM-DD forces one day.
"""
from __future__ import annotations

import logging
import os
import time
from datetime import date, datetime, timedelta

from ..adapters import nse
from ..analytics.market_stats import compute_stats
from ..common.config import IST
from ..common.db import connect
from ..common.fetch import NseSession
from ..common.jobrun import JobSkipped
from ..common.rawstore import cached, save_raw
from ..registry import job

log = logging.getLogger(__name__)
LOOKBACK_DAYS = 10


def udiff_name(d: date) -> str:
    return f"BhavCopy_NSE_CM_0_0_0_{d:%Y%m%d}_F_0000.csv.zip"


def candidate_dates(conn, today: date) -> list[date]:
    forced = os.environ.get("BHAV_DATE")
    if forced:
        return [date.fromisoformat(forced)]
    last = conn.execute("select max(trade_date) from price_daily where source = 'nse_bhavcopy'").fetchone()[0]
    start = max(last + timedelta(days=1) if last else today - timedelta(days=LOOKBACK_DAYS),
                today - timedelta(days=LOOKBACK_DAYS))
    holidays = {r[0] for r in conn.execute(
        """select holiday_date from market_holiday where exchange = 'NSE' and segment = 'equity'
           and not is_special_session and holiday_date between %s and %s""", (start, today)).fetchall()}
    out, d = [], start
    while d <= today:
        if d.weekday() < 5 and d not in holidays:
            out.append(d)
        d += timedelta(days=1)
    return out


def load_day(conn, s: NseSession, d: date) -> int | None:
    """Returns rows written, or None when NSE hasn't published the file for d."""
    name = udiff_name(d)
    data = cached("nse_bhavcopy", d, name)
    if data is None:
        r = s.archive(f"/content/cm/{name}", ok_404=True)
        if r is None or r.content[:2] != b"PK":
            return None
        data = r.content
        save_raw(conn, "nse_bhavcopy", d, name, data)
    rows = nse.parse_udiff_bhavcopy(data)

    deliv_name = f"sec_bhavdata_full_{d:%d%m%Y}.csv"
    deliv_data = cached("nse_bhavcopy", d, deliv_name)
    if deliv_data is None:
        try:
            r = s.archive(f"/products/content/{deliv_name}", ok_404=True)
            if r is not None and r.content[:6] == b"SYMBOL":
                deliv_data = r.content
                save_raw(conn, "nse_bhavcopy", d, deliv_name, deliv_data)
        except Exception as exc:  # noqa: BLE001 — delivery % is optional
            log.warning("delivery file %s: %s", deliv_name, exc)
    delivery = nse.parse_sec_bhavdata_delivery(deliv_data) if deliv_data else {}

    ids = dict(conn.execute("select isin, id from instrument where isin is not null").fetchall())
    # SGBs / REITs / InvITs are not in the equity lists — add them from the bhavcopy itself.
    for r in rows:
        kind = nse.kind_for_series(r.series)
        if r.isin not in ids and kind:
            conn.execute("""update instrument set nse_symbol = null where nse_symbol = %s and isin <> %s""",
                         (r.symbol, r.isin))
            ids[r.isin] = conn.execute(
                """insert into instrument (isin, nse_symbol, name, kind, series, yahoo_symbol)
                   values (%s, %s, %s, %s, %s, %s)
                   on conflict (isin) do update set nse_symbol = excluded.nse_symbol returning id""",
                (r.isin, r.symbol, r.name, kind, r.series, f"{r.symbol}.NS")).fetchone()[0]
    batch = []
    seen = set()
    for r in rows:
        iid = ids.get(r.isin)
        if iid is None or iid in seen:
            continue
        seen.add(iid)
        batch.append((iid, r.trade_date, r.open, r.high, r.low, r.close, r.prev_close, r.volume,
                      delivery.get((r.symbol, r.series))))
    with conn.cursor() as cur:
        cur.executemany("""
            insert into price_daily (instrument_id, trade_date, open, high, low, close, prev_close, volume,
                                     delivery_pct, source)
            values (%s, %s, %s, %s, %s, %s, %s, %s, %s, 'nse_bhavcopy')
            on conflict (instrument_id, trade_date) do update set
              open = excluded.open, high = excluded.high, low = excluded.low, close = excluded.close,
              prev_close = excluded.prev_close, volume = excluded.volume,
              delivery_pct = coalesce(excluded.delivery_pct, price_daily.delivery_pct), source = 'nse_bhavcopy'""",
                        batch)
    return len(batch)


@job("bhavcopy")
def bhavcopy():
    today = datetime.now(IST).date()
    loaded: dict[str, int] = {}
    missing: list[str] = []
    with connect() as conn, NseSession() as s:
        dates = candidate_dates(conn, today)
        for d in dates:
            n = load_day(conn, s, d)
            if n is None:
                missing.append(d.isoformat())
            else:
                loaded[d.isoformat()] = n
                conn.commit()
            time.sleep(1)
        if not loaded:
            # Nothing new: before ~6 pm IST today's file isn't out yet; that's not a failure.
            raise JobSkipped("no new bhavcopy published", {"tried": [d.isoformat() for d in dates]})
        stats = compute_stats(conn)
        conn.commit()
    return sum(loaded.values()), {"loaded": loaded, "not_published": missing, "stats_rows": stats}
