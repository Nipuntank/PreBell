"""Factor scores + red flags (§20) -> score_daily (job `scores`).

Each factor = mean of its inputs' percentile ranks (0–100) WITHIN THE SECTOR; a sector with fewer than 5
valid values for an input falls back to the whole universe for that input.
  Quality  : ROE, ROCE (EBIT / (equity + debt − cash)), debt/equity (lower better; skipped for financials),
             interest coverage (EBIT / interest), CFO/PAT (3-yr average; skipped for financials)
  Value    : P/E, P/B, EV/EBITDA (lower better), P/E vs own 5-yr median (lower better)
  Growth   : revenue + PAT CAGR (longest span 2–5 yrs available), latest quarter YoY revenue + PAT
  Momentum : close vs DMA50 and DMA200, 6- and 12-month return, RSI closeness to 60, 20d vs 100d volume
Total = weighted average of available factors (30/25/25/20; analytics_config 'score_weights' overrides).

Red flags (severe => signal forced to Avoid):
  pledge_high (promoter pledge > 10%, severe) · pledge_rising (+2 pts q/q) · promoter_falling (2+ quarters)
  cfo_below_pat (CFO < 50% of PAT in each of the last 2 years, non-financials, severe)
  dilution (shares up > 5% y/y in 2+ of the last 3 years) · high_debt (D/E > 1.5, non-financials, severe)
  low_volume (20-day average traded value < ₹1 crore)
  Auditor resignation / qualified opinion needs filings -> reported as a data gap.
"""
from __future__ import annotations

import itertools
import logging
from datetime import date, timedelta

import numpy as np

from ..common.db import connect
from ..registry import job
from .pit import Fund, Universe
from .technicals import compute_series, technicals_at

log = logging.getLogger(__name__)

DEFAULT_WEIGHTS = {"quality": 0.30, "value": 0.25, "growth": 0.25, "momentum": 0.20}
MIN_GROUP = 5


def pct_rank_groups(values: dict, groups: dict, higher_better: bool = True, min_group: int = MIN_GROUP) -> dict:
    """Percentile rank 0–100 of each id's value within its group (mid-rank for ties).
    Groups with < min_group valid values rank against all valid values instead. None stays None."""
    valid = {k: v for k, v in values.items() if v is not None and np.isfinite(v)}
    all_vals = np.array(sorted(valid.values()))
    by_group: dict[str, list] = {}
    for k, v in valid.items():
        by_group.setdefault(groups.get(k), []).append(v)
    out = {}
    for k in values:
        if k not in valid:
            out[k] = None
            continue
        g = by_group.get(groups.get(k), [])
        ref = np.array(sorted(g)) if len(g) >= min_group else all_vals
        v = valid[k]
        less = np.searchsorted(ref, v, side="left")
        leq = np.searchsorted(ref, v, side="right")
        p = (less + 0.5 * (leq - less)) / len(ref) * 100
        out[k] = round(p if higher_better else 100 - p, 2)
    return out


def _div(a, b):
    if a is None or b is None or b == 0:
        return None
    return a / b


def cagr(first: float | None, last: float | None, years: float) -> float | None:
    if first is None or last is None or first <= 0 or last <= 0 or years <= 0:
        return None
    return ((last / first) ** (1 / years) - 1) * 100


def quality_inputs(f: Fund | None, is_fin: bool) -> dict:
    if f is None:
        return {}
    cap_emp = (f.equity or 0) + (f.debt or 0) - (f.cash or 0)
    out = {"roe": _pct(_div(f.pat_ttm, f.equity)) if f.equity and f.equity > 0 else None,
           "roce": _pct(_div(f.ebit, cap_emp)) if cap_emp > 0 and f.ebit is not None else None}
    if not is_fin:
        out["de"] = _div(f.debt or 0, f.equity) if f.equity and f.equity > 0 else None
        out["icr"] = min(_div(f.ebit, f.interest), 50.0) if f.interest and f.interest > 0 and f.ebit is not None \
            else (50.0 if f.ebit and f.ebit > 0 else None)
        ratios = [r["cfo"] / r["pat"] for r in f.annual[-3:] if r.get("cfo") is not None and r.get("pat")
                  and r["pat"] > 0]
        out["cfo_pat"] = float(np.mean(ratios)) if ratios else None
    return out


def _pct(x):
    return None if x is None else x * 100


def growth_inputs(f: Fund | None) -> dict:
    if f is None or not f.annual:
        return {}
    ann = f.annual[-6:]
    last = ann[-1]
    out = {"rev_cagr": None, "pat_cagr": None, "q_rev_yoy": None, "q_pat_yoy": None}
    for first in ann[:-1]:
        yrs = last["fiscal_year"] - first["fiscal_year"]
        if 2 <= yrs <= 5:
            out["rev_cagr"] = cagr(first.get("revenue"), last.get("revenue"), yrs)
            out["pat_cagr"] = cagr(first.get("pat"), last.get("pat"), yrs)
            break
    if f.quarters:
        q = f.quarters[-1]
        prior = [p for p in f.quarters if abs((q["quarter_end"] - p["quarter_end"]).days - 365) <= 20]
        if prior:
            p = prior[-1]
            out["q_rev_yoy"] = _pct(_div((q["revenue"] or 0) - (p["revenue"] or 0), abs(p["revenue"] or 0) or None))
            if p.get("pat") and p["pat"] > 0 and q.get("pat") is not None:
                out["q_pat_yoy"] = _pct((q["pat"] - p["pat"]) / p["pat"])
    return out


