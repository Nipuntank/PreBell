"""Signal engine (§12.2) -> signal_daily, + signal_change alerts / brief items (job `signals`).

Composite (0–100) = weighted factors, renormalised over those available
  fundamentals 30%  mean(quality, growth) from scores
  valuation    20%  value score (P/E, P/B, EV/EBITDA vs sector + own 5-yr median)
  technicals   25%  rule points: trend 25, >DMA50 15, >DMA200 15, golden/death cross ±10, RSI zone 15,
                    breakout on volume 10, distance from 52w high 10
  news         15%  50 + 50 × net impact of the last 30 days (news_impact; null when none)
  performance  10%  1/3/6/12-month excess return vs Nifty 50 and 6-month vs sector median
  (analytics_config 'signal_weights' overrides)
Rules (in order)
  severe red flag                                           -> avoid (forced)
  composite < 35, or fundamentals < 35 and trend down        -> avoid (needs fundamentals)
  composite >= 70, valuation >= 50, trend up, no red flags   -> buy
  composite >= 60, fundamentals >= 55, price <= zone_high×1.03 -> accumulate
  fundamentals >= 55 and (valuation < 40 or trend down)      -> wait
  otherwise                                                  -> hold
Buy zone = fair band [fair_low, fair_mid] ∩ support zone [support×0.98, support×1.05 (up to DMA50 when it sits
within 10% above support and below the price)]; no overlap -> support zone when the stock is cheap vs fair value,
fair band when it is expensive; one side missing -> the other ('support_only' / 'valuation_only').

Alerts: when today's signal differs from the previous LIVE (non-backfill) signal, one alert_event per user who
stars or holds the stock (kind signal_change, severity normal) + a morning brief_item (section 'signals').
Backfill (`--backfill-weeks N`): point-in-time signals for past Fridays, is_backfill = true, no news, no alerts.
"""
from __future__ import annotations

import argparse
import logging
import statistics
from datetime import date, datetime, timedelta

from psycopg.types.json import Jsonb

from ..common.db import connect
from ..registry import JOB_ARGS, job
from .pit import Universe
from .scores import DEFAULT_WEIGHTS as SCORE_WEIGHTS
from .scores import load_weights, scores_asof, techs_asof
from .valuation import Valuer

log = logging.getLogger(__name__)

DEFAULT_WEIGHTS = {"fundamentals": 0.30, "valuation": 0.20, "technicals": 0.25, "news": 0.15, "performance": 0.10}
LABEL = {"buy": "Buy", "accumulate": "Accumulate", "hold": "Hold", "wait": "Wait", "avoid": "Avoid"}
SIZE_W = {"small": 1.0, "medium": 2.0, "large": 3.0}
CONF_W = {"low": 0.5, "medium": 0.75, "high": 1.0}
DIR_W = {"positive": 1.0, "negative": -1.0, "neutral": 0.0, "mixed": 0.0}


def clamp(x: float, lo: float = 0, hi: float = 100) -> float:
    return max(lo, min(hi, x))


# ----------------------------------------------------------------------------------- factors

def technical_factor(t: dict | None) -> float | None:
    if not t:
        return None
    pts = {"up": 25, "sideways": 12, "down": 0}[t["trend"]]
    c = t["close"]
    for k in ("dma50", "dma200"):
        pts += (15 if c > t[k] else 0) if t.get(k) else 7
    pts += 10 if t.get("golden_cross") else 0
    pts -= 10 if t.get("death_cross") else 0
    r = t.get("rsi14")
    if r is not None:
        pts += 15 if 40 <= r <= 65 else 10 if 65 < r <= 75 else 8 if 30 <= r < 40 else 6 if r < 30 else 3
    if (t.get("vol_ratio_20d") or 0) >= 1.5 and (t.get("pct_from_52w_high") or -100) >= -3:
        pts += 10
    h = t.get("pct_from_52w_high")
    if h is not None:
        pts += 10 if h >= -10 else 5 if h >= -25 else 0
    return round(clamp(pts), 2)


