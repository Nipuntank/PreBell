"""Adjusted prices for analytics (job `price_adjust`) + `load_adjusted()` used by every Phase 5 job.

price_daily stays raw. adj_factor rows say: multiply every price BEFORE ex_date by `factor` (cumulative
product over all later applied rows); volumes are divided by it.

Sources of factors
1. corporate_action (Phase 4 loads it; ratio convention "old : new", see portfolio.CorpAction):
     split 1 -> 5  (from=1, to=5): price factor = from / to           = 0.2
     bonus 1 for 2 (from=2, to=1): price factor = from / (from + to)  = 0.667
     demerger: no ratio -> factor = observed ex-day open (else close) / prior close, needs_review
   Only APPLIED when the gap is visible in price_daily: Yahoo-sourced history is already split-adjusted,
   so an old split shows no gap there -> stored applied=false, note 'already adjusted in source'.
2. Gap heuristic for unexplained > 35% overnight drops:
     - a "nice" ratio r (1/n, 2/5, 3/5, 2/3, 3/4) whose implied price prev*r falls inside the ex-day range,
       the close ratio within 8% of r, the new level persists, and volume is not a crash spike
       (ex-day volume / 20d median < 4 / r: a split multiplies share count by 1/r, a crash multiplies volume
       far more) -> method 'gap_ratio', applied, needs_review
     - anything else -> method 'gap_flag', NOT applied, needs_review (real crash or demerger: a human decides;
       insert a 'manual' row to override — manual rows are never overwritten).
"""
from __future__ import annotations

import logging
import math
from dataclasses import dataclass
from datetime import date

import pandas as pd

from ..common.db import connect
from ..registry import job

log = logging.getLogger(__name__)

GAP_THRESHOLD = 0.35          # flag overnight drops bigger than this
CLOSE_TOL = 0.08              # close ratio vs nice ratio (relative)
RANGE_SLACK = 0.02            # implied price may sit 2% outside the ex-day low/high
PERSIST_DAYS = 3
NICE_RATIOS = sorted({1 / n for n in range(2, 21)} | {2 / 5, 3 / 5, 2 / 3, 3 / 4})


def ca_price_factor(kind: str, ratio_from: float | None, ratio_to: float | None) -> float | None:
    """Price factor for a split/bonus ("old : new" convention). None when not computable."""
    if not ratio_from or not ratio_to or ratio_from <= 0 or ratio_to <= 0:
        return None
    if kind == "split":
        return ratio_from / ratio_to
    if kind == "bonus":
        return ratio_from / (ratio_from + ratio_to)
    return None


def gap_visible(expected: float, observed: float) -> bool:
    """True when the observed ex-day ratio is closer (in log terms) to the expected factor than to 1.0,
    i.e. the price series still contains the corporate-action gap."""
    if expected <= 0 or observed <= 0 or abs(math.log(expected)) < 1e-9:
        return False
    return abs(math.log(observed / expected)) < abs(math.log(observed))


def match_nice_ratio(prev_close: float, close: float, low: float | None, high: float | None) -> float | None:
    """Nice ratio explaining the gap, or None."""
    if prev_close <= 0:
        return None
    r_close = close / prev_close
    lo = (low if low else close) * (1 - RANGE_SLACK)
    hi = (high if high else close) * (1 + RANGE_SLACK)
    best = None
    for r in NICE_RATIOS:
        if abs(r_close / r - 1) > CLOSE_TOL:
            continue
        if not lo <= prev_close * r <= hi:
            continue
        if best is None or abs(r_close / r - 1) < abs(r_close / best - 1):
            best = r
    return best


@dataclass
class Gap:
    ex_date: date
    prev_close: float
    close: float
    ratio: float
    factor: float | None      # nice ratio when it looks like a split/bonus, else None
    persists: bool
    volume_spike: float | None
    reason: str = ""          # why factor is None: no nice ratio | volume spike | recovered


def detect_gaps(df: pd.DataFrame, threshold: float = GAP_THRESHOLD) -> list[Gap]:
    """df: raw OHLCV indexed by date (ascending) with columns open/high/low/close/volume."""
    out: list[Gap] = []
    if len(df) < 2:
        return out
    closes = df["close"].astype(float).to_numpy()
    vols = df["volume"].astype(float).to_numpy() if "volume" in df else None
    idx = list(df.index)
    for i in range(1, len(df)):
        prev, cur = closes[i - 1], closes[i]
        if prev <= 0 or cur / prev >= 1 - threshold:
            continue
        nxt = closes[i + 1:i + 1 + PERSIST_DAYS]
        persists = bool(len(nxt) == 0 or nxt.max() < prev * (1 - threshold / 2))
        row = df.iloc[i]
        factor = match_nice_ratio(prev, cur, _f(row.get("low")), _f(row.get("high")))
        spike = None
        if vols is not None and i >= 5 and not math.isnan(vols[i]):
            base = pd.Series(vols[max(0, i - 20):i]).dropna().median()
            if base and base > 0:
                spike = float(vols[i] / base)
        reason = "" if factor is not None else "no nice ratio"
        if factor is not None and spike is not None and spike > 4 / factor:
            factor, reason = None, "volume spike"  # volume far beyond the share-count change: a crash
        if not persists:
            factor, reason = None, "recovered"
        out.append(Gap(idx[i], float(prev), float(cur), float(cur / prev), factor, persists, spike, reason))
    return out


