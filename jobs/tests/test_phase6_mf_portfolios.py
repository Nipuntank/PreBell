"""Phase 6: AMC monthly portfolio parsers (trimmed real October-2026 disclosures)."""
import io
import json
from datetime import date, datetime
from pathlib import Path

import openpyxl
import pytest

from prebelljobs.adapters import amc_portfolios as ap
from prebelljobs.pipelines.mf_portfolios import add_months, map_funds

F = Path(__file__).parent / "fixtures" / "phase6"


def by_name(fp: ap.FundPortfolio) -> dict[str, ap.Row]:
    return {r.security_name: r for r in ap.collapse_rows(fp.rows)}


def only(data: bytes, **kw) -> ap.FundPortfolio:
    ps = ap.parse_workbook(data, **kw)
    assert len(ps) == 1, [p.fund_name for p in ps]
    return ps[0]


# --------------------------------------------------------------------------- pure helpers

@pytest.mark.parametrize("a,b", [
    ("ICICI Prudential Large Cap Fund (erstwhile Bluechip Fund)", "ICICI Prudential Large Cap Fund"),
    ("Axis Bluechip Fund - Direct Plan - Growth", "Axis Large Cap Fund"),
    ("SBI NIFTY INDEX FUND", "SBI Nifty Index Fund"),
    ("Mirae Asset Large & Midcap Fund", "Mirae Asset Large and Midcap Fund"),
    ("Parag Parikh Flexi Cap Fund (An open-ended dynamic equity scheme ...)", "Parag Parikh Flexi Cap Fund"),
])
def test_norm_fund_key_equal(a, b):
    assert ap.norm_fund_key(a) == ap.norm_fund_key(b)


def test_norm_fund_key_keeps_distinct_funds_apart():
    assert ap.norm_fund_key("HDFC Retirement Fund - Equity Plan") != ap.norm_fund_key(
        "HDFC Retirement Fund - Hybrid-Debt Plan")
    assert ap.norm_fund_key("SBI Large Cap Fund") != ap.norm_fund_key("SBI Large and Midcap Fund")


@pytest.mark.parametrize("section,isin,name,want", [
    ("Equity & Equity related", "INE040A01034", "HDFC Bank", "equity"),
    ("Arbitrage", "INE002A01018", "Reliance", "other"),            # hedged leg
    ("(b) Reits", "INE041025011", "Embassy REIT", "other"),
    ("Certificate of Deposit", "INE476A16F78", "Canara Bank CD", "debt"),
    ("Commercial Paper", "INE733E14CH4", "NTPC CP", "debt"),
    ("Treasury Bill", "IN002026Y279", "182 Days Tbill", "debt"),
    ("Government Securities", "IN0020220037", "7.38% GOI 2027", "debt"),
    ("Mutual Fund Units", "INF879O01068", "PP Liquid Fund", "other"),
    ("Equity & Equity related Foreign Investments", "US02079K3059", "Alphabet", "equity"),
    ("Equity", "IN9002A01024", "Partly paid", "equity"),
    ("", None, "TREPS", "cash"),
    ("", None, "Net Receivables / (Payables)", "cash"),
])
def test_classify(section, isin, name, want):
    assert ap.classify(section, isin, name) == want


@pytest.mark.parametrize("text,want", [
    ("Monthly Portfolio Statement as on October 31, 2026", date(2026, 10, 31)),
    ("Portfolio as on 31-Oct-2026", date(2026, 10, 31)),
    ("Portfolio as on Oct 31,2026", date(2026, 10, 31)),
    ("as on 31st October 2026", date(2026, 10, 31)),
])
def test_parse_as_of(text, want):
    assert ap.parse_as_of(text) == want


