"""Valuation (job `valuation` -> valuation_daily).

Multiples (pit.multiples): P/E = market cap / TTM PAT (last 4 published quarters, else latest annual),
P/B = market cap / equity, EV/EBITDA = (mcap + debt − cash) / TTM EBITDA (skipped for financials).
Own 5-year median: month-end points over the previous 5 years, each with the fundamentals published by then
(>= 12 points needed). Sector median: current multiples of the sector's stocks (>= 3 values, else universe),
positive values only, outliers capped (P/E <= 300, P/B <= 50, EV/EBITDA <= 150).

Fair-value band:
  anchor multiple = min(own 5-yr median, sector median)  (the more conservative of the two)
  fair by P/E = TTM EPS × anchor P/E (only when EPS > 0); by P/B = book/share × anchor P/B;
  by EV/EBITDA = (TTM EBITDA × anchor − debt + cash) / shares
  mid = weighted blend (non-financials P/E 50%, EV/EBITDA 30%, P/B 20%; financials P/E 50%, P/B 50%),
        renormalised over the methods available
  low = mid × 0.85, high = mid × 1.15
"""
from __future__ import annotations

import logging
import statistics
from datetime import date, timedelta

from ..common.db import connect
from ..registry import job
from .pit import Universe, multiples

log = logging.getLogger(__name__)

BAND = 0.15
CAPS = {"pe": 300.0, "pb": 50.0, "ev_ebitda": 150.0}
WEIGHTS_NONFIN = {"pe": 0.5, "ev_ebitda": 0.3, "pb": 0.2}
WEIGHTS_FIN = {"pe": 0.5, "pb": 0.5}
MIN_OWN_POINTS = 12


def _clean(v: float | None, key: str) -> float | None:
    if v is None or v <= 0 or v > CAPS[key]:
        return None
    return v


def median_or_none(vals: list[float], min_n: int = 1) -> float | None:
    vals = [v for v in vals if v is not None]
    return round(statistics.median(vals), 4) if len(vals) >= min_n else None


def fair_band(m: dict, fund_debt: float | None, fund_cash: float | None, ebitda_ttm: float | None,
              shares: float | None, own: dict, sector: dict, is_fin: bool) -> dict:
    """Pure: fair-value band from current per-share values + own/sector median multiples."""
    def anchor(k):
        c = [x for x in (own.get(k), sector.get(k)) if x is not None and x > 0]
        return min(c) if c else None

    comps: dict[str, float] = {}
    a = anchor("pe")
    if a and m.get("eps_ttm") and m["eps_ttm"] > 0:
        comps["pe"] = m["eps_ttm"] * a
    a = anchor("pb")
    if a and m.get("bvps") and m["bvps"] > 0:
        comps["pb"] = m["bvps"] * a
    a = anchor("ev_ebitda")
    if not is_fin and a and ebitda_ttm and ebitda_ttm > 0 and shares:
        v = (ebitda_ttm * a - (fund_debt or 0) + (fund_cash or 0)) / shares
        if v > 0:
            comps["ev_ebitda"] = v
    w = WEIGHTS_FIN if is_fin else WEIGHTS_NONFIN
    tot = sum(w[k] for k in comps if k in w)
    if not tot:
        return {"fair_low": None, "fair_mid": None, "fair_high": None, "components": {}}
    mid = sum(comps[k] * w[k] for k in comps if k in w) / tot
    return {"fair_low": round(mid * (1 - BAND), 4), "fair_mid": round(mid, 4), "fair_high": round(mid * (1 + BAND), 4),
            "components": {k: round(v, 2) for k, v in comps.items()}}


