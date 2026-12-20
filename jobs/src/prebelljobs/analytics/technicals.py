"""Technical indicators on ADJUSTED prices (job `technicals` -> technical_daily).

DMA50/200 (simple), RSI14 (Wilder), vol_ratio_20d = today's volume / average of the previous 20 sessions,
support/resistance from clustered pivot lows/highs over the last 120 sessions, trend:
  up       close > DMA50 > DMA200 and DMA50 rising (vs 10 sessions ago)
  down     close < DMA50 < DMA200 and DMA50 falling
  sideways otherwise (with < 200 sessions: close vs DMA50 + DMA50 slope only)
Extra fields for signals (not stored in technical_daily): golden/death cross in the last 10 sessions,
% from 52-week high, 1/3/6/12-month returns (21/63/126/252 sessions).

Run: `prebelljobs technicals [--days N]` (N latest trading dates per instrument, default 1).
"""
from __future__ import annotations

import argparse
import logging
import math
from datetime import date, timedelta

import numpy as np
import pandas as pd

from ..common.db import connect
from ..registry import JOB_ARGS, job
from .adjust import load_adjusted

log = logging.getLogger(__name__)

PIVOT_WINDOW = 5
SR_LOOKBACK = 120
CLUSTER_PCT = 0.015
RETURN_WINDOWS = {"1m": 21, "3m": 63, "6m": 126, "12m": 252}


def sma(values: np.ndarray, n: int) -> np.ndarray:
    out = np.full(len(values), np.nan)
    if len(values) >= n:
        c = np.cumsum(np.insert(values.astype(float), 0, 0.0))
        out[n - 1:] = (c[n:] - c[:-n]) / n
    return out


def rsi_wilder(closes: np.ndarray, n: int = 14) -> np.ndarray:
    """Wilder RSI: seed = simple mean of the first n gains/losses, then avg = (prev*(n-1) + x) / n."""
    closes = np.asarray(closes, dtype=float)
    out = np.full(len(closes), np.nan)
    if len(closes) <= n:
        return out
    d = np.diff(closes)
    gains, losses = np.clip(d, 0, None), np.clip(-d, 0, None)
    ag, al = gains[:n].mean(), losses[:n].mean()

    def rsi(g, lo):
        if lo == 0:
            return 100.0 if g > 0 else 50.0
        return 100 - 100 / (1 + g / lo)

    out[n] = rsi(ag, al)
    for i in range(n, len(d)):
        ag = (ag * (n - 1) + gains[i]) / n
        al = (al * (n - 1) + losses[i]) / n
        out[i + 1] = rsi(ag, al)
    return out


def pivots(values: np.ndarray, kind: str, w: int = PIVOT_WINDOW) -> list[float]:
    """Pivot lows ('low') / highs ('high'): a point that is the extreme of the +-w window around it."""
    out = []
    for i in range(w, len(values) - w):
        win = values[i - w:i + w + 1]
        if np.isnan(values[i]):
            continue
        if (kind == "low" and values[i] == np.nanmin(win)) or (kind == "high" and values[i] == np.nanmax(win)):
            out.append(float(values[i]))
    return out


def cluster_levels(levels: list[float], pct: float = CLUSTER_PCT) -> list[tuple[float, int]]:
    """Group nearby levels (within pct of the cluster mean); returns (mean level, touches) sorted by level."""
    out: list[list[float]] = []
    for lv in sorted(levels):
        if out and abs(lv / np.mean(out[-1]) - 1) <= pct:
            out[-1].append(lv)
        else:
            out.append([lv])
    return [(float(np.mean(c)), len(c)) for c in out]


def support_resistance(high: np.ndarray, low: np.ndarray, close: float) -> tuple[float | None, float | None]:
    lows = cluster_levels(pivots(low, "low"))
    highs = cluster_levels(pivots(high, "high"))
    below = [lv for lv, _ in lows + highs if lv < close * 0.995]
    above = [lv for lv, _ in highs + lows if lv > close * 1.005]
    support = max(below) if below else (float(np.nanmin(low)) if len(low) and np.nanmin(low) < close else None)
    resistance = min(above) if above else (float(np.nanmax(high)) if len(high) and np.nanmax(high) > close else None)
    return support, resistance


def classify_trend(close: float, dma50: float | None, dma200: float | None, slope50: float | None) -> str:
    if dma50 is None or slope50 is None:
        return "sideways"
    if dma200 is not None:
        if close > dma50 > dma200 and slope50 > 0:
            return "up"
        if close < dma50 < dma200 and slope50 < 0:
            return "down"
        return "sideways"
    if close > dma50 and slope50 > 0:
        return "up"
    if close < dma50 and slope50 < 0:
        return "down"
    return "sideways"


def _n(v) -> float | None:
    return None if v is None or (isinstance(v, float) and math.isnan(v)) else float(v)


def compute_series(df: pd.DataFrame) -> dict[str, np.ndarray]:
    c = df["close"].astype(float).to_numpy()
    return {"close": c, "dma50": sma(c, 50), "dma200": sma(c, 200), "rsi14": rsi_wilder(c, 14)}


