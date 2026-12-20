"""Phase 6: AMFI TER workbook parser + scheme matching (Direct vs Regular)."""
from datetime import date
from pathlib import Path

from prebelljobs.adapters.amfi_ter import TER_URL, parse_ter_xlsx
from prebelljobs.analytics.ter import match_ter

F = Path(__file__).parent / "fixtures" / "phase6"


def test_parse_ter_latest_row_per_scheme():
    rows = {r.scheme_name: r for r in parse_ter_xlsx((F / "amfi_ter_sample.xlsx").read_bytes())}
    assert set(rows) == {"Parag Parikh Flexi Cap Fund", "HDFC Nifty 50 Index Fund", "SBI NIFTY INDEX FUND"}
    pp = rows["Parag Parikh Flexi Cap Fund"]
    assert pp.ter_date == date(2026, 11, 29)          # last day present wins over the 1st
    assert (pp.regular_ter, pp.direct_ter) == (1.29, 0.68)
    assert pp.amc_prefix == "PPFA"
    assert rows["SBI NIFTY INDEX FUND"].direct_ter == 0.23


def test_match_ter_direct_vs_regular():
    ter = parse_ter_xlsx((F / "amfi_ter_sample.xlsx").read_bytes())
    schemes = [
        (122639, "Parag Parikh Flexi Cap Fund", "PPFAS Mutual Fund", "direct"),
        (122640, "Parag Parikh Flexi Cap Fund", "PPFAS Mutual Fund", "regular"),
        (119063, "HDFC Nifty 50 Index Fund", "HDFC Mutual Fund", "direct"),
        (101525, "HDFC Nifty 50 Index Fund", "HDFC Mutual Fund", "regular"),
        (119827, "SBI Nifty Index Fund", "SBI Mutual Fund", "direct"),      # case differs → normalised match
        (1, "Some Other Fund", "X Mutual Fund", "direct"),
    ]
    vals, stats = match_ter(ter, schemes)
    assert vals == {122639: 0.68, 122640: 1.29, 119063: 0.29, 101525: 0.44, 119827: 0.23}
    assert stats["ter_rows_matched"] == 3


def test_match_ter_disambiguates_by_nsdl_prefix():
    ter = parse_ter_xlsx((F / "amfi_ter_sample.xlsx").read_bytes())
    schemes = [
        (122639, "Parag Parikh Flexi Cap Fund", "PPFAS Mutual Fund", "direct"),
        (5, "Parag Parikh Flexi Cap Fund", "Some Other Mutual Fund", "direct"),    # same name, other AMC
        (119063, "HDFC Nifty 50 Index Fund", "HDFC Mutual Fund", "direct"),
    ]
    # The PPFA prefix can't be learnt from an ambiguous name, so that row is skipped rather than guessed.
    vals, stats = match_ter(ter, schemes)
    assert 5 not in vals and 122639 not in vals
    assert vals[119063] == 0.29 and stats["ter_rows_ambiguous"] == 1


def test_ter_url():
    assert TER_URL.format(month=date(2026, 11, 1)).endswith("Month=11-2026&strCat=-1&strType=-1&excel=true")