class Valuer:
    """Computes valuation for any as-of date; caches each instrument's month-end multiple history."""

    def __init__(self, u: Universe):
        self.u = u
        self._hist: dict[int, list[tuple[date, dict]]] = {}

    def history(self, iid: int) -> list[tuple[date, dict]]:
        if iid not in self._hist:
            pts = []
            df = self.u.prices.get(iid)
            if df is not None and not df.empty:
                idx = list(df.index)
                closes = df["close"].to_numpy(dtype=float)
                for i, d in enumerate(idx):
                    if i + 1 < len(idx) and idx[i + 1].month == d.month:
                        continue  # keep the last trading day of each month
                    f = self.u.fund_asof(iid, d)
                    if f is None:
                        continue
                    pts.append((d, multiples(float(closes[i]), f, self.u.inst[iid]["is_fin"])))
            self._hist[iid] = pts
        return self._hist[iid]

    def own_medians(self, iid: int, d: date) -> dict:
        lo = d - timedelta(days=5 * 365)
        pts = [m for dd, m in self.history(iid) if lo < dd <= d]
        return {k: median_or_none([_clean(m.get(k), k) for m in pts], MIN_OWN_POINTS) for k in CAPS}

    def asof(self, d: date) -> dict[int, dict]:
        cur: dict[int, dict] = {}
        for iid, info in self.u.inst.items():
            pos = self.u.price_pos(iid, d)
            if pos is None:
                continue
            price = float(self.u.prices[iid]["close"].iloc[pos])
            f = self.u.fund_asof(iid, d)
            cur[iid] = {"price": price, "fund": f, "m": multiples(price, f, info["is_fin"])}
        by_sector: dict[str, dict[str, list]] = {}
        for iid, c in cur.items():
            s = by_sector.setdefault(self.u.inst[iid]["sector"], {k: [] for k in CAPS})
            for k in CAPS:
                v = _clean(c["m"].get(k), k)
                if v is not None:
                    s[k].append(v)
        universe = {k: median_or_none([v for s in by_sector.values() for v in s[k]]) for k in CAPS}
        sector_med = {sec: {k: (median_or_none(v[k], 3) or universe[k]) for k in CAPS} for sec, v in by_sector.items()}
        out = {}
        for iid, c in cur.items():
            info, f, m = self.u.inst[iid], c["fund"], c["m"]
            if f is None:
                continue
            own = self.own_medians(iid, d)
            sec = sector_med.get(info["sector"], universe)
            band = fair_band(m, f.debt, f.cash, f.ebitda_ttm, f.shares, own, sec, info["is_fin"])
            out[iid] = {
                "price": round(c["price"], 4), "mcap_cr": m["mcap_cr"], "pe": m["pe"], "pb": m["pb"],
                "ev_ebitda": m["ev_ebitda"], "pe_5y_median": own["pe"], "pb_5y_median": own["pb"],
                "ev_ebitda_5y_median": own["ev_ebitda"], "sector_pe_median": sec["pe"],
                "sector_pb_median": sec["pb"], "sector_ev_ebitda_median": None if info["is_fin"] else sec["ev_ebitda"],
                "fair_low": band["fair_low"], "fair_mid": band["fair_mid"], "fair_high": band["fair_high"],
                "basis": {"components": band["components"], "eps_ttm": m["eps_ttm"], "bvps": m["bvps"],
                          "fiscal_year": f.fiscal_year, "fundamentals_published_on": f.published_on.isoformat(),
                          "ttm_from_quarters": bool(f.quarters and len(f.quarters) >= 4),
                          "suspect": m.get("suspect")},
            }
        return out


UPSERT = """
insert into valuation_daily (instrument_id, val_date, price, mcap_cr, pe, pb, ev_ebitda, pe_5y_median, pb_5y_median,
  ev_ebitda_5y_median, sector_pe_median, sector_pb_median, sector_ev_ebitda_median, fair_low, fair_mid, fair_high, basis)
values (%(iid)s, %(d)s, %(price)s, %(mcap_cr)s, %(pe)s, %(pb)s, %(ev_ebitda)s, %(pe_5y_median)s, %(pb_5y_median)s,
  %(ev_ebitda_5y_median)s, %(sector_pe_median)s, %(sector_pb_median)s, %(sector_ev_ebitda_median)s,
  %(fair_low)s, %(fair_mid)s, %(fair_high)s, %(basis)s)
on conflict (instrument_id, val_date) do update set price=excluded.price, mcap_cr=excluded.mcap_cr, pe=excluded.pe,
  pb=excluded.pb, ev_ebitda=excluded.ev_ebitda, pe_5y_median=excluded.pe_5y_median, pb_5y_median=excluded.pb_5y_median,
  ev_ebitda_5y_median=excluded.ev_ebitda_5y_median, sector_pe_median=excluded.sector_pe_median,
  sector_pb_median=excluded.sector_pb_median, sector_ev_ebitda_median=excluded.sector_ev_ebitda_median,
  fair_low=excluded.fair_low, fair_mid=excluded.fair_mid, fair_high=excluded.fair_high, basis=excluded.basis
"""


def write_valuations(conn, d: date, vals: dict[int, dict]) -> int:
    from psycopg.types.json import Jsonb
    with conn.cursor() as cur:
        cur.executemany(UPSERT, [{**v, "iid": iid, "d": d, "basis": Jsonb(v["basis"])} for iid, v in vals.items()])
    return len(vals)


@job("valuation")
def valuation():
    with connect() as conn:
        u = Universe.load(conn)
        d = u.latest_date
        vals = Valuer(u).asof(d)
        n = write_valuations(conn, d, vals)
        conn.commit()
    return n, {"date": str(d), "rows": n, "with_fair_band": sum(1 for v in vals.values() if v["fair_mid"])}
