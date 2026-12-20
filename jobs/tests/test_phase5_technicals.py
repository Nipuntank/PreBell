from datetime import date, timedelta

import numpy as np
import pandas as pd
import pytest

from prebelljobs.analytics.technicals import (
    classify_trend,
    cluster_levels,
    rsi_wilder,
    sma,
    support_resistance,
    technicals_at,
)

# StockCharts' Wilder RSI worked example (14 periods); their table rounds the averages to 2 dp, so allow 0.15.
CLOSES = [44.34, 44.09, 44.15, 43.61, 44.33, 44.83, 45.10, 45.42, 45.84, 46.08, 45.89, 46.03, 45.61, 46.28,
          46.28, 46.00, 46.03, 46.41, 46.22]


def test_rsi_matches_known_values():
    r = rsi_wilder(np.array(CLOSES), 14)
    assert np.isnan(r[13])
    assert r[14] == pytest.approx(70.53, abs=0.15)
    assert r[15] == pytest.approx(66.32, abs=0.15)
    assert r[16] == pytest.approx(66.55, abs=0.15)
    assert r[17] == pytest.approx(69.41, abs=0.15)
    assert r[18] == pytest.approx(66.36, abs=0.15)


def test_sma():
    s = sma(np.arange(1.0, 11.0), 5)
    assert np.isnan(s[3]) and s[4] == 3.0 and s[9] == 8.0


def test_cluster_and_support_resistance():
    assert cluster_levels([100, 100.5, 101, 120]) == [(pytest.approx(100.5), 3), (120.0, 1)]
    # zig-zag between 90 and 110, now at 100 -> support ~90, resistance ~110
    x = np.array([100, 95, 90, 95, 100, 105, 110, 105, 100, 95, 90, 95, 100, 105, 110, 105, 100] * 3, dtype=float)
    s, r = support_resistance(x, x, 100.0)
    assert s == pytest.approx(95, abs=5.1) and s < 100
    assert r > 100 and r == pytest.approx(105, abs=5.1)


def test_trend_rules():
    assert classify_trend(110, 105, 100, 1.0) == "up"
    assert classify_trend(90, 95, 100, -1.0) == "down"
    assert classify_trend(102, 105, 100, 1.0) == "sideways"
    assert classify_trend(110, 105, None, 1.0) == "up"


def test_technicals_at_uptrend_series():
    n = 300
    closes = np.linspace(100, 200, n) + np.sin(np.arange(n)) * 2
    idx = [date(2025, 1, 1) + timedelta(days=i) for i in range(n)]
    df = pd.DataFrame({"open": closes, "high": closes + 1, "low": closes - 1, "close": closes,
                       "volume": np.full(n, 1000.0)}, index=idx)
    t = technicals_at(df, n - 1)
    assert t["trend"] == "up"
    assert t["dma50"] == pytest.approx(float(np.mean(closes[-50:])), rel=1e-6)
    assert t["dma200"] == pytest.approx(float(np.mean(closes[-200:])), rel=1e-6)
    assert t["vol_ratio_20d"] == pytest.approx(1.0)
    assert t["returns"]["1m"] == pytest.approx((closes[-1] / closes[-22] - 1) * 100, abs=0.01)
    assert t["pct_from_52w_high"] <= 0
    assert t["support"] is None or t["support"] < t["close"]
