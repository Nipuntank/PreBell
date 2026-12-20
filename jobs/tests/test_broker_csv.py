import pytest

from prebelljobs.importers.broker_csv import (
    broker_to_preview,
    norm_header,
    parse_broker_file,
    parse_broker_statement,
)
from prebelljobs.importers.util import ImportUserError


def by_key(rows):
    return {(r["isin"] or r["symbol"]): r for r in rows}


def test_norm_header():
    assert norm_header("Qty.") == "qty"
    assert norm_header("Avg. cost") == "avg cost"
    assert norm_header("Avg Price (₹)") == "avg price"
    assert norm_header("Quantity Pledged (Margin)") == "quantity pledged margin"
    assert norm_header("  Cur. val ") == "cur val"


def test_zerodha_kite(fixtures):
    p = parse_broker_statement(fixtures / "zerodha_kite_holdings.csv", "zerodha")
    rows = by_key(p["rows"])
    assert set(rows) == {"INFY", "TCS", "NIFTYBEES"}  # blank + Total rows skipped
    assert p["statementDate"] is None
    infy = rows["INFY"]
    # merged duplicate symbol rows: 10 @ 1450.50 + 5 @ 1480 -> qty-weighted average
    assert infy["qty"] == "15"
    assert infy["avgCost"] == "1460.3333"
    assert infy["isin"] is None and infy["assetType"] == "equity"
    assert infy["value"] == "22501.5"
    assert rows["TCS"]["price"] == "3900.5"
    assert [r["rowId"] for r in p["rows"]] == ["r1", "r2", "r3"]
    assert all(r["accountKey"] == "zerodha:main" and r["txns"] == [] and r["txnsComplete"] is False
               for r in p["rows"])


def test_zerodha_console_xlsx(fixtures):
    p = parse_broker_statement(fixtures / "zerodha_console_holdings.xlsx", "zerodha")
    assert p["statementDate"] == "2026-11-30"
    rows = by_key(p["rows"])
    # Quantity Available + Pledged (Margin) + Pledged (Loan)
    assert rows["INE002A01018"]["qty"] == "25"
    assert rows["INE002A01018"]["symbol"] == "RELIANCE"
    assert rows["INE002A01018"]["avgCost"] == "2400.5"
    assert rows["INE154A01025"]["qty"] == "10"  # only pledged (loan)
    # ETF with an INF ISIN traded on the exchange stays equity
    assert rows["INF204KB14I2"]["assetType"] == "equity"
    mf = rows["INF879O01027"]
    assert mf["assetType"] == "mf"
    assert mf["symbol"] is None
    assert mf["name"].startswith("PARAG PARIKH")
    assert mf["qty"] == "19.245"


def test_groww_xlsx(fixtures):
    p = parse_broker_statement(fixtures / "groww_holdings.xlsx", "groww")
    assert p["statementDate"] == "2026-11-30"
    rows = by_key(p["rows"])
    assert set(rows) == {"INE009A01021", "INE040A01034", "INE154A01025"}
    hdfc = rows["INE040A01034"]
    assert hdfc["qty"] == "1200"
    assert hdfc["avgCost"] == "1520.5"
    assert hdfc["costTotal"] == "1824600"  # "₹18,24,600.00"
    assert hdfc["name"] == "HDFC Bank Ltd"
    assert hdfc["symbol"] is None


def test_upstox_csv(fixtures):
    p = parse_broker_statement(fixtures / "upstox_holdings.csv", "upstox")
    assert p["statementDate"] == "2026-11-30"
    rows = by_key(p["rows"])
    assert set(rows) == {"INE009A01021", "INE002A01018"}  # qty 0 row skipped
    assert rows["INE009A01021"]["avgCost"] == "1410.25"  # "₹1,410.25"
    assert rows["INE002A01018"]["qty"] == "1000"
    assert rows["INE002A01018"]["value"] == "2500000"  # "25,00,000.00"


def test_angel_csv(fixtures):
    rows = by_key(parse_broker_file(fixtures / "angel_holdings.csv", "angel"))
    assert set(rows) == {"INE154A01025", "INE040A01034"}  # "-" qty row skipped
    assert rows["INE154A01025"]["qty"] == "1500"
    hdfc = rows["INE040A01034"]  # two rows merged on ISIN
    assert hdfc["qty"] == "40"
    assert hdfc["avgCost"] == "1535.3125"
    assert hdfc["symbol"] == "HDFCBANK-EQ"


def test_single_sheet_sections(tmp_path):
    f = tmp_path / "console.csv"
    f.write_text(
        "Client ID,ZZ9999\n"
        "Holdings Statement as on 28 Nov 2026\n\n"
        "Equity\n"
        "Symbol,ISIN,Quantity Available,Average Price,Previous Closing Price\n"
        "INFY,INE009A01021,4,1400,1500\n\n"
        "Mutual Funds\n"
        "Symbol,ISIN,Quantity Available,Average Price,Previous Closing Price\n"
        "MIRAE ASSET LARGE CAP FUND - DIRECT PLAN,INF769K01AX2,10.5,90,100\n"
        "NIFTYBEES,INF204KB14I2,3,250,280\n"
    )
    p = parse_broker_statement(f, "zerodha")
    rows = by_key(p["rows"])
    assert p["statementDate"] == "2026-11-28"
    assert rows["INE009A01021"]["assetType"] == "equity"
    assert rows["INF769K01AX2"]["assetType"] == "mf"
    assert rows["INF769K01AX2"]["qty"] == "10.5"


def test_semicolon_and_html_xls(tmp_path):
    f = tmp_path / "h.xls"
    f.write_text("<html><table><tr><th>Scrip</th><th>ISIN Code</th><th>Net Qty</th><th>Avg. Rate</th></tr>"
                 "<tr><td>TCS</td><td>INE467B01029</td><td>2</td><td>3,100.00</td></tr></table></html>")
    rows = parse_broker_file(f, "angel")
    assert rows[0]["isin"] == "INE467B01029" and rows[0]["qty"] == "2" and rows[0]["avgCost"] == "3100"
    g = tmp_path / "h.csv"
    g.write_text("Stock;ISIN;Qty;Avg Price\nITC Ltd;INE154A01025;5;400\n")
    assert parse_broker_file(g, "upstox")[0]["qty"] == "5"


def test_no_header(tmp_path):
    f = tmp_path / "bad.csv"
    f.write_text("foo,bar\n1,2\n")
    with pytest.raises(ImportUserError, match="holdings header row"):
        parse_broker_file(f, "zerodha")


def test_broker_preview(fixtures):
    parsed = parse_broker_statement(fixtures / "groww_holdings.xlsx", "groww")
    p = broker_to_preview(parsed, "groww", None)
    assert p["source"] == "csv_groww" and p["fileType"] == "CSV" and p["version"] == 1
    assert p["accounts"] == [{"key": "groww:main", "kind": "demat", "provider": "groww", "label": "Groww",
                              "externalRefMasked": None}]
    assert broker_to_preview(parsed, "angel", " My Angel ")["accounts"][0]["label"] == "My Angel"
    assert broker_to_preview(parsed, "angel", "")["accounts"][0]["label"] == "Angel One"