def news_factor(items: list[dict], d: date) -> tuple[float | None, float | None, int]:
    """(factor, net -1..1, count) from impacts published in the 30 days up to d."""
    num = den = 0.0
    n = 0
    for it in items:
        at = it["at"].date() if isinstance(it["at"], datetime) else it["at"]
        age = (d - at).days
        if age < 0 or age > 30:
            continue
        mag = SIZE_W.get(it["size"], 1) * CONF_W.get(it["confidence"], 0.5) * (1.0 if age <= 7 else 0.5)
        num += DIR_W.get(it["direction"], 0) * mag
        den += mag
        n += 1
    if not n or not den:
        return None, None, n
    net = num / den
    return round(50 + 50 * net, 2), round(net, 3), n


def performance_factor(rets: dict, nifty: dict, sector_6m: float | None) -> float | None:
    parts = []
    for k in ("1m", "3m", "6m", "12m"):
        if rets.get(k) is not None and nifty.get(k) is not None:
            parts.append(clamp(50 + (rets[k] - nifty[k]) * 2))
    if rets.get("6m") is not None and sector_6m is not None:
        parts.append(clamp(50 + (rets["6m"] - sector_6m) * 2))
    return round(statistics.mean(parts), 2) if parts else None


def composite(factors: dict, weights: dict) -> float | None:
    tot = sum(weights[k] for k, v in factors.items() if v is not None and weights.get(k))
    if not tot:
        return None
    return round(sum(v * weights[k] for k, v in factors.items() if v is not None and weights.get(k)) / tot, 2)


def buy_zone(t: dict | None, v: dict | None) -> tuple[float | None, float | None, str]:
    sup = (t or {}).get("support")
    tech = None
    if sup:
        lo, hi = sup * 0.98, sup * 1.05
        dma50, close = (t or {}).get("dma50"), (t or {}).get("close")
        if dma50 and close and sup < dma50 <= sup * 1.10 and dma50 < close:
            hi = max(hi, dma50)
        tech = (lo, hi)
    fair = (v["fair_low"], v["fair_mid"]) if v and v.get("fair_low") and v.get("fair_mid") else None
    if tech and fair:
        lo, hi = max(tech[0], fair[0]), min(tech[1], fair[1])
        if lo <= hi:
            return round(lo, 2), round(hi, 2), "fair_and_support"
        if fair[0] > tech[1]:          # cheap vs fair value: the support zone is the buy zone
            return round(tech[0], 2), round(tech[1], 2), "support_only"
        return round(fair[0], 2), round(fair[1], 2), "valuation_only"   # expensive: wait for fair value
    if tech:
        return round(tech[0], 2), round(tech[1], 2), "support_only"
    if fair:
        return round(fair[0], 2), round(fair[1], 2), "valuation_only"
    return None, None, "none"


def decide(factors: dict, comp: float | None, trend: str | None, flags: list[dict], price: float | None,
           zone_high: float | None) -> tuple[str, bool]:
    """Returns (signal, forced_avoid)."""
    if any(f.get("severe") for f in flags):
        return "avoid", True
    fund, val = factors.get("fundamentals"), factors.get("valuation")
    if comp is None:
        return "hold", False
    # price-only data (no fundamentals) never yields Avoid on its own: §12.2 needs weak fundamentals or flags
    if fund is not None and (comp < 35 or (fund < 35 and trend == "down")):
        return "avoid", False
    if comp >= 70 and val is not None and val >= 50 and trend == "up" and not flags:
        return "buy", False
    if comp >= 60 and fund is not None and fund >= 55 and price and zone_high and price <= zone_high * 1.03:
        return "accumulate", False
    if fund is not None and fund >= 55 and ((val is not None and val < 40) or trend == "down"):
        return "wait", False
    return "hold", False


# ----------------------------------------------------------------------------------- text

def _fy(as_of_fund: str | None) -> str:
    return f" (to {as_of_fund})" if as_of_fund else ""


