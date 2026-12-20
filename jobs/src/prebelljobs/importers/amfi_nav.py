"""`amfi_nav`: AMFI NAVAll.txt → mf_scheme (every scheme, latest NAV) + mf_nav (tracked schemes only).

A scheme that becomes tracked (held/starred, see view tracked_scheme) gets its full NAV history
backfilled once from mfapi.in; afterwards only the daily NAV is appended (§17.3 retention).
NAVAll.txt only carries the latest NAV, so when the job missed an evening (a weekday between the last
stored NAV and today's), the tracked scheme is topped up from mfapi.in as well: missed days self-heal.
"""
from __future__ import annotations

import logging
import time
from datetime import date, datetime, timedelta

from ..adapters import amfi
from ..common.config import IST
from ..common.db import connect
from ..common.fetch import client, get
from ..common.rawstore import save_raw
from ..registry import job

log = logging.getLogger(__name__)


def upsert_schemes(conn, schemes: list[amfi.Scheme]) -> int:
    conn.execute("""create temp table stage_mf (
        scheme_code int primary key, isin_growth text, isin_reinvest text, name text, amc text, category text,
        plan text, option_type text, latest_nav numeric, latest_nav_date date) on commit drop""")
    with conn.cursor().copy("""copy stage_mf (scheme_code, isin_growth, isin_reinvest, name, amc, category,
                               plan, option_type, latest_nav, latest_nav_date) from stdin""") as cp:
        for s in schemes:
            cp.write_row((s.scheme_code, s.isin_growth, s.isin_reinvest, s.name, s.amc, s.category, s.plan,
                          s.option_type, s.nav, s.nav_date))
    # An ISIN may move to a new scheme code; free it on the old row first (columns are unique).
    conn.execute("""update mf_scheme m set isin_growth = null from stage_mf s
                    where m.isin_growth in (s.isin_growth, s.isin_reinvest) and m.scheme_code <> s.scheme_code""")
    conn.execute("""update mf_scheme m set isin_reinvest = null from stage_mf s
                    where m.isin_reinvest in (s.isin_growth, s.isin_reinvest) and m.scheme_code <> s.scheme_code""")
    cur = conn.execute("""
        insert into mf_scheme (scheme_code, isin_growth, isin_reinvest, name, amc, category, plan, option_type,
                               latest_nav, latest_nav_date, is_active)
        select scheme_code, isin_growth, isin_reinvest, name, amc, category, plan, option_type,
               latest_nav, latest_nav_date, true from stage_mf
        on conflict (scheme_code) do update set
          isin_growth = excluded.isin_growth, isin_reinvest = excluded.isin_reinvest, name = excluded.name,
          amc = excluded.amc, category = excluded.category, plan = excluded.plan,
          option_type = excluded.option_type, is_active = true,
          latest_nav = coalesce(excluded.latest_nav, mf_scheme.latest_nav),
          latest_nav_date = coalesce(excluded.latest_nav_date, mf_scheme.latest_nav_date)
        where (mf_scheme.isin_growth, mf_scheme.isin_reinvest, mf_scheme.name, mf_scheme.amc, mf_scheme.category,
               mf_scheme.plan, mf_scheme.option_type, mf_scheme.latest_nav, mf_scheme.latest_nav_date,
               mf_scheme.is_active)
          is distinct from (excluded.isin_growth, excluded.isin_reinvest, excluded.name, excluded.amc,
               excluded.category, excluded.plan, excluded.option_type, excluded.latest_nav,
               excluded.latest_nav_date, true)""")
    n = cur.rowcount
    conn.execute("""update mf_scheme set is_active = false
                    where is_active and scheme_code not in (select scheme_code from stage_mf)""")
    return n


def backfill_history(conn, c, scheme_code: int) -> int:
    r = get(c, amfi.MFAPI_URL.format(code=scheme_code), ok_404=True)
    if r is None:
        return 0
    hist = amfi.parse_mfapi_history(r.content)
    with conn.cursor() as cur:
        cur.executemany("""insert into mf_nav (scheme_code, nav_date, nav) values (%s, %s, %s)
                           on conflict (scheme_code, nav_date) do nothing""",
                        [(scheme_code, d, nav) for d, nav in hist])
    return len(hist)


def missed_weekday(last: date, latest: date) -> bool:
    """True when a Mon–Fri day lies strictly between the last stored NAV and the new latest NAV
    (the job didn't run that evening). A market holiday in between costs one extra mfapi fetch."""
    d = last + timedelta(days=1)
    while d < latest:
        if d.weekday() < 5:
            return True
        d += timedelta(days=1)
    return False


def update_tracked(conn) -> dict:
    tracked = [r[0] for r in conn.execute(
        "select distinct t.scheme_code from tracked_scheme t join mf_scheme m using (scheme_code)").fetchall()]
    need_backfill = [r[0] for r in conn.execute(
        """select t from unnest(%s::int[]) t
           where not exists (select 1 from mf_nav n where n.scheme_code = t)""", (tracked,)).fetchall()]
    # Before today's NAV is appended: schemes whose stored history stops short of a missed weekday.
    need_backfill += [code for code, last, latest in conn.execute(
        """select m.scheme_code, n.last, m.latest_nav_date from mf_scheme m
           join (select scheme_code, max(nav_date) as last from mf_nav where scheme_code = any(%s)
                 group by 1) n using (scheme_code)
           where m.latest_nav_date is not null""", (tracked,)).fetchall() if missed_weekday(last, latest)]
    backfilled = 0
    if need_backfill:
        with client() as c:
            for code in need_backfill:
                backfilled += backfill_history(conn, c, code)
                time.sleep(0.5)
    daily = conn.execute("""
        insert into mf_nav (scheme_code, nav_date, nav)
        select scheme_code, latest_nav_date, latest_nav from mf_scheme
        where scheme_code = any(%s) and latest_nav is not null and latest_nav_date is not null
        on conflict (scheme_code, nav_date) do update set nav = excluded.nav
        where mf_nav.nav is distinct from excluded.nav""", (tracked,)).rowcount
    return {"tracked": len(tracked), "backfilled_schemes": len(need_backfill), "backfilled_rows": backfilled,
            "daily_rows": daily}


@job("amfi_nav")
def amfi_nav():
    with client(timeout=120) as c:
        data = get(c, amfi.NAVALL_URL).content
    schemes = amfi.dedupe_isins(amfi.parse_navall(data.decode("utf-8", errors="replace")))
    if len(schemes) < 1000:
        raise RuntimeError(f"NAVAll.txt looks truncated: {len(schemes)} schemes")
    nav_date = max((s.nav_date for s in schemes if s.nav_date), default=datetime.now(IST).date())
    with connect() as conn:
        save_raw(conn, "amfi_nav", nav_date, "NAVAll.txt", data)
        changed = upsert_schemes(conn, schemes)
        conn.commit()
        tracked = update_tracked(conn)
        conn.commit()
    return changed + tracked["daily_rows"] + tracked["backfilled_rows"], {
        "schemes": len(schemes), "changed": changed, "nav_date": nav_date.isoformat(), **tracked}
