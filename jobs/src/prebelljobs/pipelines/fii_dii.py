"""`fii_dii`: NSE FII/FPI + DII cash-market provisional flows (₹ crore) for the latest trading day.

NSE's endpoint returns only the latest day, so the 10-day series on the dashboard builds up as the job
runs each evening.
"""
from __future__ import annotations

from ..adapters import nse
from ..common.db import connect
from ..common.fetch import NseSession
from ..common.rawstore import save_raw
from ..registry import job


@job("fii_dii")
def fii_dii():
    with NseSession() as s:
        r = s.api("/api/fiidiiTradeReact", referer_path="/reports/fii-dii")
    f = nse.parse_fiidii(r.content)
    if f is None:
        raise RuntimeError("FII/DII response had no FII or DII rows")
    with connect() as conn:
        save_raw(conn, "nse_fiidii", f.trade_date, "fiidiiTradeReact.json", r.content)
        n = conn.execute("""
            insert into fii_dii_flow (trade_date, fii_buy, fii_sell, fii_net, dii_buy, dii_sell, dii_net)
            values (%s, %s, %s, %s, %s, %s, %s)
            on conflict (trade_date) do update set fii_buy = excluded.fii_buy, fii_sell = excluded.fii_sell,
              fii_net = excluded.fii_net, dii_buy = excluded.dii_buy, dii_sell = excluded.dii_sell,
              dii_net = excluded.dii_net""",
                         (f.trade_date, f.fii_buy, f.fii_sell, f.fii_net, f.dii_buy, f.dii_sell, f.dii_net)).rowcount
        conn.commit()
    return n, {"trade_date": f.trade_date.isoformat(), "fii_net": str(f.fii_net), "dii_net": str(f.dii_net)}
