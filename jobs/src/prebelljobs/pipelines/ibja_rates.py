"""`ibja_rates`: IBJA benchmark gold (999/995/916, ₹ per 10 g) and silver (999, ₹ per kg), AM + PM.

Runs twice a day (after the AM and PM publications). The page's chart data also carries ~4 months of
PM history for gold 999/916 and silver, which is upserted too (cheap backfill on first run).
"""
from __future__ import annotations

from datetime import datetime

from ..adapters import ibja
from ..common.config import IST
from ..common.db import connect
from ..common.fetch import client, get
from ..common.jobrun import JobSkipped
from ..common.rawstore import save_raw
from ..registry import job

UPSERT = """
insert into metal_rate (metal, rate_date, session, rate_inr, unit, source, fetched_at)
values (%s, %s, %s, %s, %s, 'ibja', now())
on conflict (metal, rate_date, session, source) do update set rate_inr = excluded.rate_inr, fetched_at = now()
where metal_rate.rate_inr is distinct from excluded.rate_inr
"""
UNITS = {metal: unit for metal, unit in ibja.LABELS.values()}


@job("ibja_rates")
def ibja_rates():
    today = datetime.now(IST).date()
    with client() as c:
        r = get(c, ibja.IBJA_URL)
    page = ibja.parse_ibja(r.text, today)
    if not page.rates or page.rate_date is None:
        raise JobSkipped("IBJA page had no rates")
    written = 0
    with connect() as conn:
        save_raw(conn, "ibja", page.rate_date, f"ibjarates-{datetime.now(IST):%H%M}.html", r.content)
        for metal, d, rate in page.history:
            if d != page.rate_date:  # today's PM comes from the rates table below
                written += conn.execute(UPSERT, (metal, d, "pm", rate, UNITS[metal])).rowcount
        for (metal, session), rate in page.rates.items():
            written += conn.execute(UPSERT, (metal, page.rate_date, session, rate, UNITS[metal])).rowcount
        conn.commit()
    return written, {"rate_date": page.rate_date.isoformat(),
                     "rates": {f"{m}_{s}": str(v) for (m, s), v in page.rates.items()},
                     "history_points": len(page.history)}