def reason_lines(f: dict, sc: dict, t: dict | None, v: dict | None, rets: dict, nifty: dict,
                 flags: list[dict], news: tuple, price_date: str) -> list[str]:
    cands: list[tuple[float, str]] = []
    for fl in flags:
        cands.append((100 if fl.get("severe") else 60, "Red flag: " + fl["text"]))
    fund = f.get("fundamentals")
    if fund is not None:
        word = "Strong" if fund >= 65 else "Weak" if fund <= 35 else "Average"
        cands.append((abs(fund - 50), (f"{word} fundamentals: quality {sc.get('quality') or 0:.0f}, growth "
                                      f"{sc.get('growth') or 0:.0f} (sector percentile)")))
    val = f.get("valuation")
    if val is not None and v and v.get("pe"):
        word = "Cheap" if val >= 65 else "Expensive" if val <= 35 else "Fairly valued"
        own = f"own 5-yr median {v['pe_5y_median']:.1f}" if v.get("pe_5y_median") else "no 5-yr history"
        sec = f"sector {v['sector_pe_median']:.1f}" if v.get("sector_pe_median") else "sector n/a"
        cands.append((abs(val - 50), f"{word}: P/E {v['pe']:.1f} vs {own}, {sec} ({price_date})"))
    tech = f.get("technicals")
    if tech is not None and t:
        rsi = f", RSI {t['rsi14']:.0f}" if t.get("rsi14") is not None else ""
        if t["trend"] == "up":
            txt = f"Uptrend: price above 50 & 200 DMA{rsi}"
        elif t["trend"] == "down":
            txt = f"Downtrend: price below 50 & 200 DMA{rsi}"
        else:
            rel = f"{(t['close'] / t['dma200'] - 1) * 100:+.1f}% vs 200 DMA" if t.get("dma200") else "no 200 DMA yet"
            txt = f"Sideways: {rel}{rsi}"
        if t.get("golden_cross"):
            txt += "; golden cross"
        if t.get("death_cross"):
            txt += "; death cross"
        cands.append((abs(tech - 50), txt + f" ({price_date})"))
    perf = f.get("performance")
    if perf is not None and rets.get("12m") is not None and nifty.get("12m") is not None:
        cands.append((abs(perf - 50) * 0.8, (f"12-month return {rets['12m']:+.1f}% vs Nifty {nifty['12m']:+.1f}% "
                                            f"({price_date})")))
    nf = f.get("news")
    if nf is not None:
        cands.append((abs(nf - 50), (f"News flow {'positive' if nf > 55 else 'negative' if nf < 45 else 'mixed'}: "
                                    f"{news[2]} analysed items in 30 days")))
    cands.sort(key=lambda x: -x[0])
    lines = [c[1] for c in cands[:3]]
    if fund is None and len(lines) < 3:
        lines.append("No fundamentals loaded yet — signal uses price data only")
    return lines[:3]


def main_risk(f: dict, sc: dict, t: dict | None, v: dict | None, rets: dict, nifty: dict, flags: list[dict]) -> str:
    sev = [fl for fl in flags if fl.get("severe")]
    if sev:
        return sev[0]["text"]
    if flags:
        return flags[0]["text"]
    if f.get("fundamentals") is None:
        return "Fundamentals not loaded: quality and valuation are unknown"
    avail = {k: x for k, x in f.items() if x is not None}
    k = min(avail, key=avail.get)
    if k == "fundamentals":
        return f"Weak business metrics: quality {sc.get('quality') or 0:.0f}, growth {sc.get('growth') or 0:.0f} " \
               f"(sector percentile)"
    if k == "valuation" and v and v.get("pe"):
        return f"Valuation: P/E {v['pe']:.1f} vs sector {v.get('sector_pe_median') or 0:.1f} — de-rating risk " \
               f"if growth slows"
    if k == "technicals" and t:
        return "Weak price trend — could fall further toward support" + \
               (f" ₹{t['support']:.0f}" if t.get("support") else "")
    if k == "performance" and rets.get("12m") is not None and nifty.get("12m") is not None:
        return f"Lagging the market: {rets['12m'] - nifty['12m']:+.1f} pts vs Nifty over 12 months"
    if k == "news":
        return "Negative news flow in the last 30 days"
    return "Market-wide fall would hit this stock too"


# ----------------------------------------------------------------------------------- assembly