def value_inputs(v: dict | None) -> dict:
    if not v:
        return {}
    pe = v.get("pe")
    return {"pe": pe, "pb": v.get("pb"), "ev_ebitda": v.get("ev_ebitda"),
            "pe_vs_own": _div(pe, v.get("pe_5y_median")) if pe else None}


def momentum_inputs(t: dict | None, vol20_100: float | None) -> dict:
    if not t:
        return {}
    c = t["close"]
    return {"vs_dma50": _div(c, t.get("dma50")), "vs_dma200": _div(c, t.get("dma200")),
            "ret6m": t["returns"].get("6m"), "ret12m": t["returns"].get("12m"),
            "rsi_fit": -abs(t["rsi14"] - 60) if t.get("rsi14") is not None else None, "vol_trend": vol20_100}


HIGHER_BETTER = {"roe": True, "roce": True, "de": False, "icr": True, "cfo_pat": True,
                 "pe": False, "pb": False, "ev_ebitda": False, "pe_vs_own": False,
                 "rev_cagr": True, "pat_cagr": True, "q_rev_yoy": True, "q_pat_yoy": True,
                 "vs_dma50": True, "vs_dma200": True, "ret6m": True, "ret12m": True, "rsi_fit": True,
                 "vol_trend": True}


def red_flags(f: Fund | None, sh: list[dict], is_fin: bool, traded_value_cr: float | None) -> tuple[list, list]:
    """(flags, data_gaps). flag = {code, text, severe}."""
    flags, gaps = [], ["auditor checks need filings (not loaded)"]
    if sh:
        last = sh[-1]
        qlabel = last["quarter_end"].strftime("%b %Y")
        if last.get("pledged") is not None and last["pledged"] > 10:
            flags.append({"code": "pledge_high", "text": f"Promoter pledge {last['pledged']:.1f}% ({qlabel})",
                          "severe": True})
        if len(sh) >= 2 and None not in (last.get("pledged"), sh[-2].get("pledged")) \
                and last["pledged"] - sh[-2]["pledged"] >= 2:
            flags.append({"code": "pledge_rising", "text": f"Promoter pledge up {last['pledged'] - sh[-2]['pledged']:.1f} "
                          f"pts to {last['pledged']:.1f}% ({qlabel})", "severe": False})
        p = [s.get("promoter") for s in sh[-3:]]
        if len(p) == 3 and None not in p and p[2] < p[1] < p[0]:
            flags.append({"code": "promoter_falling", "text": f"Promoter holding fell 2 quarters: {p[0]:.1f}% → "
                          f"{p[2]:.1f}% ({qlabel})", "severe": False})
    else:
        gaps.append("no shareholding data")
    if f is not None:
        fy = f"FY{str(f.fiscal_year)[-2:]}"
        if not is_fin:
            last2 = [r for r in f.annual[-2:] if r.get("pat") and r["pat"] > 0 and r.get("cfo") is not None]
            if len(last2) == 2 and all(r["cfo"] < 0.5 * r["pat"] for r in last2):
                flags.append({"code": "cfo_below_pat", "text": f"Operating cash flow below half of profit for 2 years "
                              f"(to {fy})", "severe": True})
            if f.equity and f.equity > 0 and f.debt is not None and f.debt / f.equity > 1.5:
                flags.append({"code": "high_debt", "text": f"Debt/equity {f.debt / f.equity:.2f} ({fy})", "severe": True})
        sh_rows = [r.get("shares") for r in f.annual[-4:]]
        ups = sum(1 for a, b in itertools.pairwise(sh_rows) if a and b and b / a > 1.05)
        if ups >= 2:
            flags.append({"code": "dilution", "text": f"Share count up >5% in {ups} of the last 3 years (to {fy})",
                          "severe": False})
    else:
        gaps.append("no fundamentals")
    if traded_value_cr is not None and traded_value_cr < 1:
        flags.append({"code": "low_volume", "text": f"Low liquidity: ₹{traded_value_cr:.2f} cr traded per day (20d avg)",
                      "severe": False})
    return flags, gaps


def weighted(parts: dict[str, float | None], weights: dict[str, float]) -> float | None:
    tot = sum(weights[k] for k, v in parts.items() if v is not None and k in weights)
    if not tot:
        return None
    return round(sum(v * weights[k] for k, v in parts.items() if v is not None and k in weights) / tot, 2)