def test_collapse_rows_cash_and_unique_names():
    rows = [ap.Row("TREPS", None, 2.0, "cash", None, 10.0), ap.Row("Net Receivables", None, -0.5, "cash"),
            ap.Row("91 Days T-Bill", "IN002026X248", 0.3, "debt"), ap.Row("91 Days T-Bill", "IN002026X180", 0.2, "debt"),
            ap.Row("HDFC Bank", "INE040A01034", 5.0, "equity"), ap.Row("HDFC Bank", "INE040A01034", 1.0, "equity")]
    out = {r.security_name: r for r in ap.collapse_rows(rows)}
    assert out[ap.CASH_NAME].weight_pct == 1.5 and out[ap.CASH_NAME].market_value_cr == 10.0
    assert out["91 Days T-Bill"].isin == "IN002026X248"
    assert out["91 Days T-Bill [IN002026X180]"].weight_pct == 0.2
    assert out["HDFC Bank"].weight_pct == 6.0
    assert len(out) == 4


def test_add_months():
    assert add_months(date(2026, 1, 1), -1) == date(2025, 12, 1)
    assert add_months(date(2026, 12, 1), -12) == date(2025, 12, 1)


# --------------------------------------------------------------------------- per-AMC workbooks

def test_ppfas_sheet():
    fp = only((F / "ppfas_ppfcf_sample.xlsx").read_bytes())
    assert fp.fund_name == "Parag Parikh Flexi Cap Fund"
    assert fp.as_of_date == date(2026, 10, 31)
    rows = by_name(fp)
    hdfc = rows["HDFC Bank Limited"]
    assert (hdfc.isin, hdfc.weight_pct, hdfc.asset_type, hdfc.sector) == ("INE040A01034", 7.49, "equity", "Banks")
    assert hdfc.market_value_cr == pytest.approx(10996.76, abs=0.01)       # lakhs → crore
    assert rows["Reliance Industries Limited"].asset_type == "other"       # arbitrage section
    assert rows["Embassy Office Parks REIT"].asset_type == "other"
    assert rows["Alphabet Inc A"].asset_type == "equity"
    assert rows["Alphabet Inc A"].sector == "Computer Software: Programming, Data Processing"   # '##' dropped
    assert rows["182 Days Tbill (MD 08/04/2027)"].asset_type == "debt"
    assert rows["Parag Parikh Liquid Fund- Direct Plan- Growth"].asset_type == "other"
    assert rows[ap.CASH_NAME].weight_pct == pytest.approx(3.02 + 0.24)     # TREPS + net receivables
    assert "Grasim Industries Limited" not in rows                          # '$0.00%' weight skipped
    assert not any("Future" in n for n in rows)                             # derivatives table ignored


def test_sbi_consolidated_workbook():
    ps = {p.fund_name: p for p in ap.parse_workbook((F / "sbi_all_sample.xlsx").read_bytes())}
    assert set(ps) == {"SBI Nifty Index Fund", "SBI Large and Midcap Fund"}   # Index sheet skipped
    snif = ps["SBI Nifty Index Fund"]
    rows = ap.collapse_rows(snif.rows)
    assert sum(r.weight_pct for r in rows) == pytest.approx(100.0, abs=0.01)
    eq = [r for r in rows if r.asset_type == "equity"]
    assert len(eq) == 50 and eq[0].security_name == "HDFC Bank Ltd." and eq[0].weight_pct == 9.95
    cash = [r for r in rows if r.asset_type == "cash"]
    assert len(cash) == 1 and cash[0].weight_pct == pytest.approx(0.37 + 0.01 - 0.33)


def test_sbi_want_filter():
    ps = ap.parse_workbook((F / "sbi_all_sample.xlsx").read_bytes(),
                           want=lambda n: ap.norm_fund_key(n) == ap.norm_fund_key("SBI NIFTY INDEX FUND"))
    assert [p.fund_name for p in ps] == ["SBI Nifty Index Fund"]


def test_hdfc_sheet():
    fp = only((F / "hdfc_flexi_sample.xlsx").read_bytes())
    assert fp.fund_name == "HDFC Flexi Cap Fund" and fp.as_of_date == date(2026, 10, 31)
    rows = by_name(fp)
    assert "HDFC Bank Ltd." in rows                       # sponsor marker '£' stripped
    assert rows["ICICI Bank Ltd."].weight_pct == 9.28     # already in percent
    assert rows["Nexus Select Trust REIT"].asset_type == "other"
    assert rows["7.38% GOI MAT 200627"].asset_type == "debt"
    assert rows[ap.CASH_NAME].weight_pct == pytest.approx(2.08 - 0.09)


