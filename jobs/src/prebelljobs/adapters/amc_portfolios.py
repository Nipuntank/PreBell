"""AMC monthly portfolio disclosures (SEBI format) → per-fund holdings.

Every AMC publishes the same SEBI-mandated table (Name of the Instrument | ISIN | Industry/Rating |
Quantity | Market value (Rs. lakh) | % to NAV), but each lays it out differently: one sheet per scheme
in a consolidated workbook (SBI, Axis), one workbook per scheme (PPFAS, HDFC), or a zip of per-scheme
workbooks (ICICI). `parse_workbook` handles all of them by locating the header row per sheet, so the
per-AMC adapters only differ in how they *discover* the file URLs.

Pure functions here (parse_*, norm_fund_key, classify, ...) are tested on fixtures; the `discover`
methods do network I/O through a caller-supplied httpx client.
"""
from __future__ import annotations

import io
import re
import zipfile
from collections.abc import Callable
from dataclasses import dataclass, field
from datetime import date, datetime
from html import unescape
from urllib.parse import quote, unquote, urljoin

import httpx
import openpyxl

MONTHS = ["january", "february", "march", "april", "may", "june", "july", "august", "september",
          "october", "november", "december"]
_MON3 = {m[:3]: i + 1 for i, m in enumerate(MONTHS)}
CASH_NAME = "Cash & equivalents"


@dataclass
class Row:
    security_name: str
    isin: str | None
    weight_pct: float            # percent of net assets (0–100)
    asset_type: str              # equity | debt | cash | other
    sector: str | None = None
    market_value_cr: float | None = None


@dataclass
class FundPortfolio:
    fund_name: str
    as_of_date: date | None
    rows: list[Row] = field(default_factory=list)
    source_label: str = ""       # sheet / zip member it came from

    @property
    def weight_sum(self) -> float:
        return round(sum(r.weight_pct for r in self.rows), 4)


@dataclass
class FileRef:
    url: str
    name: str                    # file name used for the raw cache
    label: str = ""              # fund name when the AMC publishes one file per fund ("" = consolidated)


# --------------------------------------------------------------------------- name normalisation

_PAREN_RE = re.compile(r"\([^()]*\)")


def strip_parens(s: str) -> str:
    """Drop parentheticals, nested ones too ('Fund (An open ended scheme (Gilt) ...)'), and an unclosed tail."""
    prev = None
    while prev != s:
        prev, s = s, _PAREN_RE.sub(" ", s)
    return re.sub(r"\(.*$", " ", s)
_STOP = {"fund", "the", "plan", "direct", "regular", "growth", "option", "idcw", "dividend", "payout",
         "reinvestment", "reinvest", "mutual", "scheme", "an", "open", "ended"}
# Renamed schemes: old name fragment → current one (applied to both sides of every comparison).
ALIASES = [
    ("bluechip", "largecap"),          # ICICI / Axis / SBI Bluechip → Large Cap (2025 renames)
]


def norm_fund_key(name: str) -> str:
    """'ICICI Prudential Large Cap Fund (erstwhile Bluechip Fund) - Direct Plan - Growth' → 'iciciprudentiallargecap'."""
    s = strip_parens(name.lower()).replace("&", " and ")
    s = re.sub(r"\b(erstwhile|formerly)\b.*$", " ", s)
    words = [w for w in re.split(r"[^a-z0-9]+", s) if w and w not in _STOP]
    key = "".join(words)
    for old, new in ALIASES:
        key = key.replace(old, new)
    return key


# --------------------------------------------------------------------------- classification

_CASH_RE = re.compile(
    r"\btreps\b|tri-?party|reverse repo|\brepo\b|\bcblo\b|^trp_|net receivable|net current|current assets"
    r"|\bcash\b|margin|net payable|receivables|payables", re.IGNORECASE)
