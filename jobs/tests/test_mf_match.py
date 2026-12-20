"""Groww mutual-fund holdings statement: parsing + matching scheme names to the AMFI master."""
import json

import pytest
from conftest import FAKE_NAME, FAKE_PAN

from prebelljobs.importers import mf_match
from prebelljobs.importers.broker_csv import broker_to_preview, mf_account_label, parse_broker_statement
from prebelljobs.importers.mapping import FakeLookup, map_rows


def scheme(code, name, plan, option, amc, category="", nav=None, nav_date="2026-11-30"):
    return {"schemeCode": code, "name": name, "plan": plan, "optionType": option, "amc": amc,
            "category": category, "latestNav": nav, "latestNavDate": nav_date}


# A small synthetic slice of mf_scheme: each fund in its direct/regular × growth/IDCW variants.
MASTER = [
    scheme(1001, "Parag Parikh Flexi Cap Fund", "direct", "growth", "PPFAS Mutual Fund", "Equity Scheme - Flexi Cap Fund", "95.9"),
    scheme(1002, "Parag Parikh Flexi Cap Fund", "regular", "growth", "PPFAS Mutual Fund", "Equity Scheme - Flexi Cap Fund", "88.1"),
    scheme(1003, "Parag Parikh Flexi Cap Fund", "direct", "idcw", "PPFAS Mutual Fund", "Equity Scheme - Flexi Cap Fund", "40.2"),
    scheme(1101, "Kotak Liquid Fund", "direct", "growth", "Kotak Mahindra Mutual Fund", "Debt Scheme - Liquid Fund", "5814.3"),
    scheme(1102, "Kotak Liquid Fund", "regular", "growth", "Kotak Mahindra Mutual Fund", "Debt Scheme - Liquid Fund", "5700.1"),
    scheme(1103, "Kotak Liquid Fund", "direct", "idcw", "Kotak Mahindra Mutual Fund", "Debt Scheme - Liquid Fund", "1222.0"),
    scheme(1201, "UTI Nifty 50 Index Fund", "direct", "growth", "UTI Mutual Fund", "Other Scheme - Index Funds", "184.2"),
    scheme(1202, "UTI - Nifty Next 50 Index Fund", "direct", "growth", "UTI Mutual Fund", "Other Scheme - Index Funds", "27.5"),
    scheme(1301, "Nippon India Small Cap Fund", "direct", "growth", "Nippon India Mutual Fund", "Equity Scheme - Small Cap Fund", "205.4"),
    scheme(1302, "Nippon India Nifty Smallcap 250 Index Fund", "direct", "growth", "Nippon India Mutual Fund", "Other Scheme - Index Funds", "35.6"),
    scheme(1401, "Mirae Asset ELSS Tax Saver Fund", "direct", "growth", "Mirae Asset Mutual Fund", "Equity Scheme - ELSS", "60.7"),
    scheme(1402, "Mirae Asset ELSS Tax Saver Fund", "regular", "growth", "Mirae Asset Mutual Fund", "Equity Scheme - ELSS", "52.0"),
    scheme(1501, "ICICI Prudential Gold ETF FOF", "direct", "growth", "ICICI Prudential Mutual Fund", "Other Scheme - FoF Domestic", "39.6"),
    scheme(1502, "ICICI Prudential Silver ETF FOF", "direct", "growth", "ICICI Prudential Mutual Fund", "Other Scheme - FoF Domestic", "23.1"),
    # master lists this FoF under "regular" only (with no option): offered for review, never auto-picked
    scheme(1601, "Motilal Oswal Nasdaq 100 Fund of Fund", "regular", None, "Motilal Oswal Mutual Fund", "Other Scheme - FoF Overseas", "62.6"),
    # two live "regular growth" plans with one name (legacy retail plan): only the NAV tells them apart
    scheme(1701, "Nippon India Liquid Fund", "regular", "growth", "Nippon India Mutual Fund", "Debt Scheme - Liquid Fund", "6152.0"),
    scheme(1702, "Nippon India Liquid Fund", "regular", "growth", "Nippon India Mutual Fund", "Debt Scheme - Liquid Fund", "6944.7"),
    scheme(1801, "HDFC Flexi Cap Fund", "direct", "growth", "HDFC Mutual Fund", "Equity Scheme - Flexi Cap Fund", "2456.5"),
    scheme(1802, "HDFC Flexi Cap Fund", "direct", "idcw", "HDFC Mutual Fund", "Equity Scheme - Flexi Cap Fund", "90.1"),
    scheme(1803, "HDFC Mid Cap Fund", "direct", "growth", "HDFC Mutual Fund", "Equity Scheme - Mid Cap Fund", "234.5"),
]
LOOKUP = FakeLookup(named=MASTER)