def test_icici_zip_subtotal_headers():
    ps = {p.fund_name: p for p in ap.parse_workbook((F / "icici_monthly_sample.zip").read_bytes())}
    lc = by_name(ps["ICICI Prudential Large Cap Fund"])
    assert lc["ICICI Bank Ltd."].weight_pct == pytest.approx(9.3679, abs=1e-4)   # fraction → percent
    assert not any("Covered call" in n for n in lc)                             # ISIN-less derivative legs
    assert not any(n.startswith(("Equity & Equity", "Money Market", "Treasury Bills")) for n in lc)
    assert lc["91 Days Treasury Bills"].asset_type == "debt"
    assert "91 Days Treasury Bills [IN002026X180]" in lc                        # duplicate names kept apart
    assert lc[ap.CASH_NAME].weight_pct == pytest.approx(2.0786 + 0.15, abs=1e-3)  # TREPS + cash margin
    # 'Reverse Repo' row carries the subtotal of its ISIN-less legs: counted once, not twice.
    on = by_name(ps["ICICI Prudential Overnight Fund"])
    assert on[ap.CASH_NAME].weight_pct < 100


def test_icici_zip_want_filters_members():
    ps = ap.parse_workbook((F / "icici_monthly_sample.zip").read_bytes(), want=lambda n: "Large Cap" in n)
    assert [p.fund_name for p in ps] == ["ICICI Prudential Large Cap Fund"]


def test_axis_repo_legs():
    ps = {p.fund_name: p for p in ap.parse_workbook((F / "axis_consolidated_sample.xlsx").read_bytes())}
    lc = by_name(ps["Axis Large Cap Fund"])
    # Two 'Clearing Corporation of India Ltd' TREPS legs (no ISIN) + net receivables → one cash row.
    assert lc[ap.CASH_NAME].weight_pct == pytest.approx(3.85 + 1.35 + 0.12)
    assert lc[ap.CASH_NAME].asset_type == "cash"
    assert lc["Axis Money Market Fund - Direct Plan - Growth Option"].asset_type == "other"
    on = ap.collapse_rows(ps["Axis Overnight Fund"].rows)
    # Equal-weight repo legs (and legs that happen to add up to a later one) are not subtotal headers:
    # all 15 legs (sub-total 95.22) + net receivables 0.39; the fixture omits the fund's T-bills.
    assert sum(r.weight_pct for r in on) == pytest.approx(95.22 + 0.39, abs=0.05)   # legs are rounded


# --------------------------------------------------------------------------- discovery parsers

def test_ppfas_links():
    html = (F / "ppfas_portfolio_page.html").read_text()
    refs = ap.ppfas_links(html, date(2026, 10, 1))
    names = [r.name for r in refs]
    assert "PPFCF_PPFAS_Monthly_Portfolio_Report_October_31_2026.xlsx" in names
    assert all(n.endswith(".xlsx") and "October_31_2026" in n for n in names)     # combined .xls skipped
    assert refs[0].url.startswith("https://amc.ppfas.com/downloads/portfolio-disclosure/2026/")


def test_sbi_links():
    refs = ap.sbi_links((F / "sbi_portfolio_sheets.html").read_text())
    assert len(refs) == 1
    assert refs[0].name == "all-schemes-monthly-portfolio---as-on-31st-october-2026.xlsx"


def test_hdfc_files():
    refs = ap.hdfc_files(json.loads((F / "hdfc_monthfortportfolio.json").read_text()), date(2026, 10, 1))
    labels = {r.label for r in refs}
    assert {"HDFC Flexi Cap Fund", "HDFC Nifty 50 Index Fund"} <= labels
    assert all(r.url.startswith("https://files.hdfcfund.com/") for r in refs)


