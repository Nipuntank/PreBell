"""Point-in-time data for Phase 5 analytics (valuation, scores, signals, backfill).

`Universe.load(conn)` reads everything once; every accessor takes an as-of date and only uses data that was
known then (prices <= D, fundamentals with published_on <= D, shareholding by quarter_end + 21 days,
news published <= D).

Share basis: adjusted prices are on TODAY's share basis. Statement share counts are as reported for their
period, so they are restated with every real share-changing factor (split / bonus; not demergers, not
source-basis or crash flags) whose ex_date is after the period end. Per-share values are derived from totals
(PAT / restated shares), never from reported EPS, so the basis always matches the price.
"""
from __future__ import annotations

import math
from dataclasses import dataclass, field
from datetime import date, timedelta

import numpy as np
import pandas as pd

from .adjust import apply_factors, load_raw

FINANCIAL_SECTORS = {"Financial Services"}
ANNUAL_LAG_DAYS = 60
PE_SANE = (2.0, 1000.0)          # implied P/E outside this => per-share data is broken, not a real multiple
SHARE_JUMP = 3.0                 # restated share count changing > 3x year on year => data glitch
SHAREHOLDING_LAG_DAYS = 21


def _f(v) -> float | None:
    if v is None:
        return None
    try:
        x = float(v)
    except (TypeError, ValueError):
        return None
    return None if math.isnan(x) or math.isinf(x) else x


@dataclass
class Fund:
    """Fundamentals known at an as-of date (₹ crore; shares in crore on today's basis)."""
    fiscal_year: int
    period_end: date
    published_on: date
    pat_ttm: float | None
    ebitda_ttm: float | None
    revenue_ttm: float | None
    equity: float | None
    debt: float | None
    cash: float | None
    ebit: float | None
    interest: float | None
    shares: float | None
    annual: list[dict] = field(default_factory=list)     # all published annual rows, oldest first
    quarters: list[dict] = field(default_factory=list)   # all published quarters, oldest first
    suspect: str | None = None                            # why per-share values can't be trusted


