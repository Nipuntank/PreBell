from datetime import date, datetime, timedelta

import pytest

from prebelljobs.analytics.pit import Fund
from prebelljobs.analytics.scores import pct_rank_groups, red_flags, score_universe
from prebelljobs.analytics.signal_track import forward_returns
from prebelljobs.analytics.signals import (
    DEFAULT_WEIGHTS,
    build_signal,
    buy_zone,
    composite,
    decide,
    news_factor,
    technical_factor,
)
from prebelljobs.analytics.valuation import fair_band


def test_sector_percentile_and_small_sector_fallback():
    vals = {1: 10, 2: 20, 3: 30, 4: 40, 5: 50, 6: 5, 7: None}
    groups = {1: "IT", 2: "IT", 3: "IT", 4: "IT", 5: "IT", 6: "Tiny", 7: "IT"}
    r = pct_rank_groups(vals, groups)
    assert r[1] == 10 and r[5] == 90 and r[3] == 50          # mid-rank within the 5-name sector
    assert r[6] == pytest.approx(1 / 2 / 6 * 100, abs=0.01)  # 1-name sector ranks against all 6 values
    assert r[7] is None
    low = pct_rank_groups(vals, groups, higher_better=False)
    assert low[1] == 90


def test_score_universe_weights():
    inputs = {i: {"roe": i, "pe": 50 - i, "rev_cagr": i, "vs_dma50": 1 + i / 100} for i in range(1, 7)}
    sc = score_universe(inputs, {i: "S" for i in inputs})
    assert sc[6]["quality"] > sc[1]["quality"] and sc[6]["value"] > sc[1]["value"]
    assert sc[6]["total"] == pytest.approx(
        (0.3 * sc[6]["quality"] + 0.25 * sc[6]["value"] + 0.25 * sc[6]["growth"] + 0.2 * sc[6]["momentum"]), abs=0.02)


def _fund(**kw):
    ann = kw.pop("annual")
    base = {"fiscal_year": 2026, "period_end": date(2026, 3, 31), "published_on": date(2026, 5, 30), "pat_ttm": 100,
                "ebitda_ttm": 200, "revenue_ttm": 1000, "equity": 500, "debt": 100, "cash": 50, "ebit": 150, "interest": 10, "shares": 10,
                "annual": ann, "quarters": []}
    base.update(kw)
    return Fund(**base)


def test_red_flags():
    ann = [{"fiscal_year": 2024, "pat": 100, "cfo": 30, "shares": 10}, {"fiscal_year": 2025, "pat": 100, "cfo": 40,
           "shares": 11}, {"fiscal_year": 2026, "pat": 110, "cfo": 20, "shares": 12}]
    f = _fund(annual=ann, debt=900)
    sh = [{"quarter_end": date(2026, 3, 31), "promoter": 60, "pledged": 5},
          {"quarter_end": date(2026, 6, 30), "promoter": 58, "pledged": 9},
          {"quarter_end": date(2026, 9, 30), "promoter": 55, "pledged": 12}]
    flags, _gaps = red_flags(f, sh, False, 0.5)
    codes = {x["code"]: x["severe"] for x in flags}
    assert codes == {"pledge_high": True, "pledge_rising": False, "promoter_falling": False, "cfo_below_pat": True,
                     "high_debt": True, "dilution": False, "low_volume": False}
    # financials: no D/E or CFO flags
    flags, _ = red_flags(f, [], True, 5)
    assert not {x["code"] for x in flags} & {"high_debt", "cfo_below_pat"}
    assert "no shareholding data" in red_flags(f, [], True, 5)[1]


def test_signal_rules_and_red_flag_override():
    good = {"fundamentals": 80, "valuation": 70, "technicals": 80, "news": None, "performance": 70}
    assert decide(good, 76, "up", [], 100, 105) == ("buy", False)
    assert decide(good, 76, "up", [{"code": "high_debt", "severe": True}], 100, 105) == ("avoid", True)
    assert decide(good, 76, "up", [{"code": "low_volume", "severe": False}], 100, 105) == ("accumulate", False)
    assert decide({**good, "valuation": 30}, 62, "sideways", [], 150, 105) == ("wait", False)
    assert decide({**good, "fundamentals": 30}, 40, "down", [], 100, 105) == ("avoid", False)
    assert decide({**good, "fundamentals": 50}, 50, "sideways", [], 100, 105) == ("hold", False)
    assert decide({"fundamentals": None, "technicals": 10}, 10, "down", [], 100, None) == ("hold", False)


def test_composite_renormalises_missing():
    f = {"fundamentals": 60, "valuation": None, "technicals": 80, "news": None, "performance": None}
    assert composite(f, DEFAULT_WEIGHTS) == pytest.approx((60 * 0.3 + 80 * 0.25) / 0.55, abs=0.01)


def test_buy_zone_intersection_and_fallbacks():
    t = {"support": 100.0, "dma50": 108.0, "close": 115.0}
    # overlap: support zone 98–108 (DMA50 extends it), fair 95–104
    assert buy_zone(t, {"fair_low": 95.0, "fair_mid": 104.0}) == (98.0, 104.0, "fair_and_support")
    # cheap vs fair value: fair band above support zone -> support zone
    assert buy_zone(t, {"fair_low": 150.0, "fair_mid": 170.0}) == (98.0, 108.0, "support_only")
    # expensive: fair band below support zone -> fair band
    assert buy_zone(t, {"fair_low": 60.0, "fair_mid": 70.0}) == (60.0, 70.0, "valuation_only")
    assert buy_zone(None, {"fair_low": 60.0, "fair_mid": 70.0})[2] == "valuation_only"
    assert buy_zone({"support": None}, None) == (None, None, "none")


