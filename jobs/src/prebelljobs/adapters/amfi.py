"""AMFI NAVAll.txt + mfapi.in parsers (pure functions)."""
from __future__ import annotations

import json
import re
from dataclasses import dataclass
from datetime import date, datetime
from decimal import Decimal, InvalidOperation

NAVALL_URL = "https://portal.amfiindia.com/spages/NAVAll.txt"
MFAPI_URL = "https://api.mfapi.in/mf/{code}"


@dataclass
class Scheme:
    scheme_code: int
    isin_growth: str | None       # "ISIN Div Payout / ISIN Growth" column
    isin_reinvest: str | None
    name: str
    amc: str | None
    category: str | None
    plan: str | None              # direct | regular
    option_type: str | None       # growth | idcw | idcw_reinvest | bonus
    nav: Decimal | None
    nav_date: date | None


_CAT_RE = re.compile(r"^(Open Ended|Close Ended|Interval Fund)[^()]*\((.*)\)\s*$")


def _isin(v: str) -> str | None:
    v = v.strip()
    return v if len(v) == 12 and v[:2].isalpha() else None


def parse_plan(plan_col: str, name: str) -> str:
    s = f"{plan_col} {name}".lower()
    return "direct" if "direct" in s else "regular"


def parse_option(option_col: str, name: str) -> str | None:
    """Option from the Option column when present, else from the scheme name."""
    s = (option_col or name).lower()
    if "bonus" in s:
        return "bonus"
    if "reinvest" in s:
        return "idcw_reinvest"
    if any(k in s for k in ("idcw", "dividend", "income distribution", "payout")):
        return "idcw"
    if "growth" in s or "cumulative" in s:
        return "growth"
    if option_col:  # Option column present but unrecognised → try the name
        return parse_option("", name)
    return None


def parse_navall(text: str) -> list[Scheme]:
    """Parse NAVAll.txt. Handles the 6-column (legacy) and 8-column (Plan;Option added) layouts.

    Layout: header line, then blocks of "<Open Ended Schemes(Category)>", "<AMC name>", rows "a;b;c;...".
    """
    out: list[Scheme] = []
    category: str | None = None
    amc: str | None = None
    ncols = 6
    for raw in text.splitlines():
        line = raw.strip()
        if not line:
            continue
        if line.lower().startswith("scheme code"):
            ncols = len(line.split(";"))
            continue
        if ";" not in line:
            m = _CAT_RE.match(line)
            if m:
                kind, inner = m.group(1), m.group(2).strip()
                category = inner if kind == "Open Ended" else f"{kind} - {inner}"
            else:
                amc = line
            continue
        parts = [p.strip() for p in line.split(";")]
        if ncols >= 8 and len(parts) >= 8:
            code, isin1, isin2, name, plan_col, opt_col, nav_s, date_s = parts[:8]
        elif len(parts) >= 6:
            code, isin1, isin2, name, nav_s, date_s = parts[:6]
            plan_col = opt_col = ""
        else:
            continue
        if not code.isdigit():
            continue
        try:
            nav = Decimal(nav_s)
        except InvalidOperation:
            nav = None
        try:
            nav_date = datetime.strptime(date_s, "%d-%b-%Y").date()
        except ValueError:
            nav_date = None
        out.append(Scheme(
            scheme_code=int(code), isin_growth=_isin(isin1), isin_reinvest=_isin(isin2), name=name,
            amc=amc, category=category, plan=parse_plan(plan_col, name), option_type=parse_option(opt_col, name),
            nav=nav, nav_date=nav_date,
        ))
    return out


def dedupe_isins(schemes: list[Scheme]) -> list[Scheme]:
    """mf_scheme.isin_* are unique; AMFI occasionally repeats an ISIN — keep it on the first scheme only."""
    seen: set[str] = set()
    for s in sorted(schemes, key=lambda x: x.scheme_code):
        for attr in ("isin_growth", "isin_reinvest"):
            v = getattr(s, attr)
            if v and v in seen:
                setattr(s, attr, None)
            elif v:
                seen.add(v)
    return schemes


def parse_mfapi_history(data: bytes | str) -> list[tuple[date, Decimal]]:
    """api.mfapi.in/mf/<code> → {"data": [{"date": "30-11-2026", "nav": "31.88"}, ...]} (newest first)."""
    d = json.loads(data)
    out = []
    for r in d.get("data", []):
        try:
            out.append((datetime.strptime(r["date"], "%d-%m-%Y").date(), Decimal(r["nav"])))
        except (KeyError, ValueError, InvalidOperation):
            continue
    return out
