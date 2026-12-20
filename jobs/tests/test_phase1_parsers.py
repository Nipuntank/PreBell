"""Phase 1 parser tests — small excerpts of the real source files under tests/fixtures."""
from datetime import date
from decimal import Decimal
from pathlib import Path

import pandas as pd

from prebelljobs.adapters import amfi, ibja, nse, upstox
from prebelljobs.maintenance import db_backup
from prebelljobs.maintenance.retention_archive import write_archive

FX = Path(__file__).parent / "fixtures"


def fx(name: str) -> bytes:
    return (FX / name).read_bytes()


def test_equity_lists():
    eq = nse.parse_equity_list(fx("EQUITY_L.csv"))
    assert [e.symbol for e in eq] == ["20MICRONS", "21STCENMGM", eq[2].symbol]
    assert eq[0].isin == "INE144J01027" and eq[0].series == "EQ" and eq[0].name == "20 Microns Limited"
    sme = nse.parse_equity_list(fx("SME_EQUITY_L.csv"))  # underscore headers
    assert len(sme) == 2 and all(len(s.isin) == 12 for s in sme) and sme[0].series in ("SM", "ST")
    etf = nse.parse_etf_list(fx("eq_etfseclist.csv"))
    assert etf[0].symbol == "NIFTYBEES" and etf[0].isin == "INF204KB14I2"
    assert etf[0].name == "NIFTYBEES ETF (Nifty 50)"            # underlying has no 'ETF' → synthesized
    assert etf[1].name.startswith("Nippon India ETF")          # underlying already names the ETF


def test_nifty500_constituents():
    rows = nse.parse_index_constituents(fx("ind_nifty500list.csv"))
    assert rows[0].symbol == "360ONE" and rows[0].industry == "Financial Services"
    assert rows[0].isin == "INE466L01038"


def test_udiff_bhavcopy_zip():
    rows = nse.parse_udiff_bhavcopy(fx("BhavCopy_NSE_CM_0_0_0_20261130_F_0000.csv.zip"))
    by = {r.symbol: r for r in rows}
    infy = by["INFY"]
    assert infy.trade_date == date(2026, 11, 30) and infy.series == "EQ"
    assert infy.close > 0 and infy.prev_close > 0 and infy.volume > 0
    assert by["SGBJUN28"].series == "GB" and nse.kind_for_series("GB") == "sgb"
    assert nse.kind_for_series("EQ") is None


def test_delivery_and_index_close():
    deliv = nse.parse_sec_bhavdata_delivery(fx("sec_bhavdata_full_30112026.csv"))
    assert deliv[("20MICRONS", "EQ")] == Decimal("56.39")
    assert ("21STCENMGM", "BE") not in deliv                  # '-' means no delivery data
    idx = {r.nse_name: r for r in nse.parse_ind_close_all(fx("ind_close_all_30112026.csv"))}
    assert idx["Nifty 50"].close == Decimal("26150.55") and idx["Nifty 50"].trade_date == date(2026, 11, 30)
    assert idx["India VIX"].change_pct == Decimal("-2.36")
    codes = {d["nse_name"].lower() for d in nse.INDEX_DEFS}
    assert "nifty bank" in codes and "india vix" in codes


def test_holidays_and_fiidii():
    hols = nse.parse_holidays(fx("nse_holidays.json"))
    assert hols[0] == nse.Holiday(date(2026, 1, 15), "Municipal Corporation Election - Maharashtra")
    diwali = next(h for h in hols if h.holiday_date == date(2026, 11, 8))
    assert diwali.description == "Diwali Laxmi Pujan"          # trailing '*' stripped
    f = nse.parse_fiidii(fx("fiidii.json"))
    assert f.trade_date == date(2026, 11, 30)
    assert f.fii_net == Decimal("6305.37") and f.dii_net == Decimal("-2305.55")
    assert f.fii_buy - f.fii_sell == f.fii_net


def test_upstox_holidays():
    hs = upstox.parse_holidays(fx("upstox_holidays.json"))
    assert [(h.holiday_date, h.special_session) for h in hs] == [(date(2026, 1, 26), False),
                                                                 (date(2026, 11, 8), True)]


def test_navall_new_format():
    s = amfi.parse_navall(fx("NAVAll_sample.txt").decode())
    first = s[0]
    assert first.scheme_code == 135762 and first.isin_growth == "INF846K01WO1" and first.isin_reinvest is None
    assert first.amc == "Axis Mutual Fund" and first.plan == "direct" and first.option_type == "growth"
    assert first.category.startswith("Children") and first.nav_date == date(2026, 11, 30)
    assert any(x.option_type == "idcw" and x.plan == "regular" for x in s)
    assert any(x.category == "Close Ended - Income" for x in s)


