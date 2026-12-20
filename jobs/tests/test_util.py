from datetime import date
from decimal import Decimal

import pytest

from prebelljobs.importers.util import dec, dstr, find_date, last4, mask


@pytest.mark.parametrize("raw, expected", [
    ("1,23,456.78", Decimal("123456.78")),
    ("₹1,23,456.78", Decimal("123456.78")),
    ("Rs. 1,000", Decimal(1000)),
    ("INR 12.5", Decimal("12.5")),
    ("(1,200.50)", Decimal("-1200.50")),
    ("-12.5", Decimal("-12.5")),
    (" 10 ", Decimal(10)),
    (10, Decimal(10)),
    (12.25, Decimal("12.25")),
    ("", None), ("-", None), ("--", None), ("N/A", None), (None, None), ("abc", None),
    (float("nan"), None),
])
def test_dec(raw, expected):
    assert dec(raw) == expected


def test_dstr():
    assert dstr(Decimal("1450.5000")) == "1450.5"
    assert dstr(Decimal("1E+3")) == "1000"
    assert dstr(Decimal("0.000")) == "0"
    assert dstr(Decimal("38.971201"), 4) == "38.9712"
    assert dstr(None) is None


@pytest.mark.parametrize("text, expected", [
    ("Holdings as on 30-11-2026", date(2026, 11, 30)),
    ("as on 30/11/2026", date(2026, 11, 30)),
    ("as on 30 Nov 2026", date(2026, 11, 30)),
    ("as on 30-NOV-2026", date(2026, 11, 30)),
    ("as of November 30, 2026", date(2026, 11, 30)),
    ("2026-11-30 00:00:00", date(2026, 11, 30)),
    ("no date here", None),
])
def test_find_date(text, expected):
    assert find_date(text) == expected


def test_mask():
    assert last4("1234567890 / 12") == "9012"
    assert mask("IN300123" + "10234567") == "XXXX4567"
    assert last4("") == "0000"
