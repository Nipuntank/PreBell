"""`mf_ter`: latest Total Expense Ratio from AMFI → mf_scheme.expense_ratio (percent).

Direct-plan schemes get the Direct TER and regular-plan schemes the Regular TER (they differ — Phase 6's
Regular-vs-Direct check depends on it). AMFI's TER file has no AMFI scheme code, so schemes are matched
by name (exact, then normalised) and disambiguated by AMC via the NSDL code prefix when needed.

Args: --month YYYY-MM (default: current month, falling back to the previous one if not yet published).
"""
from __future__ import annotations

import argparse
import logging
from collections import Counter, defaultdict
from datetime import date, datetime, timedelta

from ..adapters.amc_portfolios import norm_fund_key
from ..adapters.amfi_ter import TER_URL, TerRow, parse_ter_xlsx
from ..common.config import IST
from ..common.db import connect
from ..common.fetch import client, get
from ..common.jobrun import JobSkipped
from ..common.rawstore import save_raw
from ..registry import JOB_ARGS, job

log = logging.getLogger(__name__)

PRIORITY = ["Parag Parikh Flexi Cap Fund", "ICICI Prudential Large Cap Fund (erstwhile Bluechip Fund)",
            "SBI NIFTY INDEX FUND", "HDFC Flexi Cap Fund", "HDFC Nifty 50 Index Fund", "Axis Large Cap Fund"]


def match_ter(ter: list[TerRow], schemes: list[tuple[int, str, str | None, str | None]]
              ) -> tuple[dict[int, float], dict]:
    """schemes: (scheme_code, name, amc, plan). Returns {scheme_code: TER %} and match stats.

    A TER row's AMC is learnt from its NSDL prefix ('HDFC', 'ICIC', ...) using unambiguous name matches,
    then used to pick the right AMC when a name is shared across AMCs."""
    by_exact: dict[str, list[tuple]] = defaultdict(list)
    by_key: dict[str, list[tuple]] = defaultdict(list)
    for s in schemes:
        by_exact[s[1].strip().lower()].append(s)
        by_key[norm_fund_key(s[1])].append(s)

    def cands(t: TerRow) -> list[tuple]:
        return by_exact.get(t.scheme_name.lower()) or by_key.get(norm_fund_key(t.scheme_name)) or []

    votes: dict[str, Counter] = defaultdict(Counter)
    for t in ter:
        amcs = {s[2] for s in cands(t)}
        if len(amcs) == 1:
            votes[t.amc_prefix][amcs.pop()] += 1
    prefix_amc = {p: c.most_common(1)[0][0] for p, c in votes.items()}

    out: dict[int, float] = {}
    stats = Counter()
    for t in ter:
        cs = cands(t)
        if not cs:
            stats["ter_rows_unmatched"] += 1
            continue
        if len({s[2] for s in cs}) > 1:
            amc = prefix_amc.get(t.amc_prefix)
            cs = [s for s in cs if s[2] == amc]
            if not cs:
                stats["ter_rows_ambiguous"] += 1
                continue
        stats["ter_rows_matched"] += 1
        for code, _name, _amc, plan in cs:
            v = t.direct_ter if plan == "direct" else t.regular_ter
            if v is None:
                continue
            out[code] = v
    return out, dict(stats)


@job("mf_ter")
def mf_ter():
    p = argparse.ArgumentParser(prog="mf_ter")
    p.add_argument("--month")
    a = p.parse_args(JOB_ARGS)
    today = datetime.now(IST).date()
    if a.month:
        months = [date.fromisoformat(a.month + "-01")]
    else:
        cur = today.replace(day=1)
        prev = (cur - timedelta(days=1)).replace(day=1)
        months = [cur, prev]

    with connect() as conn, client(timeout=180) as c:
        ter: list[TerRow] = []
        used = None
        for m in months:
            r = get(c, TER_URL.format(month=m), ok_404=True)
            if r is None or r.content[:2] != b"PK":
                continue
            rows = parse_ter_xlsx(r.content)
            if rows:
                save_raw(conn, "amfi_ter", m, f"ter_{m:%Y_%m}.xlsx", r.content)
                ter, used = rows, m
                break
        if not ter:
            raise JobSkipped("AMFI TER file not available", {"tried": [m.isoformat() for m in months]})

        schemes = conn.execute("select scheme_code, name, amc, plan from mf_scheme where is_active").fetchall()
        values, stats = match_ter(ter, schemes)
        with conn.cursor() as cur:
            cur.executemany("update mf_scheme set expense_ratio = %s where scheme_code = %s",
                            [(v, code) for code, v in values.items()])
        conn.commit()
        prio = conn.execute(
            """select name, plan, option_type, scheme_code, expense_ratio from mf_scheme
               where name = any(%s) and is_active order by name, plan, option_type""", (PRIORITY,)).fetchall()
        # mf_scheme.is_active is true for every AMFI-listed code, incl. matured closed-ended plans;
        # "live" = NAV published in the last 15 days is the meaningful denominator.
        live, live_ter = conn.execute(
            """select count(*), count(*) filter (where expense_ratio is not null) from mf_scheme
               where is_active and latest_nav_date >= current_date - 15""").fetchone()
    ter_date = max(t.ter_date for t in ter)
    detail = {
        "month": used.isoformat(), "ter_date": ter_date.isoformat(), "ter_schemes": len(ter), **stats,
        "schemes_updated": len(values), "active_schemes": len(schemes),
        "coverage_pct": round(100 * len(values) / len(schemes), 1) if schemes else None,
        "live_schemes": live, "live_with_ter": live_ter,
        "live_coverage_pct": round(100 * live_ter / live, 1) if live else None,
        "priority": [{"name": n, "plan": pl, "option": o, "scheme_code": sc,
                      "ter": float(er) if er is not None else None} for n, pl, o, sc, er in prio],
        "priority_covered": sum(1 for *_, er in prio if er is not None), "priority_total": len(prio),
    }
    return len(values), detail