FACTORS = {"quality": ["roe", "roce", "de", "icr", "cfo_pat"], "value": ["pe", "pb", "ev_ebitda", "pe_vs_own"],
           "growth": ["rev_cagr", "pat_cagr", "q_rev_yoy", "q_pat_yoy"],
           "momentum": ["vs_dma50", "vs_dma200", "ret6m", "ret12m", "rsi_fit", "vol_trend"]}


def score_universe(inputs: dict[int, dict], sectors: dict[int, str], weights: dict | None = None) -> dict[int, dict]:
    """inputs: iid -> flat dict of raw input values. Returns iid -> {quality, value, growth, momentum, total}."""
    weights = weights or DEFAULT_WEIGHTS
    ranks: dict[str, dict] = {}
    for key, hb in HIGHER_BETTER.items():
        ranks[key] = pct_rank_groups({i: inputs[i].get(key) for i in inputs}, sectors, hb)
    out = {}
    for i in inputs:
        res = {}
        for fac, keys in FACTORS.items():
            vals = [ranks[k][i] for k in keys if ranks[k].get(i) is not None]
            res[fac] = round(float(np.mean(vals)), 2) if vals else None
        res["total"] = weighted({k: res[k] for k in DEFAULT_WEIGHTS}, weights)
        out[i] = res
    return out


def tech_and_liquidity(u: Universe, iid: int, d: date) -> tuple[dict | None, float | None, float | None]:
    pos = u.price_pos(iid, d)
    if pos is None or pos < 15:
        return None, None, None
    df = u.prices[iid].iloc[: pos + 1]
    t = technicals_at(df, pos, compute_series(df))
    vol = df["volume"].to_numpy(dtype=float)
    val = (df["close"].to_numpy(dtype=float) * vol)[-20:]
    traded = float(np.nanmean(val)) / 1e7 if np.isfinite(val).any() else None
    v20, v100 = np.nanmean(vol[-20:]), np.nanmean(vol[-100:])
    vt = float(v20 / v100) if v100 and np.isfinite(v100) and v100 > 0 else None
    return t, traded, vt


def scores_asof(u: Universe, d: date, vals: dict[int, dict], techs: dict[int, tuple],
                weights: dict | None = None) -> dict[int, dict]:
    inputs, sectors, flags = {}, {}, {}
    for iid, info in u.inst.items():
        if iid not in techs or techs[iid][0] is None:
            continue
        t, traded, vt = techs[iid]
        f = u.fund_asof(iid, d)
        inp = {**quality_inputs(f, info["is_fin"]), **growth_inputs(f), **value_inputs(vals.get(iid)),
               **momentum_inputs(t, vt)}
        inputs[iid], sectors[iid] = inp, info["sector"]
        flags[iid] = red_flags(f, u.shareholding_asof(iid, d), info["is_fin"], traded)
    sc = score_universe(inputs, sectors, weights)
    for iid in sc:
        sc[iid]["red_flags"], sc[iid]["data_gaps"] = flags[iid]
    return sc


def load_weights(conn, key: str, default: dict) -> dict:
    row = conn.execute("select value from analytics_config where key = %s", (key,)).fetchone()
    if row and isinstance(row[0], dict):
        w = {k: float(v) for k, v in row[0].items() if k in default}
        if w:
            return {**default, **w}
    return dict(default)


UPSERT = """
insert into score_daily (instrument_id, score_date, quality, value, growth, momentum, total, red_flags)
values (%(iid)s, %(d)s, %(quality)s, %(value)s, %(growth)s, %(momentum)s, %(total)s, %(red_flags)s)
on conflict (instrument_id, score_date) do update set quality=excluded.quality, value=excluded.value,
  growth=excluded.growth, momentum=excluded.momentum, total=excluded.total, red_flags=excluded.red_flags
"""


def write_scores(conn, d: date, sc: dict[int, dict]) -> int:
    from psycopg.types.json import Jsonb
    with conn.cursor() as cur:
        cur.executemany(UPSERT, [{"iid": i, "d": d, **{k: s[k] for k in ("quality", "value", "growth", "momentum",
                                                                          "total")},
                                  "red_flags": Jsonb(s["red_flags"])} for i, s in sc.items()])
    return len(sc)


def techs_asof(u: Universe, d: date) -> dict[int, tuple]:
    return {iid: tech_and_liquidity(u, iid, d) for iid in u.inst}


@job("scores")
def scores():
    from .valuation import Valuer
    with connect() as conn:
        u = Universe.load(conn, price_start=date.today() - timedelta(days=6 * 365))
        d = u.latest_date
        vals = Valuer(u).asof(d)
        sc = scores_asof(u, d, vals, techs_asof(u, d), load_weights(conn, "score_weights", DEFAULT_WEIGHTS))
        n = write_scores(conn, d, sc)
        conn.commit()
    return n, {"date": str(d), "rows": n, "with_flags": sum(1 for s in sc.values() if s["red_flags"])}