def test_fair_band():
    b = fair_band({"eps_ttm": 10.0, "bvps": 50.0}, 100, 50, 200, 10, {"pe": 25.0, "pb": 4.0, "ev_ebitda": 15.0},
                  {"pe": 20.0, "pb": 5.0, "ev_ebitda": 12.0}, False)
    # pe 10×20=200, pb 50×4=200, ev (200×12 −100+50)/10 = 235 -> 0.5×200 + 0.3×235 + 0.2×200 = 210.5
    assert b["fair_mid"] == pytest.approx(210.5)
    assert b["fair_low"] == pytest.approx(210.5 * 0.85) and b["fair_high"] == pytest.approx(210.5 * 1.15)
    assert fair_band({"eps_ttm": -1.0, "bvps": None}, 0, 0, None, 10, {}, {}, False)["fair_mid"] is None


def test_technical_and_news_factor():
    up = {"trend": "up", "close": 110, "dma50": 105, "dma200": 100, "golden_cross": True, "rsi14": 55,
          "vol_ratio_20d": 2, "pct_from_52w_high": -1}
    assert technical_factor(up) == 100
    down = {"trend": "down", "close": 80, "dma50": 90, "dma200": 100, "death_cross": True, "rsi14": 25,
            "pct_from_52w_high": -40}
    assert technical_factor(down) == 0
    d = date(2026, 11, 30)
    items = [{"at": datetime(2026, 11, 28), "direction": "positive", "size": "large", "confidence": "high"},
             {"at": datetime(2026, 11, 10), "direction": "negative", "size": "small", "confidence": "low"},
             {"at": datetime(2026, 9, 1), "direction": "negative", "size": "large", "confidence": "high"}]
    f, net, n = news_factor(items, d)
    assert n == 2 and net == pytest.approx((3 - 0.25) / (3 + 0.25), abs=0.001) and f > 90
    assert news_factor([], d) == (None, None, 0)


def test_build_signal_contract_keys():
    t = {"trend": "up", "close": 110.0, "dma50": 105.0, "dma200": 100.0, "rsi14": 55.0, "support": 100.0,
         "resistance": 120.0, "vol_ratio_20d": 1.0, "golden_cross": False, "death_cross": False,
         "pct_from_52w_high": -5.0}
    v = {"pe": 18.0, "pb": 3.0, "ev_ebitda": 10.0, "pe_5y_median": 22.0, "sector_pe_median": 20.0,
         "fair_low": 95.0, "fair_mid": 112.0, "fair_high": 129.0}
    sc = {"quality": 80, "value": 70, "growth": 75, "momentum": 70, "total": 74, "red_flags": [], "data_gaps": []}
    s = build_signal(price=110.0, price_date=date(2026, 11, 30), t=t, v=v, sc=sc,
                     rets={"1m": 2, "3m": 5, "6m": 10, "12m": 20}, nifty={"1m": 1, "3m": 2, "6m": 3, "12m": 5},
                     sector_6m=4, news=(None, None, 0), weights=DEFAULT_WEIGHTS, fund_date=date(2026, 5, 30),
                     data_gaps=[])
    r = s["reasons"]
    assert set(r) >= {"lines", "main_risk", "composite", "factors", "weights", "scores", "red_flags", "forced_avoid",
                      "technicals", "valuation", "returns", "news", "buy_zone_basis", "data_gaps", "as_of"}
    assert len(r["lines"]) == 3 and r["as_of"] == {"price": "2026-11-30", "fundamentals": "2026-05-30"}
    assert s["signal"] == "buy" and (s["buy_zone_low"], s["buy_zone_high"]) == (98.0, 105.0)
    assert "no news analysis" in r["data_gaps"]


def test_forward_returns():
    dates = [date(2026, 1, 1) + timedelta(days=i) for i in range(300)]
    closes = [100.0 + i for i in range(300)]
    fr = forward_returns(dates, closes, date(2026, 1, 1))
    assert fr["entry"] == 100 and fr["1m"] == pytest.approx(21.0) and fr["12m"] == pytest.approx(252.0)
    late = forward_returns(dates, closes, dates[-10])
    assert late["1m"] is None
    # signal on a non-trading date uses the last close before it
    assert forward_returns(dates[::2], closes[::2], dates[1])["entry"] == 100


def test_multiples_sanity_guard_and_share_jump():
    from prebelljobs.analytics.pit import multiples
    ann = [{"fiscal_year": 2026, "pat": 100, "cfo": 120, "shares": 10}]
    ok = multiples(200.0, _fund(annual=ann), False)         # mcap 2000 / PAT 100 -> P/E 20
    assert ok["pe"] == pytest.approx(20.0) and ok["suspect"] is None
    # HCLTECH-like glitch: statements ~85x too big -> implied P/E 0.24 -> everything nulled
    bad = multiples(200.0, _fund(annual=ann, pat_ttm=8500, equity=42500), False)
    assert bad["pe"] is None and bad["pb"] is None and bad["eps_ttm"] is None and "P/E" in bad["suspect"]
    flagged = multiples(200.0, _fund(annual=ann, suspect="share count jumped 4.0x vs prior year"), False)
    assert flagged["pe"] is None and flagged["suspect"].startswith("share count")


def test_statements_currency_check():
    from prebelljobs.analytics.fundamentals import statements_look_inr
    assert statements_look_inr([{"eps": 68.0}], 66.0)          # labelled USD but really INR (HCLTECH)
    assert not statements_look_inr([{"eps": 0.8}], 75.0)       # genuinely USD (INFY ADR basis)
    assert not statements_look_inr([{"eps": 68.0}], None)
