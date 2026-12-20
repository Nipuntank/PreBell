"""`market_holidays`: NSE trading-holiday list (equity / CM segment) → market_holiday.

Primary source is NSE's yearly list (/api/holiday-master?type=trading, current year, plus next year once
NSE publishes it — usually mid-December). The Upstox Market Holidays API adds special sessions
(e.g. Muhurat trading) when UPSTOX_ACCESS_TOKEN is set; otherwise that part is skipped.
"""
from __future__ import annotations

import logging
from datetime import datetime

from ..adapters import nse, upstox
from ..common.config import IST
from ..common.db import connect
from ..common.fetch import NseSession
from ..common.rawstore import save_raw
from ..registry import job

log = logging.getLogger(__name__)

UPSERT = """
insert into market_holiday (exchange, segment, holiday_date, description, is_special_session, source)
values ('NSE', 'equity', %s, %s, %s, %s)
on conflict (exchange, segment, holiday_date) do update set
  description = excluded.description, is_special_session = excluded.is_special_session, source = excluded.source
where (market_holiday.description, market_holiday.is_special_session, market_holiday.source)
      is distinct from (excluded.description, excluded.is_special_session, excluded.source)
"""


@job("market_holidays")
def market_holidays():
    today = datetime.now(IST).date()
    years = [today.year, today.year + 1]
    per_year: dict[int, int] = {}
    written = 0
    with connect() as conn, NseSession() as s:
        for y in years:
            path = "/api/holiday-master?type=trading" + ("" if y == today.year else f"&year={y}")
            r = s.api(path, referer_path="/resources/exchange-communication-holidays")
            hols = [h for h in nse.parse_holidays(r.content) if h.holiday_date.year == y]
            per_year[y] = len(hols)
            if not hols:
                continue
            save_raw(conn, "nse_holidays", None, f"holiday-master-{y}.json", r.content)
            for h in hols:
                written += conn.execute(UPSERT, (h.holiday_date, h.description, False, "nse_list")).rowcount
        upstox_rows = None
        tok = upstox.token()
        if tok:
            try:
                upstox_rows = 0
                for h in upstox.fetch_holidays(tok):
                    upstox_rows += conn.execute(
                        UPSERT, (h.holiday_date, h.description, h.special_session, "upstox_api")).rowcount
            except Exception as exc:  # noqa: BLE001 — secondary source
                log.warning("upstox holidays failed: %s", exc)
        conn.commit()
    if per_year.get(today.year, 0) == 0:
        raise RuntimeError(f"NSE returned no holidays for {today.year}")
    return written, {"nse_holidays_by_year": per_year,
                     "next_year_published": per_year.get(today.year + 1, 0) > 0,
                     "upstox": "skipped (no UPSTOX_ACCESS_TOKEN)" if upstox_rows is None else upstox_rows}