_REPO_SECTION = re.compile(r"treps|repo\b|tri-?party|cblo|net receivable|current assets", re.IGNORECASE)
_TOTAL_RE = re.compile(r"^(sub\s*-?\s*total|total)\b|\btotal$", re.IGNORECASE)   # Tata: 'AIF TOTAL'
_STOP_RE = re.compile(r"^(grand\s+total|total\s+net\s+assets|net\s+assets)", re.IGNORECASE)
_EQ_SECTION = re.compile(r"equity|shares|stock", re.IGNORECASE)
_OTHER_SECTION = re.compile(r"arbitrage|reit|invit|investment trust|mutual fund|units|etf|alternative investment"
                            r"|\baif\b|derivative|future|option|gold|silver|commodit", re.IGNORECASE)
_DEBT_SECTION = re.compile(r"debt|bond|money market|commercial paper|certificate of deposit|treasury|t-bill"
                           r"|government|g-sec|sdl|debenture|ncd|securitised|securitized|strips|bills re"
                           r"|preference|zero coupon|deposit", re.IGNORECASE)


# Physical bullion lines of gold/silver ETFs carry no ISIN ('GOLD .995 1KG BAR - Mumbai',
# 'GOLD PHYSICAL - -PURITY 995', 'Silver 999 30kg bar'); futures/options on them are not holdings.
_BULLION_RE = re.compile(r"\b(gold|silver)\b", re.IGNORECASE)
_NOT_BULLION_RE = re.compile(r"futures?|options?|derivative|etcd|\bfund\b|\betf\b|total", re.IGNORECASE)


def is_bullion_name(name: str) -> bool:
    return bool(_BULLION_RE.search(name)) and not _NOT_BULLION_RE.search(name)


def is_cash_name(name: str) -> bool:
    return bool(_CASH_RE.search(name))


def classify(section: str, isin: str | None, name: str) -> str:
    """Bucket one holding. ISIN structure wins where it is unambiguous; otherwise the section title decides."""
    sec = section or ""
    if not isin:
        return "cash" if is_cash_name(name) else "other"
    if isin.startswith("INF"):                       # MF / ETF units
        return "other"
    if isin.startswith("IN9"):                       # partly paid equity shares
        return "other" if re.search(r"arbitrage", sec, re.IGNORECASE) else "equity"
    if isin.startswith("IN") and isin[2].isdigit():  # G-secs, SDLs, T-bills (IN00…, IN15…)
        return "debt"
    if isin.startswith("INE"):
        sec_type = isin[7:9]
        if sec_type == "01":                         # equity shares
            return "other" if re.search(r"arbitrage", sec, re.IGNORECASE) else "equity"
        if sec_type in ("23", "25", "26"):              # InvIT / REIT units
            return "other"
        return "debt"                                    # CDs (16), CPs (14), NCDs (07/08), ...
    # Foreign ISINs (US…, KY…): section decides.
    if re.search(r"reit|invit|mutual fund|units|alternative|derivative|future", sec, re.IGNORECASE):
        return "other"
    if _EQ_SECTION.search(sec) or re.search(r"foreign|overseas|securities", sec, re.IGNORECASE):
        return "equity"
    if _DEBT_SECTION.search(sec):
        return "debt"
    return "other"


# --------------------------------------------------------------------------- cell helpers

def _num(v) -> float | None:
    if v is None or isinstance(v, bool):
        return None
    if isinstance(v, (int, float)):
        return float(v)
    s = str(v).strip().replace(",", "").replace("%", "").replace("$", "")
    if s.startswith("(") and s.endswith(")"):
        s = "-" + s[1:-1]
    try:
        return float(s)
    except ValueError:
        return None


def _text(v) -> str:
    if v is None:
        return ""
    return re.sub(r"\s+", " ", str(v)).strip()


_ISIN_RE = re.compile(r"^[A-Z]{2}[A-Z0-9]{9}[0-9]$")


def _isin(v) -> str | None:
    s = _text(v).upper()
    return s if _ISIN_RE.match(s) else None


def _clean_name(s: str) -> str:
    s = re.sub(r"[\s*#@^$£~†]+$", "", s)            # trailing footnote markers (HDFC '£', '**', '#')
    return re.sub(r"\s+", " ", s).strip()


