"""Fundamentals refresh (yfinance) -> fundamental_annual / fundamental_quarterly.

Units: money in ₹ crore (yfinance gives ₹ units -> / 1e7), shares in crore, EPS in ₹ per share.

published_on: yfinance gives no filing date, so we estimate it conservatively
  - annual   = fiscal year end + 60 days (SEBI LODR: audited annual results within 60 days)
  - quarterly = quarter end + 45 days (LODR: quarterly results within 45 days)
Point-in-time users (valuation / scores / backfilled signals) only see a row once published_on <= as-of date.

Run: `prebelljobs fundamentals [--limit N] [--symbols INFY,TCS] [--stale-days 6]`.
"""
from __future__ import annotations

import argparse
import logging
import math
import time
from datetime import date, timedelta

from ..common.db import connect
from ..registry import JOB_ARGS, job

log = logging.getLogger(__name__)

CRORE = 1e7
ANNUAL_LAG_DAYS = 60
QUARTER_LAG_DAYS = 45

# yfinance row label candidates per field (first present wins)
ANNUAL_FIELDS = {
    "revenue": ("income", ["Total Revenue", "Operating Revenue"]),
    "ebitda": ("income", ["EBITDA", "Normalized EBITDA"]),
    "ebit": ("income", ["EBIT", "Operating Income"]),
    "pat": ("income", ["Net Income Common Stockholders", "Net Income",
                       "Net Income From Continuing Operation Net Minority Interest"]),
    "eps": ("income", ["Diluted EPS", "Basic EPS"]),
    "interest_expense": ("income", ["Interest Expense", "Interest Expense Non Operating"]),
    "total_debt": ("balance", ["Total Debt"]),
    "equity": ("balance", ["Stockholders Equity", "Common Stock Equity", "Total Equity Gross Minority Interest"]),
    "cash": ("balance", ["Cash And Cash Equivalents", "Cash Cash Equivalents And Short Term Investments"]),
    "total_assets": ("balance", ["Total Assets"]),
    "shares_out": ("balance", ["Ordinary Shares Number", "Share Issued"]),
    "cfo": ("cash", ["Operating Cash Flow", "Cash Flow From Continuing Operating Activities"]),
}
QUARTER_FIELDS = {
    "revenue": ["Total Revenue", "Operating Revenue"],
    "pat": ["Net Income Common Stockholders", "Net Income"],
    "eps": ["Diluted EPS", "Basic EPS"],
    "ebitda": ["EBITDA", "Normalized EBITDA"],
}
UNSCALED = {"eps"}


def _num(v) -> float | None:
    try:
        f = float(v)
    except (TypeError, ValueError):
        return None
    return None if math.isnan(f) or math.isinf(f) else f


def _pick(df, labels: list[str], col):
    if df is None or getattr(df, "empty", True):
        return None
    for lab in labels:
        if lab in df.index:
            v = _num(df.at[lab, col])
            if v is not None:
                return v
    return None


def fiscal_year_of(period_end: date) -> int:
    """Indian FY label = calendar year in which the FY ends (FY ending Mar 2026 -> 2026)."""
    return period_end.year if period_end.month <= 3 else period_end.year + 1


def parse_annual(income, balance, cash) -> list[dict]:
    """Pure: yfinance annual frames -> rows (₹ crore). Columns are period-end timestamps."""
    frames = {"income": income, "balance": balance, "cash": cash}
    cols = set()
    for df in frames.values():
        if df is not None and not getattr(df, "empty", True):
            cols.update(df.columns)
    rows = []
    for col in sorted(cols):
        end = col.date() if hasattr(col, "date") else col
        row = {"period_end": end, "fiscal_year": fiscal_year_of(end),
               "published_on": end + timedelta(days=ANNUAL_LAG_DAYS)}
        for field, (frame, labels) in ANNUAL_FIELDS.items():
            df = frames[frame]
            v = _pick(df, labels, col) if df is not None and col in getattr(df, "columns", []) else None
            if v is not None and field not in UNSCALED:
                v = v / CRORE
            if field == "interest_expense" and v is not None:
                v = abs(v)
            row[field] = round(v, 4) if v is not None else None
        if row["revenue"] is None and row["pat"] is None and row["equity"] is None:
            continue
        rows.append(row)
    return rows