def test_icici_url_and_fiscal_year():
    assert ap.icici_url(date(2026, 10, 1)) == (
        "https://www.icicipruamc.com/blob/downloads/Files/Monthly%20Portfolio%20Disclosures/2026/Oct/"
        "Monthly-Portfolio-Disclosure-October-2026.zip")
    assert ap.fiscal_year_start(date(2026, 3, 1)) == 2025 and ap.fiscal_year_start(date(2026, 4, 1)) == 2026


def test_nippon_links():
    refs = ap.nippon_links((F / "nippon_disclosures_page.html").read_text(), date(2026, 10, 1))
    assert [r.name for r in refs] == ["NIMF-MONTHLY-PORTFOLIO-31-Oct-26.xls"]           # not the fortnightly one
    assert refs[0].url == ("https://mf.nipponindiaim.com/InvestorServices/FactsheetsDocuments/"
                           "NIMF-MONTHLY-PORTFOLIO-31-Oct-26.xls")
    assert [r.name for r in ap.nippon_links((F / "nippon_disclosures_page.html").read_text(), date(2026, 7, 1))] == [
        "NIMF-MONTHLY-PORTFOLIO-31-July-26.xls"]                                          # full month name
    assert ap.nippon_links((F / "nippon_disclosures_page.html").read_text(), date(2026, 11, 1)) == []


def test_invesco_files():
    refs = ap.invesco_files(json.loads((F / "invesco_documents.json").read_text()))
    labels = [r.label for r in refs]
    # PDFs and the 'Sample File' skipped; the newer of two 'Pan European' uploads kept; GUID tail dropped.
    assert labels == ["Invesco India Midcap", "Invesco India GOLD ETF", "Invesco India Pan European",
                      "Invesco India multi asset allocation"]
    assert ap.norm_fund_key(labels[0]) == ap.norm_fund_key("Invesco India Mid Cap Fund")
    assert refs[2].url.endswith("pan-european81e39532-cdb2-4f16-88a5-172e7f7b6e18.xlsx?sfvrsn=65ed10cd_1")
    assert refs[0].name == "midcap63fcd698-12e8-4f41-b65f-5b103ba1a5b8.xlsx"


def test_tata_links():
    refs = ap.tata_links((F / "tata_portfolio_page.html").read_text(), date(2026, 10, 1))
    assert len(refs) == 1
    assert refs[0].url == ("https://www.tatamutualfund.com/system/files/2026-11/"
                           "Monthly%20Portfolio%20as%20on%2031st%20October%202026....xlsx")
    assert refs[0].name == "Monthly_Portfolio_as_on_31st_October_2026....xlsx"
    assert ap.tata_links((F / "tata_portfolio_page.html").read_text(), date(2026, 9, 1))[0].url.endswith(
        "September%202026%20%281%29.xlsx")
    assert ap.tata_links((F / "tata_portfolio_page.html").read_text(), date(2026, 11, 1)) == []


def test_bandhan_and_axis_need_file_override():
    assert ap.ADAPTERS["bandhan"].discover(None, date(2026, 10, 1)) == []
    assert ap.BY_AMC["Bandhan Mutual Fund"].key == "bandhan"


# --------------------------------------------------------------------------- synthetic layouts (new AMCs)

def _xlsx(sheets: dict[str, list[list]]) -> bytes:
    wb = openpyxl.Workbook()
    wb.remove(wb.active)
    for title, rows in sheets.items():
        ws = wb.create_sheet(title)
        for r in rows:
            ws.append(r)
    buf = io.BytesIO()
    wb.save(buf)
    return buf.getvalue()


_TATA_HDR = ["NAME OF THE INSTRUMENT", "YIELD ( IN % )", "INDUSTRY", "ISIN CODE", "QUANTITY", "MKT VAL(Rs. Lacs)", "% to NAV"]