def _f(v) -> float | None:
    try:
        f = float(v)
    except (TypeError, ValueError):
        return None
    return None if math.isnan(f) else f


def source_basis_breaks(df: pd.DataFrame, tol: float = 0.3) -> list[tuple[date, float]]:
    """Where the data source changes (Yahoo history -> NSE bhavcopy), Yahoo rows may already be adjusted for
    a later split/bonus while bhavcopy rows are raw. The exchange's own prev_close on the first bhavcopy row
    tells us the basis: factor = exchange prev_close / our stored prior close, applied to rows before it.
    Returns (date, factor) where the bases differ by more than `tol` (30%)."""
    out = []
    if "prev_close" not in df or "source" not in df or len(df) < 2:
        return out
    src, pc, close = df["source"].to_numpy(), df["prev_close"].to_numpy(dtype=float), df["close"].to_numpy(dtype=float)
    for i in range(1, len(df)):
        if src[i] == src[i - 1] or math.isnan(pc[i]) or pc[i] <= 0 or close[i - 1] <= 0:
            continue
        f = pc[i] / close[i - 1]
        if f > 1 + tol or f < 1 / (1 + tol):
            out.append((df.index[i], float(f)))
    return out


def cumulative_multiplier(dates: list[date], factors: list[tuple[date, float]]) -> list[float]:
    """For each trade date: product of factors whose ex_date > date."""
    fs = sorted(factors)
    out = []
    for d in dates:
        m = 1.0
        for ex, f in fs:
            if ex > d:
                m *= f
        out.append(m)
    return out


def apply_factors(df: pd.DataFrame, factors: list[tuple[date, float]]) -> pd.DataFrame:
    """Raw OHLCV (date index) -> adjusted copy (+ raw_close, adj_factor columns)."""
    out = df.copy()
    out["raw_close"] = out["close"]
    if not factors or out.empty:
        out["adj_factor"] = 1.0
        return out
    mult = pd.Series(cumulative_multiplier(list(out.index), factors), index=out.index)
    for c in ("open", "high", "low", "close"):
        if c in out:
            out[c] = out[c] * mult
    if "volume" in out:
        out["volume"] = out["volume"] / mult
    out["adj_factor"] = mult
    return out


# ----------------------------------------------------------------------------------------- DB

def load_raw(conn, instrument_ids: list[int] | None, start: date | None = None,
             end: date | None = None) -> dict[int, pd.DataFrame]:
    rows = conn.execute(
        """select instrument_id, trade_date, open::float8, high::float8, low::float8, close::float8, volume::float8,
                  prev_close::float8, source
           from price_daily
           where (%(ids)s::bigint[] is null or instrument_id = any(%(ids)s))
             and (%(start)s::date is null or trade_date >= %(start)s)
             and (%(end)s::date is null or trade_date <= %(end)s)
           order by instrument_id, trade_date""",
        {"ids": instrument_ids, "start": start, "end": end},
    ).fetchall()
    if not rows:
        return {}
    df = pd.DataFrame(rows, columns=["instrument_id", "trade_date", "open", "high", "low", "close", "volume",
                                     "prev_close", "source"])
    return {int(iid): g.drop(columns="instrument_id").set_index("trade_date")
            for iid, g in df.groupby("instrument_id", sort=False)}


def load_factors(conn, instrument_ids: list[int] | None) -> dict[int, list[tuple[date, float]]]:
    rows = conn.execute(
        """select instrument_id, ex_date, factor::float8 from adj_factor
           where applied and (%(ids)s::bigint[] is null or instrument_id = any(%(ids)s))""",
        {"ids": instrument_ids},
    ).fetchall()
    out: dict[int, list[tuple[date, float]]] = {}
    for iid, ex, f in rows:
        out.setdefault(int(iid), []).append((ex, f))
    return out


def load_adjusted(conn, instrument_ids: list[int] | None, start: date | None = None,
                  end: date | None = None) -> dict[int, pd.DataFrame]:
    """Adjusted OHLCV per instrument (date index ascending): open/high/low/close/volume/raw_close/adj_factor.
    Factors with ex_date after `end` still apply (prices are expressed on today's share basis)."""
    raw = load_raw(conn, instrument_ids, start, end)
    facs = load_factors(conn, list(raw) or instrument_ids)
    return {iid: apply_factors(df.drop(columns=["prev_close", "source"]), facs.get(iid, []))
            for iid, df in raw.items()}