def build_signal(*, price: float, price_date: date, t: dict | None, v: dict | None, sc: dict | None,
                 rets: dict, nifty: dict, sector_6m: float | None, news: tuple, weights: dict,
                 fund_date: date | None, data_gaps: list[str]) -> dict:
    sc = sc or {}
    flags = sc.get("red_flags", [])
    fund = None
    if sc.get("quality") is not None or sc.get("growth") is not None:
        fund = round(statistics.mean([x for x in (sc.get("quality"), sc.get("growth")) if x is not None]), 2)
    factors = {"fundamentals": fund, "valuation": sc.get("value") if v and v.get("pe") is not None else None,
               "technicals": technical_factor(t), "news": news[0],
               "performance": performance_factor(rets, nifty, sector_6m)}
    if factors["valuation"] is None and sc.get("value") is not None and v:
        factors["valuation"] = sc.get("value")
    comp = composite(factors, weights)
    lo, hi, basis = buy_zone(t, v)
    sig, forced = decide(factors, comp, (t or {}).get("trend"), flags, price, hi)
    pd_s = price_date.isoformat()
    gaps = list(data_gaps)
    if news[0] is None:
        gaps.append("no news analysis")
    reasons = {
        "lines": reason_lines(factors, sc, t, v, rets, nifty, flags, news, pd_s),
        "main_risk": main_risk(factors, sc, t, v, rets, nifty, flags),
        "composite": comp, "factors": factors, "weights": weights,
        "scores": {k: sc.get(k) for k in ("quality", "value", "growth", "momentum", "total")},
        "red_flags": flags, "forced_avoid": forced,
        "technicals": None if not t else {k: t.get(k) for k in (
            "trend", "close", "dma50", "dma200", "rsi14", "support", "resistance", "vol_ratio_20d",
            "golden_cross", "death_cross", "pct_from_52w_high")},
        "valuation": None if not v else {k: v.get(k) for k in (
            "pe", "pb", "ev_ebitda", "pe_5y_median", "sector_pe_median", "fair_low", "fair_mid", "fair_high")},
        "returns": {**{k: rets.get(k) for k in ("1m", "3m", "6m", "12m")},
                    **{f"nifty_{k}": nifty.get(k) for k in ("1m", "3m", "6m", "12m")}},
        "news": {"net": news[1], "count": news[2]},
        "buy_zone_basis": basis, "data_gaps": gaps,
        "as_of": {"price": pd_s, "fundamentals": fund_date.isoformat() if fund_date else None},
    }
    return {"signal": sig, "buy_zone_low": lo, "buy_zone_high": hi, "reasons": reasons, "score_total": comp,
            "price": round(price, 4)}


def signals_asof(u: Universe, d: date, valuer: Valuer, weights: dict, score_weights: dict,
                 use_news: bool = True) -> tuple[dict[int, dict], dict, dict]:
    """Compute signal rows for every instrument with a price on/before d. Returns (signals, vals, scores)."""
    vals = valuer.asof(d)
    techs = techs_asof(u, d)
    sc = scores_asof(u, d, vals, techs, score_weights)
    nifty = {k: u.nifty_return(d, n) for k, n in {"1m": 21, "3m": 63, "6m": 126, "12m": 252}.items()}
    by_sector: dict[str, list] = {}
    for iid, (t, _, _) in techs.items():
        if t and t["returns"].get("6m") is not None:
            by_sector.setdefault(u.inst[iid]["sector"], []).append(t["returns"]["6m"])
    out = {}
    for iid, (t, _, _) in techs.items():
        if t is None:
            continue
        pos = u.price_pos(iid, d)
        pdate = u.prices[iid].index[pos]
        if (d - pdate).days > 10:      # stale / delisted: no signal
            continue
        f = u.fund_asof(iid, d)
        sec = by_sector.get(u.inst[iid]["sector"], [])
        news = news_factor(u.news.get(iid, []), d) if use_news else (None, None, 0)
        s = sc.get(iid, {})
        gaps = list(s.get("data_gaps", ["no fundamentals"]))
        suspect = ((vals.get(iid) or {}).get("basis") or {}).get("suspect")
        if suspect:
            gaps.append(f"valuation skipped: fundamentals failed sanity check ({suspect})")
        out[iid] = build_signal(price=t["close"], price_date=pdate, t=t, v=vals.get(iid), sc=s, rets=t["returns"],
                                nifty=nifty, sector_6m=statistics.median(sec) if len(sec) >= 3 else None,
                                news=news, weights=weights, fund_date=f.published_on if f else None,
                                data_gaps=gaps)
    return out, vals, sc


