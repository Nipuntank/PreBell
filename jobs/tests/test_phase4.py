"""Phase 4 tests: NSE corporate actions / board meetings / shareholding parsers, impact accuracy rules."""
import json
from datetime import date, datetime
from decimal import Decimal
from pathlib import Path

from prebelljobs.analytics.impact_check import direction_correct, reaction_day
from prebelljobs.common.config import IST
from prebelljobs.pipelines.corporate_actions import (
    norm_name,
    parse_actions,
    parse_board_meetings,
    parse_pledge,
    parse_shareholding_master,
    parse_subject,
)

FX = Path(__file__).parent / "fixtures"


def fx(name: str):
    return json.loads((FX / name).read_text())


def test_subject_ratio_convention():
    # Phase 2 convention "old : new"
    assert parse_subject("Face Value Split (Sub-Division) - From Rs 10/- Per Share To Rs 2/- Per Share") == [
        ("split", Decimal(1), Decimal(5), None)]
    assert parse_subject("Face Value Split (Sub-Division) - From Rs 10/- Per Share To Re 1/- Per Share") == [
        ("split", Decimal(1), Decimal(10), None)]
    assert parse_subject("Face Value Split (Sub-Division) - From Rs 5/- Per Share To Rs 2/- Per Share") == [
        ("split", Decimal(2), Decimal(5), None)]
    assert parse_subject("Bonus 1:2") == [("bonus", Decimal(2), Decimal(1), None)]   # 1 new for every 2 held
    assert parse_subject("Bonus 3:2") == [("bonus", Decimal(2), Decimal(3), None)]
    assert parse_subject("Rights 5:12 @ Premium Rs 855/-") == [("rights", Decimal(12), Decimal(5), Decimal(855))]
    assert parse_subject("Interim Dividend - Rs 2 Per Share")[0][3] == Decimal(2)
    assert parse_subject("Interim Dividend - Rs 2 Per Share / Special Dividend - Rs 3.50 Per Share")[0][3] == Decimal("5.50")
    assert parse_subject("Dividend - Re 0.50 Per Share")[0][3] == Decimal("0.50")
    assert parse_subject("Distribution - Rs 1.625 Per Unit Consists Of Rs 1.475 Per Unit As Interest & Re 0.15 Per Unit")[0] == (
        "dividend", None, None, Decimal("1.625"))
    assert parse_subject("Buy Back")[0][0] == "buyback"
    assert parse_subject("Interest Payment") == []


def test_parse_actions_fixture():
    acts = parse_actions(fx("nse_corporate_actions.json"))
    kinds = {a.kind for a in acts}
    assert {"dividend", "split", "bonus", "rights", "buyback"} <= kinds
    techm = next(a for a in acts if a.symbol == "TECHM" and a.kind == "bonus")
    assert (techm.ratio_from, techm.ratio_to, techm.ex_date) == (Decimal(1), Decimal(1), date(2026, 11, 30))
    interarch = next(a for a in acts if a.symbol == "INTERARCH" and a.kind == "split")
    assert (interarch.ratio_from, interarch.ratio_to) == (Decimal(1), Decimal(5))
    assert all(a.amount is not None for a in acts if a.kind == "dividend")
    assert len({(a.symbol, a.kind, a.ex_date) for a in acts}) == len(acts)  # unique key holds


def test_board_meetings_fixture():
    bms = parse_board_meetings(fx("nse_board_meetings.json"))
    assert bms and all(b.meeting_date and b.symbol for b in bms)
    assert bms[0].announced_at.tzinfo is not None


def test_shareholding_and_pledge_fixture():
    hs = parse_shareholding_master(fx("nse_shareholding_master.json"))
    assert hs and hs[0].quarter_end == date(2026, 9, 30)
    assert all(h.promoter_pct is None or Decimal(0) <= h.promoter_pct <= Decimal(100) for h in hs)
    ps = parse_pledge(fx("nse_pledge.json"))
    assert ps and ps[0].name and ps[0].quarter_end.year >= 2015
    assert norm_name("HEG Limited") == norm_name("HEG Ltd.") == "heg"


def test_reaction_day_and_scoring():
    days = [date(2026, 11, 27), date(2026, 11, 30), date(2026, 12, 1), date(2026, 12, 2)]
    during = datetime(2026, 11, 30, 11, 0, tzinfo=IST)
    after = datetime(2026, 11, 30, 18, 30, tzinfo=IST)
    weekend = datetime(2026, 11, 28, 10, 0, tzinfo=IST)
    premarket = datetime(2026, 12, 1, 8, 0, tzinfo=IST)
    assert reaction_day(during, days) == date(2026, 11, 30)
    assert reaction_day(after, days) == date(2026, 12, 1)
    assert reaction_day(weekend, days) == date(2026, 11, 30)
    assert reaction_day(premarket, days) == date(2026, 12, 1)
    assert reaction_day(datetime(2026, 12, 2, 16, 0, tzinfo=IST), days) is None  # not traded yet
    assert direction_correct("positive", Decimal("0.004")) is True
    assert direction_correct("negative", Decimal("0.004")) is False
    assert direction_correct("neutral", Decimal("-0.006")) is True
    assert direction_correct("neutral", Decimal("0.02")) is False
    assert direction_correct("mixed", Decimal("0.02")) is None