def test_navall_legacy_format_and_options():
    s = amfi.parse_navall(fx("NAVAll_legacy.txt").decode())
    assert [(x.plan, x.option_type) for x in s] == [("direct", "growth"), ("regular", "idcw"), ("regular", "bonus")]
    assert s[1].isin_reinvest == "INF000A01AC7" and s[2].isin_growth is None and s[2].nav is None
    assert s[0].category == "Equity Scheme - Large Cap Fund" and s[0].amc == "Example Mutual Fund"
    assert amfi.parse_option("IDCW Reinvestment Option", "") == "idcw_reinvest"
    assert amfi.parse_option("", "Foo Fund - Payout of Income Distribution cum capital withdrawal") == "idcw"
    assert amfi.parse_option("", "Foo ETF") is None


def test_dedupe_isins():
    a = amfi.Scheme(2, "INF1", None, "b", None, None, "direct", "growth", None, None)
    b = amfi.Scheme(1, "INF1", "INF2", "a", None, None, "direct", "growth", None, None)
    amfi.dedupe_isins([a, b])
    assert b.isin_growth == "INF1" and a.isin_growth is None   # lowest scheme code keeps it


def test_mfapi_history():
    h = amfi.parse_mfapi_history(fx("mfapi_135762.json"))
    assert h == [(date(2026, 11, 30), Decimal("31.88150")), (date(2026, 11, 27), Decimal("31.70000"))]


def test_ibja_page():
    page = ibja.parse_ibja(fx("ibja_sample.html").decode(), today=date(2026, 12, 1))
    assert page.rate_date == date(2026, 11, 30)               # PM equals the chart's last point
    assert page.rates[("gold_999", "pm")] == Decimal(125131)
    assert page.rates[("silver_999", "am")] == Decimal(153850)
    assert ("gold_995", "am") in page.rates and ("gold_916", "pm") in page.rates
    assert ("gold_999", date(2026, 11, 27), Decimal(126299)) in page.history
    # AM published, PM not yet → the table belongs to today
    html = fx("ibja_sample.html").decode().replace('id="lblGold999_PM">125131', 'id="lblGold999_PM">')
    assert ibja.parse_ibja(html, today=date(2026, 12, 1)).rate_date == date(2026, 12, 1)


def test_write_archive_merges_and_dedupes(tmp_path):
    df1 = pd.DataFrame({"instrument_id": [1, 1], "trade_date": [date(2020, 1, 1), date(2021, 1, 4)],
                        "close": [10.0, 11.0]})
    files = write_archive(tmp_path, "price_daily", df1, "trade_date", ["instrument_id", "trade_date"])
    assert sorted(Path(f).name for f in files) == ["2020.parquet", "2021.parquet"]
    df2 = pd.DataFrame({"instrument_id": [1, 2], "trade_date": [date(2020, 1, 1), date(2020, 1, 2)],
                        "close": [10.5, 5.0]})
    write_archive(tmp_path, "price_daily", df2, "trade_date", ["instrument_id", "trade_date"])
    got = pd.read_parquet(tmp_path / "price_daily" / "2020.parquet")
    assert len(got) == 2 and got.loc[got.instrument_id == 1, "close"].item() == 10.5


def test_backup_prune(tmp_path, monkeypatch):
    monkeypatch.setattr(db_backup, "backup_dir", lambda: tmp_path)
    for i in range(10):
        (tmp_path / f"prebell-2026010{i}-000000.dump").write_bytes(b"x")
    removed = db_backup.prune(keep=8)
    assert removed == ["prebell-20260100-000000.dump", "prebell-20260101-000000.dump"]
    assert len(list(tmp_path.glob("*.dump"))) == 8


def test_amfi_missed_weekday():
    from prebelljobs.importers.amfi_nav import missed_weekday
    assert not missed_weekday(date(2026, 12, 3), date(2026, 12, 4))   # consecutive days
    assert not missed_weekday(date(2026, 11, 27), date(2026, 11, 30))  # Fri → Mon: only a weekend between
    assert not missed_weekday(date(2026, 12, 3), date(2026, 12, 3))   # nothing new
    assert missed_weekday(date(2026, 11, 30), date(2026, 12, 3))      # Tue + Wed missed
    assert missed_weekday(date(2026, 11, 27), date(2026, 12, 1))      # Mon missed across the weekend


def test_yahoo_drop_unsettled():
    from datetime import datetime

    from prebelljobs.adapters import yahoo
    from prebelljobs.common.config import IST
    bars = {"^NSEI": [yahoo.Bar(date(2026, 12, 3), None, None, None, Decimal(1), None),
                      yahoo.Bar(date(2026, 12, 4), None, None, None, Decimal(2), None)]}
    mid_session = yahoo.drop_unsettled(bars, datetime(2026, 12, 4, 12, 30, tzinfo=IST))
    assert [b.day for b in mid_session["^NSEI"]] == [date(2026, 12, 3)]
    evening = yahoo.drop_unsettled(bars, datetime(2026, 12, 4, 19, 30, tzinfo=IST))
    assert [b.day for b in evening["^NSEI"]] == [date(2026, 12, 3), date(2026, 12, 4)]