# ----------------------------------------------------------------------------------- DB

UPSERT = """
insert into signal_daily (instrument_id, signal_date, signal, buy_zone_low, buy_zone_high, reasons, prev_signal,
                          score_total, price, is_backfill, computed_at)
values (%(iid)s, %(d)s, %(signal)s, %(buy_zone_low)s, %(buy_zone_high)s, %(reasons)s, %(prev)s,
        %(score_total)s, %(price)s, %(backfill)s, now())
on conflict (instrument_id, signal_date) do update set
  signal = excluded.signal, buy_zone_low = excluded.buy_zone_low, buy_zone_high = excluded.buy_zone_high,
  reasons = excluded.reasons, prev_signal = excluded.prev_signal, score_total = excluded.score_total,
  price = excluded.price, is_backfill = excluded.is_backfill, computed_at = now(),
  explanation = case when signal_daily.signal = excluded.signal then signal_daily.explanation end,
  explained_at = case when signal_daily.signal = excluded.signal then signal_daily.explained_at end
where not (excluded.is_backfill and not signal_daily.is_backfill)
"""


def previous_signals(conn, d: date, live_only: bool) -> dict[int, str]:
    rows = conn.execute(
        f"""select distinct on (instrument_id) instrument_id, signal from signal_daily
            where signal_date < %s {"and not is_backfill" if live_only else ""}
            order by instrument_id, signal_date desc""", (d,)).fetchall()
    return {iid: s for iid, s in rows}


def next_trading_day(conn, d: date) -> date:
    hol = {r[0] for r in conn.execute(
        "select holiday_date from market_holiday where exchange='NSE' and segment='equity' and not is_special_session "
        "and holiday_date > %s and holiday_date < %s", (d, d + timedelta(days=15))).fetchall()}
    n = d + timedelta(days=1)
    while n.weekday() >= 5 or n in hol:
        n += timedelta(days=1)
    return n


def alert_payload(sym: str, prev: str, row: dict) -> tuple[str, dict]:
    title = f"{sym}: signal {LABEL[prev]} → {LABEL[row['signal']]}"
    lines = list(row["reasons"]["lines"])
    if row["buy_zone_low"] and row["buy_zone_high"]:
        lines.append(f"Buy zone ₹{row['buy_zone_low']:,.0f}–₹{row['buy_zone_high']:,.0f} (price ₹{row['price']:,.2f})")
    lines.append("Main risk: " + row["reasons"]["main_risk"])
    msg = title + " — " + "; ".join(lines)
    payload = {"title": title, "lines": lines,
               "buttons": [{"text": "Full analysis", "action": f"report:{sym}"}, {"text": "Open", "action": f"open:{sym}"}],
               "url": f"/company/{sym}"}
    return msg, payload


