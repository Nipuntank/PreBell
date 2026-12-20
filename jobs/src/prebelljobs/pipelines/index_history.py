"""`index_history`: daily levels for the tracked indices → index_value.

* First run per index: 5 years from yfinance (^NSEI, ^BSESN, ...). Later runs: last month from yfinance.
* NSE's official ind_close_all_DDMMYYYY.csv then overwrites the NSE indices for recent trading days
  (Yahoo lags NSE by a day or so). SENSEX (BSE) stays on yfinance.
"""
from __future__ import annotations

import logging

from ..adapters import nse, yahoo
from ..common.db import connect
from ..common.fetch import NseSession
from ..common.rawstore import cached, save_raw
from ..registry import job

log = logging.getLogger(__name__)

UPSERT = """
insert into index_value (index_code, trade_date, open, high, low, close, change_pct)
values (%s, %s, %s, %s, %s, %s, %s)
on conflict (index_code, trade_date) do update set open = excluded.open, high = excluded.high,
  low = excluded.low, close = excluded.close, change_pct = coalesce(excluded.change_pct, index_value.change_pct)
where (index_value.open, index_value.high, index_value.low, index_value.close, index_value.change_pct)
  is distinct from (excluded.open, excluded.high, excluded.low, excluded.close,
                    coalesce(excluded.change_pct, index_value.change_pct))
"""

FILL_CHANGE = """
update index_value v set change_pct = round((v.close / p.prev - 1) * 100, 4)
from (select index_code, trade_date,
             lag(close) over (partition by index_code order by trade_date) as prev from index_value) p
where v.index_code = p.index_code and v.trade_date = p.trade_date and v.change_pct is null and p.prev > 0
"""


def _nse_recent(conn, s: NseSession) -> tuple[int, list[str]]:
    by_name = {d["nse_name"].lower(): d["code"] for d in nse.INDEX_DEFS if d["nse_name"]}
    days = [r[0] for r in conn.execute(
        """select distinct trade_date from price_daily where source = 'nse_bhavcopy'
           and trade_date >= current_date - 10 order by 1""").fetchall()]
    n, used = 0, []
    for d in days:
        name = f"ind_close_all_{d:%d%m%Y}.csv"
        data = cached("nse_indices", d, name)
        if data is None:
            r = s.archive(f"/content/indices/{name}", ok_404=True)
            if r is None or not r.content.startswith(b"Index Name"):
                continue
            data = r.content
            save_raw(conn, "nse_indices", d, name, data)
        used.append(d.isoformat())
        for row in nse.parse_ind_close_all(data):
            code = by_name.get(row.nse_name.lower())
            if code:
                n += conn.execute(UPSERT, (code, row.trade_date, row.open, row.high, row.low, row.close,
                                           row.change_pct)).rowcount
    return n, used


@job("index_history")
def index_history():
    written = 0
    with connect() as conn:
        counts = dict(conn.execute("select index_code, count(*) from index_value group by 1").fetchall())
        full = [d for d in nse.INDEX_DEFS if counts.get(d["code"], 0) < 200]
        recent = [d for d in nse.INDEX_DEFS if d not in full]
        for group, period in ((full, "5y"), (recent, "1mo")):
            if not group:
                continue
            bars = yahoo.drop_unsettled(yahoo.download_with_retry([d["yahoo"] for d in group], period=period,
                                                                  chunk=10))
            for d in group:
                for b in bars.get(d["yahoo"], []):
                    written += conn.execute(UPSERT, (d["code"], b.day, b.open, b.high, b.low, b.close, None)).rowcount
        conn.commit()
        with NseSession() as s:
            nse_rows, nse_days = _nse_recent(conn, s)
        written += nse_rows
        conn.execute(FILL_CHANGE)
        conn.commit()
        latest = dict(conn.execute("select index_code, max(trade_date)::text from index_value group by 1").fetchall())
    return written, {"backfilled_5y": [d["code"] for d in full], "nse_days": nse_days, "latest": latest}