def parse_as_of(text: str) -> date | None:
    """'Monthly Portfolio Statement as on October 31, 2026' | 'Portfolio as on 31-Oct-2026' | 'Oct 31,2026'."""
    t = text.lower()
    for m in re.finditer(r"(\d{1,2})(?:st|nd|rd|th)?[\s\-/.]+([a-z]{3,9})[\s\-/.,]+(\d{4})", t):
        mon = _MON3.get(m.group(2)[:3])
        if mon:
            try:
                return date(int(m.group(3)), mon, int(m.group(1)))
            except ValueError:
                pass
    for m in re.finditer(r"([a-z]{3,9})\.?\s+(\d{1,2})(?:st|nd|rd|th)?\s*,?\s*(\d{4})", t):
        mon = _MON3.get(m.group(1)[:3])
        if mon:
            try:
                return date(int(m.group(3)), mon, int(m.group(2)))
            except ValueError:
                pass
    m = re.search(r"(\d{1,2})[-/](\d{1,2})[-/](\d{4}|\d{2})\b", t)     # 31-10-2026 | Tata: 31-10-26
    if m:
        y = int(m.group(3))
        try:
            return date(y + 2000 if y < 100 else y, int(m.group(2)), int(m.group(1)))
        except ValueError:
            return None
    return None


# --------------------------------------------------------------------------- sheet parser

@dataclass
class _Cols:
    name: int
    isin: int | None             # None: gold/silver ETF tables without an ISIN column (Invesco)
    industry: int | None
    value: int | None
    pct: int
    value_in_cr: bool


def _find_header(row: tuple) -> _Cols | None:
    cells = [_text(c).lower() for c in row]
    name = isin = industry = value = pct = qty = None
    for i, c in enumerate(cells):
        if not c:
            continue
        if name is None and ("instrument" in c or "issuer" in c or "name of the security" in c):
            name = i
        elif isin is None and c in ("isin", "isin code", "isin no", "isin no."):
            isin = i
        elif industry is None and ("industry" in c or "rating" in c):
            industry = i
        elif value is None and ("market" in c or "mkt" in c or "fair value" in c or "exposure" in c):
            value = i
        elif pct is None and "%" in c and ("nav" in c or "net asset" in c or "aum" in c):
            pct = i
        elif qty is None and c.startswith("quantity"):
            qty = i
    # Without an ISIN column only a full SEBI table (with Quantity) counts — not 'Top 10 issuers' summaries.
    if name is None or pct is None or (isin is None and qty is None):
        return None
    vin = cells[value] if value is not None else ""
    return _Cols(name, isin, industry, value, pct, value_in_cr="crore" in vin or "cr." in vin)


def _fund_name(top_rows: list[tuple]) -> str | None:
    for r in top_rows:                                   # explicit label ("SCHEME NAME :" | value)
        cells = [_text(c) for c in r]
        for i, c in enumerate(cells):
            if re.match(r"^scheme\s*name\s*:?$", c, re.IGNORECASE):
                for nxt in cells[i + 1:]:
                    if nxt:
                        return re.sub(r"\s+", " ", strip_parens(nxt)).strip()
    for r in top_rows:
        for raw in (_text(x) for x in r):
            # Judge the name without its description: 'Fund (... duration of the portfolio ...)'.
            c = re.sub(r"\s+", " ", strip_parens(raw)).strip(" -.")
            lc = c.lower()
            if not c or "portfolio" in lc or lc.endswith("mutual fund") or "as on" in lc:
                continue
            if re.search(r"\b(fund|plan|etf|fof|scheme)\b", raw.lower()):   # 'HDFC FMP 1861D (… Scheme …)'
                return c
    return None


def _as_of(top_rows: list[tuple]) -> date | None:
    # The 'as on' row wins: Tata sheets carry unrelated dates (risk-o-meter, merger notes) above it.
    for r in top_rows:
        if not any(isinstance(c, str) and re.search(r"\bas\s+(on|of|at)\b", c, re.IGNORECASE) for c in r):
            continue
        for c in r:
            if isinstance(c, (datetime, date)):
                return c.date() if isinstance(c, datetime) else c
            d = parse_as_of(_text(c)) if c else None
            if d:
                return d
    for r in top_rows:
        for c in r:
            if isinstance(c, datetime):
                return c.date()
            if isinstance(c, date):
                return c
    for r in top_rows:
        for c in r:
            d = parse_as_of(_text(c)) if c else None
            if d:
                return d
    return None