def write_signals(conn, u: Universe, d: date, sigs: dict[int, dict], prev: dict[int, str], backfill: bool,
                  live_prev: dict[int, str] | None = None) -> dict:
    with conn.cursor() as cur:
        cur.executemany(UPSERT, [{"iid": iid, "d": d, **{k: r[k] for k in ("signal", "buy_zone_low", "buy_zone_high",
                                                                            "score_total", "price")},
                                  "reasons": Jsonb(r["reasons"]), "prev": prev.get(iid), "backfill": backfill}
                                 for iid, r in sigs.items()])
    alerts = briefs = 0
    if backfill:
        return {"alerts": 0, "briefs": 0}
    live_prev = live_prev if live_prev is not None else {}
    bdate = next_trading_day(conn, d)
    for iid, r in sigs.items():
        p = live_prev.get(iid)
        if not p or p == r["signal"] or not u.watchers.get(iid):
            continue
        sym = u.inst[iid]["symbol"]
        msg, payload = alert_payload(sym, p, r)
        for uid in u.watchers[iid]:
            alerts += conn.execute(
                """insert into alert_event (user_id, kind, severity, dedupe_key, message, payload, instrument_id, status)
                   values (%s, 'signal_change', 'normal', %s, %s, %s, %s, 'queued')
                   on conflict (user_id, dedupe_key) do nothing""",
                (uid, f"signal_change:{iid}:{d.isoformat()}", msg, Jsonb(payload), iid)).rowcount
            exists = conn.execute(
                """select 1 from brief_item where user_id = %s and brief_kind = 'morning' and brief_date = %s
                   and section = 'signals' and content->>'symbol' = %s""", (uid, bdate, sym)).fetchone()
            if not exists:
                conn.execute(
                    """insert into brief_item (user_id, brief_kind, brief_date, section, priority, content)
                       values (%s, 'morning', %s, 'signals', 4, %s)""",
                    (uid, bdate, Jsonb({"text": f"{sym}: {LABEL[p]} → {LABEL[r['signal']]}"
                                        + (f" (buy zone ₹{r['buy_zone_low']:,.0f}–₹{r['buy_zone_high']:,.0f})"
                                           if r["buy_zone_low"] else ""),
                                        "symbol": sym, "signal": r["signal"], "prev": p})))
                briefs += 1
    return {"alerts": alerts, "briefs": briefs}


def backfill_dates(u: Universe, weeks: int, before: date) -> list[date]:
    """Last trading day on/before each of the past `weeks` Fridays (from the Nifty calendar)."""
    days = list(u.nifty.index)
    out = []
    fri = before - timedelta(days=(before.weekday() - 4) % 7 or 7)
    for _ in range(weeks):
        cands = [x for x in days if x <= fri]
        if cands and cands[-1] not in out:
            out.append(cands[-1])
        fri -= timedelta(days=7)
    return sorted(out)


def run_signals(conn, backfill_weeks: int = 0) -> dict:
    u = Universe.load(conn)
    weights = load_weights(conn, "signal_weights", DEFAULT_WEIGHTS)
    sweights = load_weights(conn, "score_weights", SCORE_WEIGHTS)
    valuer = Valuer(u)
    stats: dict = {}
    if backfill_weeks:
        prev: dict[int, str] = {}
        dates = backfill_dates(u, backfill_weeks, u.latest_date)
        first = previous_signals(conn, dates[0], live_only=False) if dates else {}
        prev.update(first)
        n = 0
        for d in dates:
            sigs, _, _ = signals_asof(u, d, valuer, weights, sweights, use_news=False)
            write_signals(conn, u, d, sigs, prev, backfill=True)
            prev.update({iid: r["signal"] for iid, r in sigs.items()})
            n += len(sigs)
            conn.commit()
            log.info("backfill %s: %d signals", d, len(sigs))
        stats["backfill"] = {"dates": len(dates), "rows": n, "from": str(dates[0]) if dates else None,
                             "to": str(dates[-1]) if dates else None}
    d = u.latest_date
    sigs, _, _ = signals_asof(u, d, valuer, weights, sweights)
    prev = previous_signals(conn, d, live_only=False)
    live_prev = previous_signals(conn, d, live_only=True)
    stats.update(write_signals(conn, u, d, sigs, prev, backfill=False, live_prev=live_prev))
    dist: dict[str, int] = {}
    for r in sigs.values():
        dist[r["signal"]] = dist.get(r["signal"], 0) + 1
    stats.update({"date": str(d), "rows": len(sigs), "distribution": dist,
                  "changed": sum(1 for i, r in sigs.items() if prev.get(i) and prev[i] != r["signal"])})
    return stats


@job("signals")
def signals():
    p = argparse.ArgumentParser(prog="signals")
    p.add_argument("--backfill-weeks", type=int, default=0)
    a, _ = p.parse_known_args(JOB_ARGS)
    with connect() as conn:
        stats = run_signals(conn, a.backfill_weeks)
        conn.commit()
    return stats["rows"] + stats.get("backfill", {}).get("rows", 0), stats