@dataclass
class Universe:
    inst: dict[int, dict]
    prices: dict[int, pd.DataFrame]
    annual: dict[int, list[dict]]
    quarterly: dict[int, list[dict]]
    share_factors: dict[int, list[tuple[date, float]]]
    shareholding: dict[int, list[dict]]
    nifty: pd.Series
    news: dict[int, list[dict]]
    watchers: dict[int, list[str]]       # instrument_id -> user ids that star or hold it
    latest_date: date | None = None

    # ------------------------------------------------------------------ loading
    @classmethod
    def load(cls, conn, ids: list[int] | None = None, price_start: date | None = None) -> Universe:
        if ids is None:
            ids = [r[0] for r in conn.execute(
                """select distinct t.instrument_id from tracked_instrument t join instrument i on i.id = t.instrument_id
                   where i.kind = 'stock' and i.is_active""").fetchall()]
        inst = {}
        for iid, sym, name, sector, kind in conn.execute(
                "select id, nse_symbol, name, sector, kind from instrument where id = any(%s)", (ids,)).fetchall():
            inst[iid] = {"id": iid, "symbol": sym, "name": name, "sector": sector or "Unknown", "kind": kind,
                         "is_fin": (sector or "") in FINANCIAL_SECTORS}
        raw = load_raw(conn, ids, price_start)
        facs: dict[int, list] = {}
        share_f: dict[int, list] = {}
        for iid, ex, f, method, applied, note, ca_kind in conn.execute(
                """select a.instrument_id, a.ex_date, a.factor::float8, a.method, a.applied, coalesce(a.note,''), c.kind
                   from adj_factor a left join corporate_action c on c.id = a.corporate_action_id
                   where a.instrument_id = any(%s)""", (ids,)).fetchall():
            if applied:
                facs.setdefault(iid, []).append((ex, f))
            real = (method == "corporate_action" and ca_kind in ("split", "bonus")) or \
                   (method in ("gap_ratio", "manual") and applied and f < 1 and not note.startswith("source basis"))
            if real:
                share_f.setdefault(iid, []).append((ex, f))
        prices = {iid: apply_factors(df.drop(columns=["prev_close", "source"]), facs.get(iid, []))
                  for iid, df in raw.items()}
        annual: dict[int, list] = {}
        for r in conn.execute(
                """select instrument_id, fiscal_year, revenue::float8, ebitda::float8, ebit::float8, pat::float8,
                          eps::float8, total_debt::float8, equity::float8, cash::float8, total_assets::float8,
                          interest_expense::float8, cfo::float8, shares_out::float8, published_on
                   from fundamental_annual where instrument_id = any(%s) order by instrument_id, fiscal_year""",
                (ids,)).fetchall():
            keys = ["iid", "fiscal_year", "revenue", "ebitda", "ebit", "pat", "eps", "debt", "equity", "cash",
                    "total_assets", "interest", "cfo", "shares", "published_on"]
            d = dict(zip(keys, r))
            if d["published_on"] is None:
                d["published_on"] = date(d["fiscal_year"], 3, 31) + timedelta(days=ANNUAL_LAG_DAYS)
            d["period_end"] = d["published_on"] - timedelta(days=ANNUAL_LAG_DAYS)
            annual.setdefault(d.pop("iid"), []).append(d)
        quarterly: dict[int, list] = {}
        for iid, qe, rev, pat, eps, ebitda, pub in conn.execute(
                """select instrument_id, quarter_end, revenue::float8, pat::float8, eps::float8, ebitda::float8,
                          coalesce(published_on, quarter_end + 45)
                   from fundamental_quarterly where instrument_id = any(%s) order by instrument_id, quarter_end""",
                (ids,)).fetchall():
            quarterly.setdefault(iid, []).append({"quarter_end": qe, "revenue": rev, "pat": pat, "eps": eps,
                                                  "ebitda": ebitda, "published_on": pub})
        sh: dict[int, list] = {}
        for iid, qe, prom, pledged in conn.execute(
                """select instrument_id, quarter_end, promoter_pct::float8, pledged_pct::float8 from shareholding
                   where instrument_id = any(%s) order by instrument_id, quarter_end""", (ids,)).fetchall():
            sh.setdefault(iid, []).append({"quarter_end": qe, "promoter": prom, "pledged": pledged})
        nifty_rows = conn.execute(
            "select trade_date, close::float8 from index_value where index_code = 'NIFTY50' order by trade_date"
        ).fetchall()
        nifty = pd.Series([c for _, c in nifty_rows], index=[d for d, _ in nifty_rows], dtype=float)
        news: dict[int, list] = {}
        for iid, pub, direction, size, conf in conn.execute(
                """select ni.instrument_id, coalesce(n.published_at, f.published_at, ni.created_at), ni.direction,
                          ni.size, ni.confidence
                   from news_impact ni
                   left join news_item n on n.id = ni.news_id
                   left join filing f on f.id = ni.filing_id
                   where ni.instrument_id = any(%s)""", (ids,)).fetchall():
            news.setdefault(iid, []).append({"at": pub, "direction": direction, "size": size, "confidence": conf})
        watchers: dict[int, list[str]] = {}
        for iid, uid in conn.execute(
                """select instrument_id, user_id::text from star where instrument_id is not null
                   union
                   select instrument_id, user_id::text from holding where instrument_id is not null and qty > 0
                   union
                   -- explicit "tell me when the signal changes" rules (agent add_alert / settings)
                   select instrument_id, user_id::text from alert_rule
                   where kind = 'signal_change' and active and instrument_id is not null"""
        ).fetchall():
            watchers.setdefault(iid, []).append(uid)
        latest = conn.execute("select max(trade_date) from price_daily where source = 'nse_bhavcopy'").fetchone()[0]
        return cls(inst, prices, annual, quarterly, share_f, sh, nifty, news, watchers, latest)

    # ------------------------------------------------------------------ accessors
    def price_pos(self, iid: int, d: date) -> int | None:
        df = self.prices.get(iid)
        if df is None or df.empty:
            return None
        pos = int(np.searchsorted(np.array(df.index, dtype=object), d, side="right")) - 1
        return pos if pos >= 0 else None

    def share_restate(self, iid: int, period_end: date) -> float:
        """Multiplier for statement share counts: 1 / product(factors with ex_date > period_end)."""
        m = 1.0
        for ex, f in self.share_factors.get(iid, []):
            if ex > period_end:
                m *= f
        return 1.0 / m if m > 0 else 1.0

    def fund_asof(self, iid: int, d: date) -> Fund | None:
        ann = [a for a in self.annual.get(iid, []) if a["published_on"] <= d]
        if not ann:
            return None
        last = ann[-1]
        qs = [q for q in self.quarterly.get(iid, []) if q["published_on"] <= d]
        shares = last["shares"] * self.share_restate(iid, last["period_end"]) if last["shares"] else None
        suspect = None
        if len(ann) >= 2 and shares and ann[-2].get("shares"):
            prior = ann[-2]["shares"] * self.share_restate(iid, ann[-2]["period_end"])
            if prior > 0 and not 1 / SHARE_JUMP <= shares / prior <= SHARE_JUMP:
                suspect = f"share count jumped {shares / prior:.1f}x vs prior year"

        def ttm(key: str) -> float | None:
            if len(qs) >= 4:
                q4 = qs[-4:]
                span = (q4[-1]["quarter_end"] - q4[0]["quarter_end"]).days
                vals = [q[key] for q in q4]
                if span <= 300 and all(v is not None for v in vals) and q4[-1]["quarter_end"] >= last["period_end"]:
                    return float(sum(vals))
            return last.get(key)

        return Fund(
            fiscal_year=last["fiscal_year"], period_end=last["period_end"], published_on=last["published_on"],
            pat_ttm=ttm("pat"), ebitda_ttm=ttm("ebitda"), revenue_ttm=ttm("revenue"),
            equity=last["equity"], debt=last["debt"], cash=last["cash"], ebit=last["ebit"],
            interest=last["interest"], shares=shares, annual=ann, quarters=qs, suspect=suspect)

    def shareholding_asof(self, iid: int, d: date) -> list[dict]:
        return [s for s in self.shareholding.get(iid, [])
                if s["quarter_end"] + timedelta(days=SHAREHOLDING_LAG_DAYS) <= d]

    def nifty_return(self, d: date, sessions: int) -> float | None:
        s = self.nifty[self.nifty.index <= d]
        if len(s) <= sessions or s.iloc[-1 - sessions] <= 0:
            return None
        return round((s.iloc[-1] / s.iloc[-1 - sessions] - 1) * 100, 2)