def _is_subtotal_header(header_name: str, following: list[tuple], w: float, cols: _Cols) -> bool:
    """ICICI-style section rows carry their subtotal in the % column ('Reverse Repo  95.11' followed by
    'REVERSE REPO (11/2/2026)  6.03' and '... 89.08'). Such a row is a header when the next row has an
    ISIN, or when the ISIN-less rows right after it add up to its weight."""
    tol = max(1e-9, abs(w) * 1e-6)    # subtotals are exact sums; rounded 4-dp legs collide easily
    acc, n, first = 0.0, 0, ""
    for r in following:
        name = _text(r[cols.name] if cols.name < len(r) else None)
        if not name:
            continue
        if cols.isin is not None and _isin(r[cols.isin] if cols.isin < len(r) else None):
            return n == 0
        if _TOTAL_RE.match(name) or _STOP_RE.match(name):
            return False
        wn = _num(r[cols.pct] if cols.pct < len(r) else None)
        if wn is None:
            return False
        acc += wn
        n += 1
        first = first or name
        if abs(acc - w) <= tol:
            # One child equal to the row is usually two legs of the same weight (Axis repo legs),
            # unless the child's name extends the row's ('Reverse Repo' → 'REVERSE REPO (11/2/2026)').
            return n >= 2 or (first.lower() != header_name.lower() and first.lower().startswith(header_name.lower()))
        if abs(acc) > abs(w) + tol:
            return False
    return False


def parse_sheet(rows: list[tuple], label: str = "") -> FundPortfolio | None:
    """One scheme's portfolio table → FundPortfolio (None if the sheet has no SEBI holdings table)."""
    hdr_idx, cols = None, None
    for i, r in enumerate(rows[:40]):
        cols = _find_header(r)
        if cols:
            hdr_idx = i
            break
    if cols is None or hdr_idx is None:
        return None
    top = rows[:hdr_idx]
    fund = _fund_name(top) or label
    if not fund:
        return None

    def cell(r: tuple, i: int | None):
        return r[i] if i is not None and i < len(r) else None

    body = rows[hdr_idx + 1:]
    raw: list[tuple[str, str | None, float, str, str | None, float | None, str | None]] = []
    section = ""
    grand_total: float | None = None
    for j, r in enumerate(body):
        name = _clean_name(_text(cell(r, cols.name)))
        if not name:
            continue
        if _STOP_RE.match(name):
            grand_total = _num(cell(r, cols.pct))
            break
        nxt = _find_header(r)
        if nxt:
            # Tata repeats the header above its debt half (same columns): keep going. Any other
            # table (derivatives, margins) ends the portfolio.
            if (nxt.name, nxt.isin, nxt.pct) == (cols.name, cols.isin, cols.pct):
                continue
            break
        isin = _isin(cell(r, cols.isin))
        w = _num(cell(r, cols.pct))
        if (isin or "").startswith("IRSSWAP"):
            continue                                     # Tata: IRS notionals (pseudo-ISIN), outside the total
        if _TOTAL_RE.match(name):
            continue
        forced = None
        if isin is None:
            leaf_cash = w is not None and (is_cash_name(name) or bool(_REPO_SECTION.search(section)))
            leaf_metal = w is not None and not leaf_cash and is_bullion_name(name)
            if (leaf_cash or leaf_metal) and _is_subtotal_header(name, body[j + 1:], w, cols):
                leaf_cash = leaf_metal = False
            if leaf_metal:
                forced = "other"                         # bullion; the API buckets it as gold/silver by name
            elif not leaf_cash:
                section = name
                continue
        if w is None or w == 0:
            continue
        mv = _num(cell(r, cols.value))
        ind = _text(cell(r, cols.industry)) or None
        raw.append((name, isin, w, section, ind, mv, forced))

    if not raw:
        return FundPortfolio(fund, _as_of(top), [], label)
    total = sum(x[2] for x in raw)
    frac = (grand_total is not None and grand_total < 2) or (grand_total is None and abs(total) < 2)
    scale = 100.0 if frac else 1.0
    out: list[Row] = []
    for name, isin, w, sec, ind, mv, forced in raw:
        # ISIN-less leaves are cash by construction, except bullion lines.
        at = forced or ("cash" if isin is None else classify(sec, isin, name))
        mv_cr = None if mv is None else (mv if cols.value_in_cr else mv / 100.0)
        sector = ind.replace(" ##", "").strip() if (ind and at == "equity") else None
        out.append(Row(name, isin, round(w * scale, 4), at, sector, mv_cr))
    return FundPortfolio(fund, _as_of(top), out, label)


