from prebelljobs.importers.mapping import FakeLookup, map_rows, symbol_candidates

LOOKUP = FakeLookup(
    instruments=[(1, "INE009A01021", "INFY"), (2, "INE467B01029", "TCS"), (3, "INF204KB14I2", "NIFTYBEES"),
                 (4, "INE040A01034", "HDFCBANK")],
    schemes=[(122639, "INF879O01027", None), (118834, "INF769K01AX2", "INF769K01AY0"),
             (119063, "INF179K01WA6", None)],
)


def row(asset, isin=None, symbol=None, code=None):
    return {"assetType": asset, "isin": isin, "symbol": symbol, "schemeCode": code, "instrumentId": None}


def test_symbol_candidates():
    assert symbol_candidates("hdfcbank-eq") == ["HDFCBANK-EQ", "HDFCBANK"]
    assert symbol_candidates("IDEA-BE") == ["IDEA-BE", "IDEA"]
    assert symbol_candidates("BAJAJ-AUTO") == ["BAJAJ-AUTO"]
    assert symbol_candidates(None) == []


def test_map_rows():
    rows = map_rows([
        row("equity", isin="INE009A01021"),                 # by isin
        row("equity", symbol="TCS"),                        # symbol fallback
        row("equity", isin="INE999X01010", symbol="HDFCBANK-EQ"),  # unknown isin, symbol with suffix
        row("mf", isin="INF879O01027", code=122639),        # by amfi
        row("mf", isin="INF769K01AY0", code=999999),        # amfi unknown -> reinvest isin
        row("mf", isin="INF204KB14I2"),                     # an ETF in an MF row -> instrument
        row("equity", isin="INF179K01WA6"),                 # fund in an equity row -> scheme
        row("equity", isin="INE000Z01010", symbol="NOPE"),  # unmatched
        row("mf", isin="INF000000001", code=1),             # unmatched
    ], LOOKUP)
    got = [(r["assetType"], r["instrumentId"], r["schemeCode"]) for r in rows]
    assert got == [
        ("equity", 1, None), ("equity", 2, None), ("equity", 4, None),
        ("mf", None, 122639), ("mf", None, 118834), ("equity", 3, None), ("mf", None, 119063),
        ("equity", None, None), ("mf", None, None),
    ]