def technicals_at(df: pd.DataFrame, pos: int, series: dict | None = None) -> dict:
    """Indicators for row `pos` of an adjusted OHLCV frame (only data up to pos is used)."""
    s = series or compute_series(df)
    c = s["close"]
    close = float(c[pos])
    dma50, dma200, rsi = _n(s["dma50"][pos]), _n(s["dma200"][pos]), _n(s["rsi14"][pos])
    slope50 = None
    if pos >= 10 and dma50 is not None and not math.isnan(s["dma50"][pos - 10]):
        slope50 = dma50 - float(s["dma50"][pos - 10])
    vol = df["volume"].astype(float).to_numpy() if "volume" in df else np.full(len(c), np.nan)
    vol_ratio = None
    if pos >= 20:
        prev = vol[pos - 20:pos]
        avg = np.nanmean(prev) if np.isfinite(prev).any() else np.nan
        if avg and not math.isnan(avg) and avg > 0 and not math.isnan(vol[pos]):
            vol_ratio = float(vol[pos] / avg)
    lo_i = max(0, pos - SR_LOOKBACK + 1)
    hi_arr = df["high"].astype(float).to_numpy()[lo_i:pos + 1] if "high" in df else c[lo_i:pos + 1]
    lo_arr = df["low"].astype(float).to_numpy()[lo_i:pos + 1] if "low" in df else c[lo_i:pos + 1]
    hi_arr = np.where(np.isnan(hi_arr), c[lo_i:pos + 1], hi_arr)
    lo_arr = np.where(np.isnan(lo_arr), c[lo_i:pos + 1], lo_arr)
    support, resistance = support_resistance(hi_arr, lo_arr, close)
    golden = death = False
    for k in range(max(1, pos - 9), pos + 1):
        a50, a200, b50, b200 = s["dma50"][k - 1], s["dma200"][k - 1], s["dma50"][k], s["dma200"][k]
        if np.isnan([a50, a200, b50, b200]).any():
            continue
        golden |= bool(a50 <= a200 and b50 > b200)
        death |= bool(a50 >= a200 and b50 < b200)
    w52 = c[max(0, pos - 251):pos + 1]
    h52 = float(np.nanmax(w52))
    rets = {}
    for k, n in RETURN_WINDOWS.items():
        rets[k] = round((close / float(c[pos - n]) - 1) * 100, 2) if pos >= n and c[pos - n] > 0 else None
    return {
        "close": round(close, 4), "dma50": _r(dma50), "dma200": _r(dma200), "rsi14": _r(rsi, 2),
        "vol_ratio_20d": _r(vol_ratio), "support": _r(support), "resistance": _r(resistance),
        "trend": classify_trend(close, dma50, dma200, slope50), "golden_cross": golden, "death_cross": death,
        "pct_from_52w_high": round((close / h52 - 1) * 100, 2) if h52 > 0 else None,
        "history_days": pos + 1, "returns": rets,
    }


def _r(v, nd: int = 4):
    return None if v is None else round(float(v), nd)


def scope_ids(conn) -> list[int]:
    return [r[0] for r in conn.execute(
        """select distinct t.instrument_id from tracked_instrument t join instrument i on i.id = t.instrument_id
           where i.kind in ('stock','etf') and i.is_active""").fetchall()]


UPSERT = """
insert into technical_daily (instrument_id, trade_date, dma50, dma200, rsi14, vol_ratio_20d, support, resistance, trend)
values (%s,%s,%s,%s,%s,%s,%s,%s,%s)
on conflict (instrument_id, trade_date) do update set dma50=excluded.dma50, dma200=excluded.dma200,
  rsi14=excluded.rsi14, vol_ratio_20d=excluded.vol_ratio_20d, support=excluded.support,
  resistance=excluded.resistance, trend=excluded.trend
"""


def run_technicals(conn, days: int = 1, ids: list[int] | None = None) -> int:
    ids = ids or scope_ids(conn)
    start = date.today() - timedelta(days=int(400 + days * 1.6))
    n = 0
    for chunk in range(0, len(ids), 100):
        data = load_adjusted(conn, ids[chunk:chunk + 100], start)
        rows = []
        for iid, df in data.items():
            if len(df) < 15:
                continue
            s = compute_series(df)
            for pos in range(max(14, len(df) - days), len(df)):
                t = technicals_at(df, pos, s)
                rows.append((iid, df.index[pos], t["dma50"], t["dma200"], t["rsi14"], t["vol_ratio_20d"],
                             t["support"], t["resistance"], t["trend"]))
        with conn.cursor() as cur:
            cur.executemany(UPSERT, rows)
        n += len(rows)
    return n


@job("technicals")
def technicals():
    p = argparse.ArgumentParser(prog="technicals")
    p.add_argument("--days", type=int, default=1)
    a, _ = p.parse_known_args(JOB_ARGS)
    with connect() as conn:
        n = run_technicals(conn, a.days)
        conn.commit()
    return n, {"rows": n, "days": a.days}