def collapse_rows(rows: list[Row]) -> list[Row]:
    """One 'Cash & equivalents' row; unique security names (mf_holding PK) — same name+ISIN summed,
    same name with a different ISIN gets the ISIN appended."""
    cash_w, cash_mv, has_mv = 0.0, 0.0, False
    by_name: dict[str, Row] = {}
    for r in rows:
        if r.asset_type == "cash":
            cash_w += r.weight_pct
            if r.market_value_cr is not None:
                cash_mv += r.market_value_cr
                has_mv = True
            continue
        key = r.security_name
        prev = by_name.get(key)
        if prev is not None and prev.isin != r.isin:
            key = f"{r.security_name} [{r.isin or 'n/a'}]"
            prev = by_name.get(key)
        if prev is None:
            by_name[key] = Row(key, r.isin, r.weight_pct, r.asset_type, r.sector, r.market_value_cr)
        else:
            prev.weight_pct = round(prev.weight_pct + r.weight_pct, 4)
            if r.market_value_cr is not None:
                prev.market_value_cr = (prev.market_value_cr or 0) + r.market_value_cr
    out = list(by_name.values())
    if cash_w:
        out.append(Row(CASH_NAME, None, round(cash_w, 4), "cash", None, round(cash_mv, 4) if has_mv else None))
    return out


def _sheets(data: bytes) -> list[tuple[str, list[tuple]]]:
    wb = openpyxl.load_workbook(io.BytesIO(data), read_only=True, data_only=True)
    try:
        return [(ws.title, list(ws.iter_rows(values_only=True))) for ws in wb.worksheets]
    finally:
        wb.close()


def parse_workbook(data: bytes, label: str = "", want: Callable[[str], bool] | None = None) -> list[FundPortfolio]:
    """.xlsx (any number of scheme sheets) or a .zip of .xlsx files → portfolios.

    `want(name)` filters zip members / sheets *before* parsing (name = member file name or sheet title).
    Sheets whose fund name is filtered out by `want` after parsing are dropped as well."""
    out: list[FundPortfolio] = []
    if data[:2] == b"PK" and _is_zip_of_workbooks(data):
        with zipfile.ZipFile(io.BytesIO(data)) as z:
            for info in z.infolist():
                fn = info.filename.rsplit("/", 1)[-1]
                if not fn.lower().endswith((".xlsx", ".xlsm")) or fn.startswith("~$"):
                    continue
                stem = fn.rsplit(".", 1)[0]
                if want and not want(stem):
                    continue
                out.extend(parse_workbook(z.read(info), label=stem, want=None))
        return out
    seen: dict[str, FundPortfolio] = {}
    for title, rows in _sheets(data):
        if title.strip().lower() in ("index", "derivative", "derivatives", "notes"):
            continue
        fp = parse_sheet(rows, label or title)
        if fp is None or not fp.rows:
            continue
        if want and not (want(fp.fund_name) or want(title)):
            continue
        k = norm_fund_key(fp.fund_name)
        if k not in seen or len(fp.rows) > len(seen[k].rows):
            seen[k] = fp
    out.extend(seen.values())
    return out


def _is_zip_of_workbooks(data: bytes) -> bool:
    try:
        with zipfile.ZipFile(io.BytesIO(data)) as z:
            names = z.namelist()
    except zipfile.BadZipFile:
        return False
    # An .xlsx is itself a zip, with [Content_Types].xml at the root.
    return "[Content_Types].xml" not in names