def mf_row(name, amc=None, qty=None, value=None, category=None):
    return {"assetType": "mf", "isin": None, "symbol": None, "name": name, "amc": amc, "category": category,
            "qty": qty, "value": value, "price": None, "instrumentId": None, "schemeCode": None}


def matched(name, **kw):
    r = mf_row(name, **kw)
    map_rows([r], LOOKUP)
    return r


# ---------------------------------------------------------------- name parsing


@pytest.mark.parametrize("name,plan,option", [
    ("HDFC Mid Cap Fund Direct Growth", "direct", "growth"),
    ("HDFC Flexi Cap Direct Plan Growth", "direct", "growth"),
    ("Axis Bluechip Fund - Direct Plan - Growth Option", "direct", "growth"),
    ("Kotak Liquid Regular Growth", "regular", "growth"),
    ("HDFC Flexi Cap Fund Direct IDCW", "direct", "idcw"),
    ("HDFC Flexi Cap Fund - Regular Plan - IDCW Reinvestment", "regular", "idcw_reinvest"),
    ("SBI Bluechip Fund Direct Dividend Payout", "direct", "idcw"),
    ("HDFC Growth Opportunities Fund Direct IDCW", "direct", "idcw"),  # "Growth" in the scheme name
    ("Some Fund", None, None),
])
def test_plan_and_option(name, plan, option):
    assert mf_match.parse_plan(name) == plan
    assert mf_match.parse_option(name) == option


def test_normalise_unifies_spellings():
    n = mf_match.normalise
    assert n("HDFC Flexi Cap Direct Plan Growth") == n("HDFC Flexi Cap Fund") == "hdfc flexi cap"
    assert n("ICICI Prudential Silver ETF FoF Direct Growth") == n("ICICI Prudential Silver ETF FOF")
    assert n("Motilal Oswal Nasdaq 100 Fund of Fund Direct Growth") == n("Motilal Oswal Nasdaq 100 FoF")
    assert n("Quant SmallCap Fund - Direct Plan - Growth Option") == n("quant Small Cap Fund")
    assert n("SBI Gold Direct Plan Growth") == n("SBI GOLD FUND") == "sbi gold"
    assert n("Axis ELSS- Tax Saver Fund") == n("Axis ELSS Tax Saver Fund Regular Growth")


def test_similarity_is_pg_trgm():
    assert mf_match.similarity("abc", "abc") == 1.0
    assert mf_match.similarity("", "abc") == 0.0
    # pg_trgm: select similarity('word', 'two words') = 0.36363637
    assert round(mf_match.similarity("word", "two words"), 4) == 0.3636


# ---------------------------------------------------------------- matching


@pytest.mark.parametrize("name,amc,code", [
    ("Parag Parikh Flexi Cap Fund Direct Growth", "PPFAS Mutual Fund", 1001),
    ("Parag Parikh Flexi Cap Fund Regular Growth", "PPFAS Mutual Fund", 1002),
    ("Parag Parikh Flexi Cap Fund Direct IDCW", "PPFAS Mutual Fund", 1003),
    ("Kotak Liquid Direct Growth", "Kotak Mahindra Mutual Fund", 1101),             # liquid
    ("Kotak Liquid Fund Regular Plan Growth", None, 1102),
    ("UTI Nifty 50 Index Fund Direct Growth", "UTI Mutual Fund", 1201),             # index, not Next 50
    ("UTI Nifty Next 50 Index Fund Direct Growth", "UTI Mutual Fund", 1202),
    ("Nippon India Small Cap Fund Direct Growth", "Nippon India Mutual Fund", 1301),  # small cap, not the index
    ("Mirae Asset ELSS Tax Saver Fund Direct Growth", "Mirae Asset Mutual Fund", 1401),  # ELSS
    ("ICICI Prudential Gold ETF FoF Direct Growth", "ICICI Prudential Mutual Fund", 1501),  # FoF
    ("ICICI Prudential Silver ETF FoF Direct Growth", None, 1502),
    ("HDFC Flexi Cap Direct Plan Growth", "HDFC Mutual Fund", 1801),
])
def test_match_by_name(name, amc, code):
    r = matched(name, amc=amc)
    assert r["schemeCode"] == code, r.get("candidates")
    assert r["schemeName"] == next(s["name"] for s in MASTER if s["schemeCode"] == code)
    assert r["matchScore"] >= mf_match.MATCH_MIN
    assert r["candidates"][0]["schemeCode"] == code


def test_plan_and_option_must_match():
    # no direct IDCW of the Mirae fund in the master: never falls back to growth / regular by itself
    r = matched("Mirae Asset ELSS Tax Saver Fund Direct IDCW")
    assert r["schemeCode"] is None
    assert {c["schemeCode"] for c in r["candidates"]} <= {1401, 1402}