def multiples(price: float, f: Fund | None, is_fin: bool) -> dict:
    """Market cap + multiples at `price` (₹) with fundamentals `f`. Nones when not meaningful."""
    out = {"mcap_cr": None, "pe": None, "pb": None, "ev_ebitda": None, "eps_ttm": None, "bvps": None,
           "suspect": None}
    if f is not None and f.suspect:
        out["suspect"] = f.suspect
        return out
    if f is None or not f.shares or f.shares <= 0 or price is None or price <= 0:
        return out
    mcap = price * f.shares   # ₹ × crore shares = ₹ crore
    out["mcap_cr"] = round(mcap, 2)
    if f.pat_ttm is not None:
        out["eps_ttm"] = round(f.pat_ttm / f.shares, 4)
        if f.pat_ttm > 0:
            out["pe"] = round(mcap / f.pat_ttm, 4)
    if f.equity and f.equity > 0:
        out["bvps"] = round(f.equity / f.shares, 4)
        out["pb"] = round(mcap / f.equity, 4)
    if out["pe"] is not None and not PE_SANE[0] <= out["pe"] <= PE_SANE[1]:
        # unit / share-count glitch in the source (e.g. statements in the wrong currency): per-share values
        # and multiples are unusable -> null them, callers report a data gap
        return {**{k: None for k in out}, "suspect": f"implied P/E {out['pe']:.2f} outside {PE_SANE}"}
    if not is_fin and f.ebitda_ttm and f.ebitda_ttm > 0:
        ev = mcap + (f.debt or 0) - (f.cash or 0)
        if ev > 0:
            out["ev_ebitda"] = round(ev / f.ebitda_ttm, 4)
    return out