# --------------------------------------------------------------------------- AMC adapters

def fiscal_year_start(month: date) -> int:
    return month.year if month.month >= 4 else month.year - 1


class Adapter:
    key: str = ""
    amc: str = ""                # mf_scheme.amc (AMFI AMC name)
    per_fund_files = False       # True → discover() labels each file with its fund name
    labels_are_hints = False     # True → labels may not name the fund; read every file if one is unmatched

    def discover(self, c: httpx.Client, month: date) -> list[FileRef]:
        raise NotImplementedError

    def parse(self, data: bytes, label: str = "", want: Callable[[str], bool] | None = None) -> list[FundPortfolio]:
        return parse_workbook(data, label=label, want=want)


def _safe_name(s: str) -> str:
    return re.sub(r"[^A-Za-z0-9._-]+", "_", s)[:150]


def ppfas_links(html: str, month: date) -> list[FileRef]:
    """amc.ppfas.com portfolio page → per-scheme .xlsx links for the month (skips the combined .xls)."""
    mname = MONTHS[month.month - 1]
    out, seen = [], set()
    for href in re.findall(r'href="([^"]+)"', html):
        h = unescape(href)
        low = h.lower()
        if "portfolio" not in low or not low.split("?")[0].endswith(".xlsx"):
            continue
        if not re.search(rf"{mname}[_\-]\d{{1,2}}[_\-]{month.year}", low):
            continue
        url = urljoin("https://amc.ppfas.com/downloads/portfolio-disclosure/", h)
        name = url.split("?")[0].rsplit("/", 1)[-1]
        if name not in seen:
            seen.add(name)
            out.append(FileRef(url, name))
    return out


class PPFAS(Adapter):
    key, amc = "ppfas", "PPFAS Mutual Fund"
    PAGE = "https://amc.ppfas.com/downloads/portfolio-disclosure/"

    def discover(self, c, month):
        r = c.get(self.PAGE, headers={"Accept": "text/html"})
        r.raise_for_status()
        return ppfas_links(r.text, month)


def sbi_links(html: str) -> list[FileRef]:
    """sbimf.com GetSchemePortfolioSheets HTML fragment → the consolidated all-schemes workbook."""
    out = []
    for href in dict.fromkeys(re.findall(r'href="([^"]+)"', html)):
        h = unescape(href)
        base = h.split("?")[0]
        if "all-schemes-monthly-portfolio" in base.lower() and base.lower().endswith((".xlsx", ".xls")):
            out.append(FileRef(h, base.rsplit("/", 1)[-1]))
    return out[:1]


class SBI(Adapter):
    key, amc = "sbi", "SBI Mutual Fund"
    API = "https://www.sbimf.com/ajaxcall/CMS/GetSchemePortfolioSheets"

    def discover(self, c, month):
        body = {"FundId": 0, "PSYear": str(month.year), "PSMonth": MONTHS[month.month - 1].capitalize(),
                "PSFrequency": "Monthly"}
        r = c.post(self.API, json=body, headers={"Referer": "https://www.sbimf.com/portfolios",
                                                 "X-Requested-With": "XMLHttpRequest"})
        r.raise_for_status()
        return sbi_links(r.text)


def hdfc_files(payload: dict, month: date) -> list[FileRef]:
    """cms.hdfcfund.com disclosures/monthfortportfolio JSON → one FileRef per scheme workbook."""
    data = payload.get("data") or {}
    mname = MONTHS[month.month - 1]
    out = []
    for f in data.get("files") or []:
        title = (f.get("title") or "").strip()
        url = ((f.get("file") or {}).get("url")) or ""
        if not url or not title.lower().endswith((".xlsx", ".xls")):
            continue
        if mname not in title.lower() or str(month.year) not in title:
            continue
        label = re.sub(r"^monthly\s+", "", title.rsplit(".", 1)[0], flags=re.IGNORECASE)
        label = re.sub(r"\s*-\s*\d{1,2}\s+[A-Za-z]+\s+\d{4}\s*$", "", label)
        out.append(FileRef(url, _safe_name(title), label))
    return out