def test_other_plan_only_is_review():
    r = matched("Motilal Oswal Nasdaq 100 Fund of Fund Direct Growth", amc="Motilal Oswal Mutual Fund")
    assert r["schemeCode"] is None
    assert r["candidates"][0]["schemeCode"] == 1601


def test_same_name_twice_needs_nav():
    r = matched("Nippon India Liquid Fund Regular Growth")
    assert r["schemeCode"] is None and {c["schemeCode"] for c in r["candidates"][:2]} == {1701, 1702}
    # value / units = 6950 → the plan whose NAV is 6944.7
    r = matched("Nippon India Liquid Fund Regular Growth", qty="2", value="13900")
    assert r["schemeCode"] == 1702


def test_amc_mismatch_blocks():
    r = matched("Kotak Liquid Direct Growth", amc="Some Other Mutual Fund")
    assert r["schemeCode"] is None


def test_unknown_fund_unmatched():
    r = matched("Imaginary Bharat Opportunities Fund Direct Growth", amc="Imaginary Mutual Fund")
    assert r["schemeCode"] is None and r["candidates"] == []


def test_isin_still_wins():
    lk = FakeLookup(schemes=[(9001, "INF000000001", None)], named=MASTER)
    r = {**mf_row("Kotak Liquid Direct Growth"), "isin": "INF000000001"}
    map_rows([r], lk)
    assert r["schemeCode"] == 9001 and "candidates" not in r


# ---------------------------------------------------------------- Groww MF statement file


def test_groww_mf_statement(fixtures):
    p = parse_broker_statement(fixtures / "groww_mf_holdings.xlsx", "groww")
    assert p["mfStatement"] is True
    assert p["statementDate"] == "2026-11-30"
    rows = {r["name"]: r for r in p["rows"]}
    assert len(rows) == 8  # the second Parag Parikh folio is merged into the first
    pp = rows["Parag Parikh Flexi Cap Fund Direct Growth"]
    assert pp["assetType"] == "mf" and pp["isin"] is None and pp["symbol"] is None
    assert pp["qty"] == "110.5"
    assert pp["costTotal"] == "9900"
    assert pp["avgCost"] == "89.5928"  # invested / units
    assert pp["value"] == "10592.17"
    assert pp["amc"] == "PPFAS Mutual Fund" and pp["category"] == "Flexi Cap"
    assert all(r["accountKey"] == "groww:mf" for r in p["rows"])
    # summary / personal-details rows are not holdings, and nothing personal leaks into the preview
    pv = broker_to_preview(p, "groww", None)
    blob = json.dumps(pv)
    assert FAKE_PAN not in blob and FAKE_NAME not in blob and "9999999999" not in blob
    assert "11112222" not in blob  # folio numbers are not copied
    assert pv["accounts"] == [{"key": "groww:mf", "kind": "mf_folio", "provider": "groww", "label": "Groww MF",
                               "externalRefMasked": None}]


def test_groww_mf_statement_matching(fixtures):
    p = parse_broker_statement(fixtures / "groww_mf_holdings.xlsx", "groww")
    map_rows(p["rows"], LOOKUP)
    got = {r["name"]: r["schemeCode"] for r in p["rows"]}
    assert got == {
        "Parag Parikh Flexi Cap Fund Direct Growth": 1001,
        "Kotak Liquid Direct Growth": 1101,
        "UTI Nifty 50 Index Fund Direct Growth": 1201,
        "Nippon India Small Cap Fund Direct Growth": 1301,
        "Mirae Asset ELSS Tax Saver Fund Direct Growth": 1401,
        "ICICI Prudential Gold ETF FoF Direct Growth": 1501,
        "Motilal Oswal Nasdaq 100 Fund of Fund Direct Growth": None,  # review: master has regular only
        "Imaginary Bharat Opportunities Fund Direct Growth": None,
    }
    review = next(r for r in p["rows"] if r["name"].startswith("Motilal"))
    assert review["candidates"][0]["schemeCode"] == 1601


def test_mf_account_label():
    assert mf_account_label("groww", None) == "Groww MF"
    assert mf_account_label("groww", "Asha") == "Asha MF"      # stays apart from the stocks account "Asha"
    assert mf_account_label("groww", "Mom mutual funds") == "Mom mutual funds"


def test_stock_statement_unchanged(fixtures):
    p = parse_broker_statement(fixtures / "groww_holdings.xlsx", "groww")
    assert p["mfStatement"] is False
    assert all(r["accountKey"] == "groww:main" and "amc" not in r for r in p["rows"])
    assert broker_to_preview(p, "groww", None)["accounts"][0]["kind"] == "demat"