def test_tata_layout_repeated_header_totals_and_irs():
    rows = [
        ["Index", "TATA FLOATING INTEREST RATES FUND"],
        ["TATA FLOATING INTEREST RATES FUND"],
        ["(An open ended debt scheme (floating rate) ...)"],
        ["Scheme merged w.e.f.", datetime(2024, 4, 26)],             # an unrelated date above the "as on" row
        ["Portfolio as on 31-10-26"],
        _TATA_HDR,
        ["EQUITY & EQUITY RELATED"],
        ["Nil", "Nil", "Nil", "Nil", "Nil", "Nil", "Nil"],
        ["EQUITY & EQUITY RELATED TOTAL", None, None, None, None, 0, 0],
        _TATA_HDR[:2] + ["RATINGS"] + _TATA_HDR[3:],                 # Tata repeats the header for the debt half
        ["DEBT INSTRUMENTS"],
        ["(I) GOVERNMENT SECURITIES"],
        ["GOI - 7.10% (08/04/2034)", 6.4, "SOVEREIGN", "IN0020240019", 2000000, 2050.5, 60.5],
        ["GOVERNMENT SECURITIES TOTAL", None, None, None, None, 2050.5, 60.5],
        ["(II) NON-CONVERTIBLE DEBENTURES/BONDS"],
        ["07.50 % NABARD - 30/11/2027", 7.1, "CRISIL-AAA", "INE261F08DX0", 1000, 1000, 30],
        ["NON-CONVERTIBLE DEBENTURES/BONDS TOTAL", None, None, None, None, 1000, 30],
        ["IRS "],
        ["IRS - SW202404280000027", 6.065, "", "IRSSWAP07877", 3000000, 2998.98, 25.46],   # notional, not a holding
        ["IRS TOTAL", None, None, None, None, 2998.98, 25.46],
        ["I) REPO", None, None, None, None, 300, 7.5],
        ["PORTFOLIO TOTAL", None, None, None, None, 3350.5, 98],
        ["CASH / NET CURRENT ASSETS", None, None, None, None, 68, 2],
        ["NET ASSETS", None, None, None, None, 3418.5, 100],
        ["NAME OF THE INSTRUMENT", "Long/Short", "% to NAV"],      # margins / hedges table after NET ASSETS
        ["GOI FUTURE", "Short", -5],
    ]
    fp = only(_xlsx({"Index": [["Index"]], "TFRF": rows}))
    assert fp.fund_name == "TATA FLOATING INTEREST RATES FUND"
    assert fp.as_of_date == date(2026, 10, 31)                       # dd-mm-yy, and the 'as on' row wins
    got = by_name(fp)
    assert set(got) == {"GOI - 7.10% (08/04/2034)", "07.50 % NABARD - 30/11/2027", ap.CASH_NAME}
    assert got["GOI - 7.10% (08/04/2034)"].market_value_cr == pytest.approx(20.505)       # 'MKT VAL' column
    assert got[ap.CASH_NAME].weight_pct == pytest.approx(9.5)        # repo + net current assets, no '... TOTAL'
    assert sum(r.weight_pct for r in got.values()) == pytest.approx(100)


def test_gold_etf_bullion_line_without_isin_tata():
    rows = [
        ["Index", "TATA GOLD EXCHANGE TRADED FUND"],
        ["Portfolio as on 31-10-26"],
        _TATA_HDR,
        ["EQUITY & EQUITY RELATED"],
        ["A) LISTED/AWAITING LISTING ON STOCK EXCHANGES"],
        ["GOLD PHYSICAL -  -PURITY  995", "NA", "Precious Metals", None, 4122, 576379.26, 97.33],
        ["EQUITY & EQUITY RELATED TOTAL", None, None, None, None, 576379.26, 97.33],
        ["PORTFOLIO TOTAL", None, None, None, None, 576379.26, 97.33],
        ["CASH / NET CURRENT ASSET", None, None, None, None, 15796.03, 2.67],
        ["NET ASSETS", None, None, None, None, 592175.29, 100],
    ]
    rows_ = by_name(only(_xlsx({"TGLDETF": rows})))
    gold = rows_["GOLD PHYSICAL - -PURITY 995"]
    assert (gold.isin, gold.asset_type, gold.weight_pct) == (None, "other", 97.33)
    assert rows_[ap.CASH_NAME].weight_pct == 2.67


