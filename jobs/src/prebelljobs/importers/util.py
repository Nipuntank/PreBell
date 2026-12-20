"""Shared helpers for the import parsers (pure, no DB)."""
import math
import re
from datetime import date, datetime
from decimal import Decimal, InvalidOperation

PREVIEW_VERSION = 1

BROKER_NAMES = {
    "zerodha": "Zerodha",
    "groww": "Groww",
    "upstox": "Upstox",
    "angel": "Angel One",
}


class ImportUserError(Exception):
    """An error whose message is safe to show the user (no PII, no password, no traceback)."""


def dec(value) -> Decimal | None:
    """Parse a number that may be Indian-formatted ("₹1,23,456.78"), blank or "-"; None if not a number."""
    if value is None:
        return None
    if isinstance(value, Decimal):
        return value
    if isinstance(value, bool):
        return None
    if isinstance(value, (int, float)):
        if isinstance(value, float) and math.isnan(value):
            return None
        return Decimal(str(value))
    s = str(value).strip()
    if not s:
        return None
    neg = False
    if s.startswith("(") and s.endswith(")"):
        neg, s = True, s[1:-1]
    s = re.sub(r"(?i)^(rs\.?|inr)\s*", "", s)
    s = s.replace("₹", "").replace(",", "").replace(" ", "").replace(" ", "").replace("_", "")
    if s in {"", "-", "--", "—", "–", "na", "NA", "N/A", "nan", "None"}:
        return None
    try:
        d = Decimal(s)
    except InvalidOperation:
        return None
    if not d.is_finite():
        return None
    return -d if neg else d


def dstr(d: Decimal | None, places: int | None = None) -> str | None:
    """Decimal -> plain string without exponent or trailing zeros ("10", "1450.5")."""
    if d is None:
        return None
    if places is not None:
        d = d.quantize(Decimal(1).scaleb(-places))
    if d == 0:
        return "0"
    s = format(d.normalize(), "f")
    return s


_MONTHS = {m: i for i, m in enumerate(
    ["jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"], start=1)}

_DATE_PATTERNS = [
    # 2026-11-30 (also "2026-11-30 00:00:00" from Excel)
    (re.compile(r"(?<!\d)(\d{4})-(\d{1,2})-(\d{1,2})(?!\d)"), "ymd"),
    # 30-11-2026, 30/11/2026, 30.11.2026
    (re.compile(r"(?<!\d)(\d{1,2})[-/.](\d{1,2})[-/.](\d{4})(?!\d)"), "dmy"),
    # 30 Nov 2026, 30-Nov-2026, 30-NOV-2026, 30 November, 2026
    (re.compile(r"(?<!\d)(\d{1,2})(?:st|nd|rd|th)?[\s\-/]*([A-Za-z]{3,9})[\s\-/,]*(\d{4})(?!\d)"), "dmony"),
    # Nov 30, 2026
    (re.compile(r"\b([A-Za-z]{3,9})\s+(\d{1,2})(?:st|nd|rd|th)?,?\s+(\d{4})(?!\d)"), "mondy"),
]


def find_date(text: str) -> date | None:
    """First date found in text, in any of the common Indian statement formats."""
    if not text:
        return None
    best: tuple[int, date] | None = None
    for rx, kind in _DATE_PATTERNS:
        for m in rx.finditer(text):
            try:
                if kind == "ymd":
                    d = date(int(m[1]), int(m[2]), int(m[3]))
                elif kind == "dmy":
                    d = date(int(m[3]), int(m[2]), int(m[1]))
                elif kind == "dmony":
                    mon = _MONTHS.get(m[2][:3].lower())
                    if not mon:
                        continue
                    d = date(int(m[3]), mon, int(m[1]))
                else:
                    mon = _MONTHS.get(m[1][:3].lower())
                    if not mon:
                        continue
                    d = date(int(m[3]), mon, int(m[2]))
            except ValueError:
                continue
            if best is None or m.start() < best[0]:
                best = (m.start(), d)
            break
    return best[1] if best else None


def parse_date(value) -> date | None:
    if value is None:
        return None
    if isinstance(value, datetime):
        return value.date()
    if isinstance(value, date):
        return value
    return find_date(str(value))


def iso(d: date | None) -> str | None:
    return d.isoformat() if d else None


def last4(ref: str | None) -> str:
    """Last 4 alphanumerics of an account reference (folio / DP+client id)."""
    s = re.sub(r"[^0-9A-Za-z]", "", ref or "")
    return s[-4:].upper() if s else "0000"


def mask(ref: str | None) -> str:
    return "XXXX" + last4(ref)


def asset_type_for_isin(isin: str | None) -> str:
    return "mf" if (isin or "").upper().startswith("INF") else "equity"