class HDFC(Adapter):
    key, amc = "hdfc", "HDFC Mutual Fund"
    per_fund_files = True
    API = "https://cms.hdfcfund.com/en/hdfc/api/v2/disclosures/monthfortportfolio"

    def discover(self, c, month):
        form = {"year": str(fiscal_year_start(month)), "month": str(month.month), "type": "monthly"}
        r = c.post(self.API, files={k: (None, v) for k, v in form.items()},   # multipart/form-data like the site
                   headers={"Origin": "https://www.hdfcfund.com", "Referer": "https://www.hdfcfund.com/"})
        r.raise_for_status()
        return hdfc_files(r.json(), month)


def icici_url(month: date) -> str:
    mname = MONTHS[month.month - 1].capitalize()
    path = (f"/blob/downloads/Files/Monthly Portfolio Disclosures/{month.year}/{mname[:3]}/"
            f"Monthly-Portfolio-Disclosure-{mname}-{month.year}.zip")
    return "https://www.icicipruamc.com" + quote(path)


class ICICI(Adapter):
    key, amc = "icici", "ICICI Prudential Mutual Fund"

    def discover(self, c, month):
        url = icici_url(month)
        r = c.head(url)
        if r.status_code != 200:
            return []
        return [FileRef(url, url.rsplit("/", 1)[-1])]


class Axis(Adapter):
    """The consolidated workbook parses fine, but its URL carries a random hash and the listing API
    (/cms/get-scheme-documents) needs a session bearer token from an encrypted handshake — so the
    URL must be supplied: `--file axis=<url>`."""
    key, amc = "axis", "Axis Mutual Fund"

    def discover(self, c, month):
        return []


def nippon_links(html: str, month: date) -> list[FileRef]:
    """mf.nipponindiaim.com disclosures page → the consolidated monthly workbook
    (`NIMF-MONTHLY-PORTFOLIO-31-Oct-26.xls`; despite the extension it is an xlsx). Fortnightly files skipped."""
    mon3, yy = MONTHS[month.month - 1][:3], f"{month.year % 100:02d}"
    out = []
    for href in dict.fromkeys(re.findall(r'href="([^"]+)"', html)):
        h = unescape(href)
        name = h.split("?")[0].rsplit("/", 1)[-1]
        m = re.match(r"NIMF-MONTHLY-PORTFOLIO-\d{1,2}-([A-Za-z]+)-(\d{2}|\d{4})\.xlsx?$", name, re.IGNORECASE)
        if m and m.group(1).lower()[:3] == mon3 and m.group(2)[-2:] == yy:
            out.append(FileRef(urljoin(NipponIndia.PAGE, h), name))
    return out[:1]


class NipponIndia(Adapter):
    key, amc = "nippon", "Nippon India Mutual Fund"
    PAGE = "https://mf.nipponindiaim.com/investor-service/downloads/factsheet-portfolio-and-other-disclosures"

    def discover(self, c, month):
        r = c.get(self.PAGE, headers={"Accept": "text/html"})
        r.raise_for_status()
        return nippon_links(r.text, month)


_GUID_TAIL = re.compile(r"[-_]?[0-9a-f]{32}$|[-_]?[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$", re.IGNORECASE)


def invesco_files(payload: dict) -> list[FileRef]:
    """Sitefinity `documents` OData page (newest first) → one FileRef per scheme workbook.

    Titles are short labels typed by the AMC ('Midcap', 'Large & Mid Cap', 'GOLD ETF', sometimes a
    slug with a GUID tail); the newest file per label wins. Labels are prefixed with 'Invesco India' so
    they compare with mf_scheme names, but they remain hints (see Invesco.labels_are_hints)."""
    out, seen = [], set()
    for d in payload.get("value") or []:
        url = d.get("Url") or ""
        if "/completes-monthly-holding/" not in url.lower() or not url.split("?")[0].lower().endswith((".xlsx", ".xls")):
            continue
        title = _GUID_TAIL.sub("", (d.get("Title") or "").strip()).replace("-", " ").strip()
        if not title or "sample" in title.lower():
            continue
        label = title if title.lower().startswith("invesco") else f"Invesco India {title}"
        k = norm_fund_key(label)
        if k in seen:
            continue
        seen.add(k)
        out.append(FileRef(url, _safe_name(url.split("?")[0].rsplit("/", 1)[-1]), label))
    return out