def parse_quarterly(qincome) -> list[dict]:
    if qincome is None or getattr(qincome, "empty", True):
        return []
    rows = []
    for col in sorted(qincome.columns):
        end = col.date() if hasattr(col, "date") else col
        row = {"quarter_end": end, "published_on": end + timedelta(days=QUARTER_LAG_DAYS)}
        for field, labels in QUARTER_FIELDS.items():
            v = _pick(qincome, labels, col)
            if v is not None and field not in UNSCALED:
                v = v / CRORE
            row[field] = round(v, 4) if v is not None else None
        if row["revenue"] is None and row["pat"] is None:
            continue
        rows.append(row)
    return rows


UPSERT_ANNUAL = """
insert into fundamental_annual (instrument_id, fiscal_year, revenue, ebitda, ebit, pat, eps, total_debt, equity,
  cash, total_assets, interest_expense, cfo, shares_out, published_on, source, fetched_at)
values (%(iid)s, %(fiscal_year)s, %(revenue)s, %(ebitda)s, %(ebit)s, %(pat)s, %(eps)s, %(total_debt)s, %(equity)s,
  %(cash)s, %(total_assets)s, %(interest_expense)s, %(cfo)s, %(shares_out)s, %(published_on)s, 'yfinance', now())
on conflict (instrument_id, fiscal_year) do update set
  revenue = coalesce(excluded.revenue, fundamental_annual.revenue),
  ebitda = coalesce(excluded.ebitda, fundamental_annual.ebitda),
  ebit = coalesce(excluded.ebit, fundamental_annual.ebit),
  pat = coalesce(excluded.pat, fundamental_annual.pat),
  eps = coalesce(excluded.eps, fundamental_annual.eps),
  total_debt = coalesce(excluded.total_debt, fundamental_annual.total_debt),
  equity = coalesce(excluded.equity, fundamental_annual.equity),
  cash = coalesce(excluded.cash, fundamental_annual.cash),
  total_assets = coalesce(excluded.total_assets, fundamental_annual.total_assets),
  interest_expense = coalesce(excluded.interest_expense, fundamental_annual.interest_expense),
  cfo = coalesce(excluded.cfo, fundamental_annual.cfo),
  shares_out = coalesce(excluded.shares_out, fundamental_annual.shares_out),
  published_on = coalesce(fundamental_annual.published_on, excluded.published_on),
  fetched_at = now()
"""

UPSERT_QUARTER = """
insert into fundamental_quarterly (instrument_id, quarter_end, revenue, pat, eps, ebitda, published_on, source, fetched_at)
values (%(iid)s, %(quarter_end)s, %(revenue)s, %(pat)s, %(eps)s, %(ebitda)s, %(published_on)s, 'yfinance', now())
on conflict (instrument_id, quarter_end) do update set
  revenue = coalesce(excluded.revenue, fundamental_quarterly.revenue),
  pat = coalesce(excluded.pat, fundamental_quarterly.pat),
  eps = coalesce(excluded.eps, fundamental_quarterly.eps),
  ebitda = coalesce(excluded.ebitda, fundamental_quarterly.ebitda),
  published_on = coalesce(fundamental_quarterly.published_on, excluded.published_on),
  fetched_at = now()
"""

SCOPE_SQL = """
select i.id, i.nse_symbol, coalesce(i.yahoo_symbol, i.nse_symbol || '.NS') as ysym
from instrument i
where i.kind = 'stock' and i.nse_symbol is not null and i.is_active
  and i.id in (select instrument_id from tracked_instrument)
  and (%(symbols)s::text[] is null or i.nse_symbol = any(%(symbols)s))
  and (%(symbols)s::text[] is not null or not exists (
        select 1 from fundamental_annual f where f.instrument_id = i.id
          and f.fetched_at > now() - make_interval(days => %(stale)s)))
order by i.is_nifty500 desc, i.nse_symbol
"""


_FX: dict[str, object] = {}


def _fx_series(ccy: str):
    """Daily <ccy>/INR closes (yfinance), cached per run."""
    if ccy not in _FX:
        from ..adapters.yahoo import _yf
        pair = "INR=X" if ccy == "USD" else f"{ccy}INR=X"
        df = _yf().download(pair, period="7y", interval="1d", auto_adjust=False, progress=False)
        close = df["Close"]
        if hasattr(close, "columns"):
            close = close.iloc[:, 0]
        close.index = [d.date() for d in close.index]
        _FX[ccy] = close.dropna()
    return _FX[ccy]


