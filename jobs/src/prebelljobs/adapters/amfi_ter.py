"""AMFI 'TER of MF Schemes' (amfiindia.com/ter-of-mf-schemes) → per-scheme Regular and Direct TER.

The page is backed by /api/populate-te-rdata-revised; with excel=true it returns one workbook with a row
per scheme *per day* of the month (TER can change mid-month). There is no AMFI scheme code in it — only
the NSDL scheme code (e.g. 'HDFC/O/E/FCF/94/12/0002') and the scheme name, which matches mf_scheme.name.
"""
from __future__ import annotations

import io
from dataclasses import dataclass
from datetime import date, datetime

import openpyxl

TER_URL = ("https://www.amfiindia.com/api/populate-te-rdata-revised"
           "?MF_ID=All&Month={month:%m-%Y}&strCat=-1&strType=-1&excel=true")


@dataclass
class TerRow:
    nsdl_code: str
    scheme_name: str
    category: str | None
    ter_date: date
    regular_ter: float | None     # Regular Plan - Total TER (%)
    direct_ter: float | None      # Direct Plan - Total TER (%)

    @property
    def amc_prefix(self) -> str:
        return self.nsdl_code.split("/", 1)[0]


def _f(v) -> float | None:
    if v is None or v == "":
        return None
    try:
        return round(float(v), 4)
    except (TypeError, ValueError):
        return None


def _d(v) -> date | None:
    if isinstance(v, datetime):
        return v.date()
    if isinstance(v, date):
        return v
    if isinstance(v, str):
        for fmt in ("%Y-%m-%d", "%d-%m-%Y", "%d-%b-%Y", "%d/%m/%Y"):
            try:
                return datetime.strptime(v[:11].strip(), fmt).date()
            except ValueError:
                continue
    return None


def parse_ter_xlsx(data: bytes) -> list[TerRow]:
    """Workbook → the latest-dated row per scheme (by NSDL code + name)."""
    wb = openpyxl.load_workbook(io.BytesIO(data), read_only=True, data_only=True)
    try:
        rows = list(wb.worksheets[0].iter_rows(values_only=True))
    finally:
        wb.close()
    hdr_i, cols = None, {}
    for i, r in enumerate(rows[:10]):
        cells = [str(c or "").strip().lower() for c in r]
        if "scheme name" in cells:
            hdr_i = i
            for j, c in enumerate(cells):
                if c == "nsdl scheme code":
                    cols["code"] = j
                elif c == "scheme name":
                    cols["name"] = j
                elif c == "scheme category":
                    cols["cat"] = j
                elif c == "ter date":
                    cols["date"] = j
                elif c.startswith("regular plan") and "total ter" in c:
                    cols["reg"] = j
                elif c.startswith("direct plan") and "total ter" in c:
                    cols["dir"] = j
            break
    if hdr_i is None or not {"name", "date", "reg", "dir"} <= cols.keys():
        raise ValueError(f"unexpected TER workbook layout: {rows[:1]}")
    latest: dict[tuple[str, str], TerRow] = {}
    for r in rows[hdr_i + 1:]:
        if len(r) <= max(cols.values()):
            continue
        name = str(r[cols["name"]] or "").strip()
        d = _d(r[cols["date"]])
        if not name or d is None:
            continue
        code = str(r[cols["code"]] or "").strip() if "code" in cols else ""
        tr = TerRow(code, name, (str(r[cols["cat"]]).strip() if "cat" in cols and r[cols["cat"]] else None),
                    d, _f(r[cols["reg"]]), _f(r[cols["dir"]]))
        k = (code, name)
        if k not in latest or d >= latest[k].ter_date:
            latest[k] = tr
    return list(latest.values())