UPSERT = """
insert into adj_factor (instrument_id, ex_date, factor, method, corporate_action_id, applied, needs_review,
                        observed_ratio, note, updated_at)
values (%(iid)s, %(ex)s, %(factor)s, %(method)s, %(ca)s, %(applied)s, %(review)s, %(obs)s, %(note)s, now())
on conflict (instrument_id, ex_date) do update set
  factor = excluded.factor, method = excluded.method, corporate_action_id = excluded.corporate_action_id,
  applied = excluded.applied, needs_review = excluded.needs_review, observed_ratio = excluded.observed_ratio,
  note = excluded.note, updated_at = now()
where adj_factor.method <> 'manual'
  and not (adj_factor.method = 'corporate_action' and excluded.method in ('gap_ratio','gap_flag'))
"""


def _observed(df: pd.DataFrame, ex: date) -> tuple[float | None, float | None]:
    """(close ratio, open ratio) on ex_date vs prior close; None when ex_date not in data."""
    if df is None or ex not in df.index:
        return None, None
    pos = df.index.get_loc(ex)
    if pos == 0:
        return None, None
    prev = float(df["close"].iloc[pos - 1])
    if prev <= 0:
        return None, None
    o = _f(df["open"].iloc[pos])
    return float(df["close"].iloc[pos]) / prev, (o / prev if o else None)


def build_factors(conn) -> dict:
    scope = [r[0] for r in conn.execute(
        "select distinct t.instrument_id from tracked_instrument t join instrument i on i.id = t.instrument_id "
        "where i.kind in ('stock','etf')").fetchall()]
    raw = load_raw(conn, scope)
    stats = {"instruments": len(raw), "corporate_action": 0, "ca_already_adjusted": 0,
             "gap_ratio": 0, "gap_flag": 0}
    ca_dates: dict[int, set[date]] = {}
    for ca_id, iid, kind, ex, rf, rt in conn.execute(
            """select id, instrument_id, kind, ex_date, ratio_from::float8, ratio_to::float8 from corporate_action
               where kind in ('split','bonus','demerger')""").fetchall():
        df = raw.get(iid)
        obs_close, obs_open = _observed(df, ex)
        expected = ca_price_factor(kind, rf, rt)
        if kind == "demerger":
            obs = obs_open or obs_close
            if obs is None or obs >= 0.98:
                continue
            row = {"factor": obs, "applied": True, "review": True, "note": "demerger: factor = ex-day open / prior close"}
        elif expected is None:
            continue
        elif obs_close is not None and (gap_visible(expected, obs_close) or (obs_open and gap_visible(expected, obs_open))):
            row = {"factor": expected, "applied": True, "review": False, "note": f"{kind} {rf:g}:{rt:g}"}
        else:
            row = {"factor": expected, "applied": False, "review": False,
                       "note": "already adjusted in source" if obs_close is not None else "ex_date not in price data"}
            stats["ca_already_adjusted"] += 1
        conn.execute(UPSERT, {"iid": iid, "ex": ex, "method": "corporate_action", "ca": ca_id,
                              "obs": obs_close, **row})
        ca_dates.setdefault(iid, set()).add(ex)
        stats["corporate_action"] += 1
    stats["source_basis"] = 0
    for iid, df in raw.items():
        basis = source_basis_breaks(df)
        for ex, f in basis:
            conn.execute(UPSERT, {"iid": iid, "ex": ex, "factor": f, "method": "gap_ratio", "ca": None,
                                  "applied": True, "review": False, "obs": f,
                                  "note": f"source basis change (Yahoo history pre-adjusted vs raw bhavcopy): x{f:.4f}"})
            stats["source_basis"] += 1
        skip = ca_dates.get(iid, set()) | {d for d, _ in basis}
        for g in detect_gaps(df):
            if g.ex_date in skip:
                continue
            if g.factor is not None:
                method, applied, factor = "gap_ratio", True, g.factor
                note = f"unexplained gap {g.ratio:.3f} ~ ratio {g.factor:.4f}; no corporate_action row"
            else:
                method, applied, factor = "gap_flag", False, g.ratio
                note = f"unexplained drop {g.ratio:.3f} ({g.reason}); not adjusted"
            conn.execute(UPSERT, {"iid": iid, "ex": g.ex_date, "factor": factor, "method": method, "ca": None,
                                  "applied": applied, "review": True, "obs": g.ratio, "note": note})
            stats[method] += 1
    return stats


@job("price_adjust")
def price_adjust():
    with connect() as conn:
        stats = build_factors(conn)
        conn.commit()
    return stats["corporate_action"] + stats["gap_ratio"] + stats["gap_flag"], stats