def fx_rate_on(series, day: date) -> float | None:
    """Last available rate on or before `day` (else the first one after)."""
    if series is None or len(series) == 0:
        return None
    before = series[[d <= day for d in series.index]]
    return float(before.iloc[-1]) if len(before) else float(series.iloc[0])


def convert_rows(rows: list[dict], key: str, rate_for) -> list[dict]:
    """Multiply money + EPS fields by the FX rate at each row's period end (shares untouched)."""
    out = []
    for r in rows:
        rate = rate_for(r[key])
        if rate is None:
            continue
        out.append({k: (round(v * rate, 4) if isinstance(v, float) and k not in ("shares_out", "fiscal_year") else v)
                    for k, v in r.items()})
    return out


def statements_look_inr(annual: list[dict], trailing_eps_inr: float | None) -> bool:
    """Yahoo sometimes labels INR statements as USD (seen for HCLTECH). If the latest reported annual EPS is
    already within 0.4x–2.5x of Yahoo's INR trailing EPS, the statements are in INR: don't convert."""
    if not annual or not trailing_eps_inr or trailing_eps_inr <= 0:
        return False
    eps = annual[-1].get("eps")
    return bool(eps and eps > 0 and 0.4 <= eps / trailing_eps_inr <= 2.5)


def fetch_one(ysym: str):
    from ..adapters.yahoo import _yf
    t = _yf().Ticker(ysym)
    annual = parse_annual(t.income_stmt, t.balance_sheet, t.cashflow)
    quarterly = parse_quarterly(t.quarterly_income_stmt)
    ccy, trailing_eps = "INR", None
    try:
        info = t.get_info() or {}
        ccy = info.get("financialCurrency") or "INR"
        trailing_eps = _num(info.get("trailingEps"))
    except Exception as exc:  # noqa: BLE001
        log.warning("currency lookup failed for %s (%s); assuming INR", ysym, exc)
    if ccy != "INR" and statements_look_inr(annual, trailing_eps):
        log.warning("%s: financialCurrency=%s but statement EPS matches INR trailing EPS; not converting", ysym, ccy)
        ccy = "INR"
    if ccy != "INR":
        fx = _fx_series(ccy)
        annual = convert_rows(annual, "period_end", lambda d: fx_rate_on(fx, d))
        quarterly = convert_rows(quarterly, "quarter_end", lambda d: fx_rate_on(fx, d))
        log.info("%s reports in %s: converted to INR at period-end rates", ysym, ccy)
    return annual, quarterly


@job("fundamentals")
def fundamentals():
    p = argparse.ArgumentParser(prog="fundamentals")
    p.add_argument("--limit", type=int, default=0)
    p.add_argument("--symbols", default="")
    p.add_argument("--stale-days", type=int, default=6)
    p.add_argument("--pause", type=float, default=0.4)
    a, _ = p.parse_known_args(JOB_ARGS)
    symbols = [s.strip().upper() for s in a.symbols.split(",") if s.strip()] or None
    with connect() as conn:
        scope = conn.execute(SCOPE_SQL, {"symbols": symbols, "stale": a.stale_days}).fetchall()
    if a.limit:
        scope = scope[: a.limit]
    ok, failed, nrows = 0, [], 0
    for iid, sym, ysym in scope:
        annual, quarterly = None, None
        for attempt in range(3):
            try:
                annual, quarterly = fetch_one(ysym)
                break
            except Exception as exc:  # noqa: BLE001 — yfinance raises assorted errors
                log.warning("fundamentals %s attempt %d failed: %s", sym, attempt + 1, exc)
                time.sleep(3 * (attempt + 1))
        if not annual and not quarterly:
            failed.append(sym)
            continue
        with connect() as conn:
            for r in annual or []:
                conn.execute(UPSERT_ANNUAL, {**r, "iid": iid})
            for r in quarterly or []:
                conn.execute(UPSERT_QUARTER, {**r, "iid": iid})
            conn.commit()
        ok += 1
        nrows += len(annual or []) + len(quarterly or [])
        if ok % 25 == 0:
            log.info("fundamentals: %d/%d done", ok, len(scope))
        time.sleep(a.pause)
    return nrows, {"instruments": len(scope), "ok": ok, "failed": len(failed), "failed_sample": failed[:20]}