class Invesco(Adapter):
    """invescomutualfund.com is a Next.js front end over Sitefinity; the CMS's public OData API lists
    the 'completes-monthly-holding' document library (one xlsx per scheme, uploaded ~9th of the next month)."""
    key, amc = "invesco", "Invesco Mutual Fund"
    per_fund_files = True
    labels_are_hints = True
    API = "https://www.invescomutualfund.com/api/default/documents"
    FOLDER = "cd48d007-eee8-616a-aa28-ff00007d74af"      # ParentId of /docs/default-source/completes-monthly-holding

    def discover(self, c, month):
        lo, hi = _add_month(month, 1), _add_month(month, 2)
        refs: list[FileRef] = []
        for skip in range(0, 500, 50):                   # the API caps $top at 50
            q = {"$filter": f"ParentId eq {self.FOLDER} and PublicationDate ge {lo.isoformat()}T00:00:00Z"
                            f" and PublicationDate lt {hi.isoformat()}T00:00:00Z",
                 "$orderby": "PublicationDate desc", "$top": "50", "$skip": str(skip)}
            r = c.get(self.API, params=q, headers={"Accept": "application/json"})
            r.raise_for_status()
            page = r.json()
            refs.extend(invesco_files(page))
            if len(page.get("value") or []) < 50:
                break
        seen: set[str] = set()                           # newest per label across pages
        return [f for f in refs if not (norm_fund_key(f.label) in seen or seen.add(norm_fund_key(f.label)))]


def _add_month(d: date, n: int) -> date:
    y, m = divmod(d.year * 12 + d.month - 1 + n, 12)
    return date(y, m + 1, 1)


def tata_links(html: str, month: date) -> list[FileRef]:
    """tatamutualfund.com/schemes-related/portfolio (Next.js page; the Drupal file list is embedded in
    the HTML) → the consolidated 'Monthly Portfolio as on 31st October 2026.xlsx'."""
    mname = MONTHS[month.month - 1]
    out = []
    for u in dict.fromkeys(re.findall(r'https://www\.tatamutualfund\.com/system/files/[^"\\\s<>]+?\.xlsx', html)):
        name = unquote(u.rsplit("/", 1)[-1])
        low = re.sub(r"\s+", " ", name.lower())
        if "monthly portfolio" not in low or "half" in low or "fortnight" in low:
            continue
        if mname in low and str(month.year) in low:
            out.append(FileRef(u, _safe_name(name)))
    return out[:1]


class Tata(Adapter):
    key, amc = "tata", "Tata Mutual Fund"
    PAGE = "https://www.tatamutualfund.com/schemes-related/portfolio"

    def discover(self, c, month):
        r = c.get(self.PAGE, headers={"Accept": "text/html"})
        r.raise_for_status()
        return tata_links(r.text, month)


class Bandhan(Adapter):
    """Not discoverable: bandhanmutual.com is a React app whose CMS calls ('cms-call', type
    SCHEME_PORTFOLIOS) go through an API gateway that encrypts request and response bodies and signs
    them client-side; the WordPress REST API behind it (cmsnew.bandhanmutual.com/wp-json) answers 401.
    Copy the month's file URL from bandhanmutual.com → Statutory Disclosures → Scheme Portfolios →
    Monthly and pass `--file bandhan=<url>`."""
    key, amc = "bandhan", "Bandhan Mutual Fund"

    def discover(self, c, month):
        return []


ADAPTERS: dict[str, Adapter] = {a.key: a for a in (PPFAS(), SBI(), HDFC(), ICICI(), Axis(), NipponIndia(), Invesco(),
                                                    Tata(), Bandhan())}
BY_AMC: dict[str, Adapter] = {a.amc: a for a in ADAPTERS.values()}
