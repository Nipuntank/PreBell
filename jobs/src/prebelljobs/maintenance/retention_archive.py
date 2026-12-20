"""`retention_archive` (Sunday 2:00 IST): move rows past retention (§17.3) to Parquet, then delete them.

Archive layout: <ARCHIVE_DIR>/<table>/<year>.parquet (local stand-in for R2 archive/). Existing yearly
files are merged and de-duplicated on the table's key, so re-runs are safe.

Rules
* price_daily — tracked (Nifty 500 / held / starred): 5 years; all others: 1 year (+ margin so the
  52-week and 1-year-return stats always have a full window).
* mf_nav — only tracked schemes keep history; rows of schemes no longer held/starred are archived.
* job_run — 90 days, deleted (not archived).
"""
from __future__ import annotations

import logging
from datetime import date, datetime, timedelta
from pathlib import Path

import pandas as pd

from ..common.config import IST, settings
from ..common.db import connect
from ..registry import job

log = logging.getLogger(__name__)

TRACKED_DAYS = 5 * 365 + 10
OTHER_DAYS = 380
JOB_RUN_DAYS = 90

PRICE_WHERE = """
  (instrument_id in (select instrument_id from tracked_instrument) and trade_date < %(tracked_cut)s)
  or (instrument_id not in (select instrument_id from tracked_instrument where instrument_id is not null)
      and trade_date < %(other_cut)s)
"""
NAV_WHERE = "scheme_code not in (select scheme_code from tracked_scheme where scheme_code is not null)"


def write_archive(base: Path, table: str, df: pd.DataFrame, date_col: str, key: list[str]) -> list[str]:
    """Append df into <base>/<table>/<year>.parquet, de-duplicated on key. Returns files written."""
    if df.empty:
        return []
    written = []
    df = df.copy()
    years = pd.to_datetime(df[date_col]).dt.year
    for year, part in df.groupby(years):
        path = base / table / f"{int(year)}.parquet"
        path.parent.mkdir(parents=True, exist_ok=True)
        if path.exists():
            part = pd.concat([pd.read_parquet(path), part], ignore_index=True)
        part = part.drop_duplicates(subset=key, keep="last").sort_values(key)
        part.to_parquet(path, index=False)
        written.append(str(path))
    return written


def _archive_table(conn, base: Path, table: str, where: str, params: dict, date_col: str, key: list[str]) -> dict:
    cur = conn.execute(f"select * from {table} where {where}", params)
    cols = [c.name for c in cur.description]
    rows = cur.fetchall()
    if not rows:
        return {"rows": 0, "files": []}
    df = pd.DataFrame(rows, columns=cols)
    for c in df.columns:  # Decimal → float64 for Parquet (archive is for analysis, not accounting)
        if df[c].dtype == object and df[c].map(lambda v: v.__class__.__name__ == "Decimal").any():
            df[c] = df[c].astype(float)
    files = write_archive(base, table, df, date_col, key)
    n = conn.execute(f"delete from {table} where {where}", params).rowcount
    return {"rows": n, "files": files}


@job("retention_archive")
def retention_archive():
    today: date = datetime.now(IST).date()
    base = settings().archive_dir
    params = {"tracked_cut": today - timedelta(days=TRACKED_DAYS), "other_cut": today - timedelta(days=OTHER_DAYS)}
    with connect() as conn:
        price = _archive_table(conn, base, "price_daily", PRICE_WHERE, params, "trade_date",
                               ["instrument_id", "trade_date"])
        nav = _archive_table(conn, base, "mf_nav", NAV_WHERE, {}, "nav_date", ["scheme_code", "nav_date"])
        jobs = conn.execute("delete from job_run where started_at < now() - make_interval(days => %s)",
                            (JOB_RUN_DAYS,)).rowcount
        conn.commit()
    return price["rows"] + nav["rows"] + jobs, {
        "price_daily": price, "mf_nav": nav, "job_run_deleted": jobs,
        "cutoffs": {k: v.isoformat() for k, v in params.items()}}
