from datetime import date, timedelta

import pandas as pd
import pytest

from prebelljobs.analytics.adjust import (
    apply_factors,
    ca_price_factor,
    cumulative_multiplier,
    detect_gaps,
    gap_visible,
    match_nice_ratio,
    source_basis_breaks,
)


def frame(closes, start=date(2026, 1, 1), vols=None, highs=None, lows=None, src=None, prev=None):
    idx = [start + timedelta(days=i) for i in range(len(closes))]
    df = pd.DataFrame({"open": closes, "high": highs or closes, "low": lows or closes, "close": closes,
                       "volume": vols or [1000.0] * len(closes)}, index=idx)
    if src:
        df["source"] = src
        df["prev_close"] = prev
    return df


def test_split_and_bonus_factors():
    assert ca_price_factor("split", 1, 5) == pytest.approx(0.2)          # 1 -> 5 split
    assert ca_price_factor("split", 10, 1) == pytest.approx(10)          # reverse split
    assert ca_price_factor("bonus", 1, 1) == pytest.approx(0.5)          # 1:1 bonus
    assert ca_price_factor("bonus", 2, 1) == pytest.approx(2 / 3)        # 1 new for 2 held
    assert ca_price_factor("dividend", 1, 1) is None
    assert ca_price_factor("split", None, 5) is None


def test_cumulative_product_applies_only_before_ex_date():
    d = [date(2026, 1, i) for i in range(1, 6)]
    m = cumulative_multiplier(d, [(date(2026, 1, 3), 0.5), (date(2026, 1, 5), 0.2)])
    assert m == pytest.approx([0.1, 0.1, 0.2, 0.2, 1.0])


def test_apply_factors_adjusts_prices_and_volume():
    df = frame([100.0, 100.0, 50.0], vols=[10.0, 10.0, 20.0])
    out = apply_factors(df, [(df.index[2], 0.5)])
    assert list(out["close"]) == [50.0, 50.0, 50.0]
    assert list(out["volume"]) == [20.0, 20.0, 20.0]
    assert list(out["raw_close"]) == [100.0, 100.0, 50.0]


def test_gap_visible_detects_already_adjusted_source():
    assert gap_visible(0.5, 0.52)          # raw data: the bonus gap is there
    assert not gap_visible(0.5, 1.01)      # Yahoo already adjusted: no gap
    assert not gap_visible(0.2, 0.97)


def test_nice_ratio_match_uses_range_and_tolerance():
    # TECHM 2026-11-30: 1813.9 -> close 950.5, range 897.9–950.5 -> 1:1 bonus (0.5)
    assert match_nice_ratio(1813.9, 950.5, 897.9, 950.5) == pytest.approx(0.5)
    assert match_nice_ratio(1240.85, 315.01, 310, 320) == pytest.approx(0.25)
    # VEDL-like 0.351 with range 268.7–292 on prev 773.6: no nice ratio fits
    assert match_nice_ratio(773.6, 271.55, 268.7, 292.0) is None


def test_detect_gaps_split_vs_crash():
    base = [100.0] * 25
    split = frame(base + [50.0, 50.5, 51.0, 50.8], vols=[1000.0] * 25 + [2100.0, 2000, 2000, 2000])
    g = detect_gaps(split)
    assert len(g) == 1 and g[0].factor == pytest.approx(0.5)
    # crash: -36% on 27x volume -> flagged, not a nice-ratio adjustment
    crash = frame(base + [64.0, 62.0, 61.0, 60.0], vols=[1000.0] * 25 + [27000.0, 9000, 8000, 7000])
    g = detect_gaps(crash)
    assert len(g) == 1 and g[0].factor is None and g[0].reason in ("volume spike", "no nice ratio")
    # one-day bad print that recovers -> not applied
    blip = frame(base + [50.0, 100.0, 100.0, 100.0])
    g = detect_gaps(blip)
    assert g[0].factor is None and g[0].reason == "recovered"


def test_source_basis_break_restores_continuity():
    # Yahoo rows already bonus-adjusted (~880), bhavcopy raw (~1777, exchange prev_close 1746.2)
    df = frame([870.0, 873.1, 1777.5, 1813.9, 950.5],
               src=["yfinance", "yfinance", "nse_bhavcopy", "nse_bhavcopy", "nse_bhavcopy"],
               prev=[None, None, 1746.2, 1777.5, 1813.9], highs=[870, 873.1, 1780, 1820, 950.5],
               lows=[870, 873.1, 1770, 1810, 897.9])
    breaks = source_basis_breaks(df)
    assert len(breaks) == 1 and breaks[0][1] == pytest.approx(2.0, rel=1e-3)
    adj = apply_factors(df[["open", "high", "low", "close", "volume"]], breaks + [(df.index[4], 0.5)])
    assert adj["close"].iloc[1] == pytest.approx(873.1 * 2.0 * 0.5, rel=1e-3)   # Yahoo rows unchanged
    assert adj["close"].iloc[3] == pytest.approx(906.95)                       # bhavcopy raw halved