def test_gold_etf_without_isin_column_invesco():
    gold = [
        ["RGOLDETF", "INVESCO MUTUAL FUND"],
        ["Monthly Portfolio Statement as on October 31, 2026"],
        ["Invesco India Gold Exchange Traded Fund\n(An open ended scheme replicating/tracking price of Gold)(Script Code:NSE"],
        [],
        [None, "Name of the Instrument", "Quantity(in Kgs)", "Market/Fair Value (Rs. in Lakhs)", "% to Net Assets", "YTM"],
        [None, "Gold"],
        ["GOLD100", "GOLD .995 1KG BAR - Mumbai", 511, 71453.13, 98.19, 0],
        [None, "Sub Total", 71453.13, 98.19],
        [None, "TREPS / Reverse Repo"],
        ["TRP_021126", "Triparty Repo", None, 53.79, 0.07, 0.057],
        [None, "Net Receivables / (Payables)", None, 1263.61, 1.74],
        [None, "GRAND TOTAL", None, 72770.53, 100],
    ]
    summary = [["Scheme Name: Invesco India Gold Exchange Traded Fund"], [],
               ["Issuer Name", "% to Net Assets", "Sectors", "% Exposure"], ["Gold", 0.9819, "Others", 0.9826]]
    fp = only(_xlsx({"GOLD ETF": gold, "RGOLDETF": summary}))         # the issuer summary is not a portfolio
    assert fp.fund_name == "Invesco India Gold Exchange Traded Fund"
    got = by_name(fp)
    assert got["GOLD .995 1KG BAR - Mumbai"].asset_type == "other"
    assert got["GOLD .995 1KG BAR - Mumbai"].weight_pct == 98.19
    assert got[ap.CASH_NAME].weight_pct == pytest.approx(1.81)


def test_bullion_names():
    assert ap.is_bullion_name("GOLD .995 1KG BAR - Mumbai") and ap.is_bullion_name("SILVER (30 KG) COMMODITY")
    assert not ap.is_bullion_name("Gold Futures Dec 2026") and not ap.is_bullion_name("Nippon India ETF Gold BeES")
    assert not ap.is_bullion_name("Goldman Sachs")


def test_nippon_nested_paren_fund_name():
    rows = [
        ["RLMF005", ("Nippon India Short Term Fund (An open ended short term debt scheme investing in instruments "
                     "such that the Macaulay duration of the portfolio is between 1 to 3 years. Relatively High "
                     "interest rate risk and moderate Credit Risk.)"), "Index"],
        ["Monthly Portfolio Statement as on October 31,2026"],
        [],
        ["ISIN", "Name of the Instrument", "Industry / Rating", "Quantity", "Market/Fair Value\n( Rs. in Lacs)", "% to NAV"],
        ["Debt Instruments"],
        ["INE261F08DX0", "NABARD", "CRISIL AAA", 100, 1000, 99.0],
        [None, "Triparty Repo", None, None, 10, 1.0],
        [None, "Grand Total", None, None, 1010, 100],
    ]
    fp = only(_xlsx({"ST": rows}))
    assert fp.fund_name == "Nippon India Short Term Fund"
    assert ap.norm_fund_key("Nippon India Silver ETF (investing in physical silver (and/or ETCDs) in Silver)") == \
        ap.norm_fund_key("Nippon India Silver ETF")


# --------------------------------------------------------------------------- mapping to mf_scheme

def test_map_funds_all_plans_and_renames():
    schemes = [(120586, "ICICI Prudential Large Cap Fund (erstwhile Bluechip Fund)"),
               (108466, "ICICI Prudential Large Cap Fund (erstwhile Bluechip Fund)"),
               (999, "ICICI Prudential Large & Mid Cap Fund")]
    fps = [ap.FundPortfolio("ICICI Prudential Large Cap Fund", None), ap.FundPortfolio("ICICI Prudential Bluechip Fund", None)]
    m = map_funds(fps, schemes)
    assert m["ICICI Prudential Large Cap Fund"] == [108466, 120586]
    assert m["ICICI Prudential Bluechip Fund"] == [108466, 120586]     # alias table
