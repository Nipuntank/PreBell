"""Broker holdings files (Zerodha / Groww / Upstox / Angel One; CSV or Excel) -> preview rows.

Header detection is tolerant: every sheet is read without a header, the first ~30 rows are scored
against synonym lists, and the best-scoring row becomes the header. Preamble rows (client id,
"Holdings as on ...") are skipped, and only an "as on <date>" is taken from them.

A mutual-fund holdings statement (e.g. Groww → Mutual Funds → Holdings statement: "Scheme Name, AMC,
Category, Sub-category, Folio No., Source, Units, Invested Value, Current Value, Returns, XIRR") is
recognised by its header (scheme name / AMC / folio columns): every row is a fund (assetType "mf"),
avg NAV = invested / units, and the rows go to a separate "<Broker> MF" account (kind mf_folio) so they
never mix with — or show as "missing" from — the broker's stocks account. Such files carry no ISIN, so
the funds are matched to mf_scheme by name later (mapping.py → mf_match.py). Folio numbers are not copied.
"""
import csv
import io
import math
import re
from decimal import Decimal
from pathlib import Path

from .util import (
    BROKER_NAMES,
    PREVIEW_VERSION,
    ImportUserError,
    asset_type_for_isin,
    dec,
    dstr,
    find_date,
    iso,
)

HEADER_SCAN_ROWS = 30

# Field -> normalised header synonyms, in priority order (earlier wins when several columns match).
SYNONYMS: dict[str, list[str]] = {
    "isin": ["isin", "isin code", "isin no", "isin number", "isin no s"],
    "symbol": [
        "symbol", "trading symbol", "tradingsymbol", "tradingsym", "nse symbol", "stock symbol",
        "scrip symbol", "ticker", "instrument", "scrip", "scrip id", "security id",
    ],
    "name": [
        "stock name", "company name", "security name", "scrip name", "script name", "instrument name",
        "scheme name", "fund name", "name", "stock", "security", "company", "scheme", "description",
    ],
    "qty": [
        "quantity available", "available quantity", "available qty", "qty available",
        "total quantity", "total qty", "net quantity", "net qty", "holding quantity", "holding qty",
        "holdings quantity", "quantity", "qty", "free quantity", "free qty", "current quantity",
        "current qty", "balance quantity", "balance qty", "no of shares", "shares", "units",
        "dp quantity", "dp qty",
    ],
    # Added on top of the main qty column when present (Zerodha Console).
    "qty_pledged_margin": ["quantity pledged margin", "pledged quantity margin", "qty pledged margin"],
    "qty_pledged_loan": ["quantity pledged loan", "pledged quantity loan", "qty pledged loan"],
    "avg": [
        "avg cost", "average cost", "avg price", "average price", "avg buy price", "average buy price",
        "buy avg", "buy avg price", "buy average", "buy average price", "avg buy", "average buy",
        "avg rate", "average rate", "avg trading price", "average trading price", "avg cost price",
        "cost price", "purchase price", "buy price", "avg", "average", "avg nav", "average nav",
    ],
    "price": [
        "ltp", "last traded price", "last price", "current price", "market price", "cmp",
        "closing price", "close price", "previous closing price", "prev close", "prev closing price",
        "current nav", "nav", "price",
    ],
    "value": [
        "cur val", "cur value", "current value", "present value", "market value", "closing value",
        "current market value", "valuation", "current valuation", "value",
    ],
    "cost_total": [
        "buy value", "invested value", "invested amount", "investment value", "total investment",
        "total cost", "cost value", "invested", "investment", "purchase value", "amount invested",
        "total buy value", "buy amount",
    ],
    # Mutual-fund statements only (kept on mf rows, used to match the scheme by name).
    "amc": ["amc", "amc name", "fund house"],
    "category": ["category", "scheme category", "fund category", "asset class"],
    "sub_category": ["sub category", "subcategory", "scheme sub category", "sub type"],
    "folio": ["folio no", "folio number", "folio"],
}
_LOOKUP = {syn: (field, i) for field, syns in SYNONYMS.items() for i, syn in enumerate(syns)}

_TOTAL_RX = re.compile(r"^(grand\s+)?(sub\s*)?total\b|^net\s+total\b", re.IGNORECASE)
_AS_ON_RX = re.compile(r"\bas\s+(?:on|of|at)\b", re.IGNORECASE)
_ISIN_RX = re.compile(r"^IN[A-Z0-9]{10}$")
_MF_SECTION_RX = re.compile(r"mutual\s*funds?|\bmf\b", re.IGNORECASE)
_EQ_SECTION_RX = re.compile(r"^(equity|equities|stocks|shares)$", re.IGNORECASE)
# Header cells that only a mutual-fund holdings statement has.
_MF_HEADERS = {"scheme name", "scheme", "fund name", "amc", "amc name", "fund house", "folio no", "folio number",
               "folio"}


def norm_header(cell) -> str:
    s = str(cell or "").strip().lower()
    s = s.replace("&", " and ").replace("%", " pct ")
    s = re.sub(r"[^a-z0-9]+", " ", s)
    s = re.sub(r"\s+", " ", s).strip()
    # "p and l" style artefacts are fine; drop a trailing currency marker like "(rs)"/"inr"
    s = re.sub(r"\s(rs|inr)$", "", s)
    return s


def parse_broker_file(path, broker: str) -> list[dict]:
    """Rows of a broker holdings file (preview row shape). See parse_broker_statement."""
    return parse_broker_statement(path, broker)["rows"]


def parse_broker_statement(path, broker: str) -> dict:
    """Parse a broker holdings file -> {"rows", "statementDate", "warnings"}."""
    path = Path(path)
    grids = _read_grids(path)
    statement_date = None
    rows: list[dict] = []
    warnings: list[str] = []
    found_header = False
    mf_layouts = []
    for sheet_name, grid in grids:
        hdr = _find_header(grid)
        if hdr is None:
            continue
        found_header = True
        hdr_idx, colmap = hdr
        if statement_date is None:
            statement_date = _statement_date(grid[:hdr_idx]) or _statement_date([[sheet_name]])
        mf_layout = is_mf_header(grid[hdr_idx])
        mf_layouts.append(mf_layout)
        sheet_mf = mf_layout or bool(_MF_SECTION_RX.search(sheet_name or ""))
        rows.extend(_data_rows(grid, hdr_idx, colmap, sheet_mf, mf_layout))
    if not found_header:
        raise ImportUserError(
            "Could not find a holdings header row (expected columns like ISIN/Symbol or Scheme Name, "
            "Quantity/Units, Average price or Invested value). Supported: Groww stocks or mutual funds "
            "holdings statement, Zerodha / Upstox / Angel One holdings (CSV or Excel)")
    merged = _merge(rows)
    if not merged:
        raise ImportUserError("No holdings with a positive quantity were found in this file")
    mf_statement = bool(mf_layouts) and all(mf_layouts) and all(r["assetType"] == "mf" for r in merged)
    key = f"{broker}:mf" if mf_statement else f"{broker}:main"
    for i, r in enumerate(merged, start=1):
        r["rowId"] = f"r{i}"
        r["accountKey"] = key
    no_avg = sum(1 for r in merged if r["avgCost"] is None)
    if no_avg:
        warnings.append(f"{no_avg} row(s) have no average price; their cost will be unknown")
    return {"rows": merged, "statementDate": iso(statement_date), "warnings": warnings,
            "mfStatement": mf_statement}


def is_mf_header(row: list[str]) -> bool:
    return any(norm_header(c) in _MF_HEADERS for c in row)


def mf_account_label(broker: str, account_label: str | None) -> str:
    """"Groww MF" by default; a typed name gets " MF" unless it already says so (stays distinct from the
    same person's stocks account, which the same name would otherwise match)."""
    label = (account_label or "").strip()
    if not label:
        return f"{BROKER_NAMES.get(broker, broker.title())} MF"
    if re.search(r"(?i)\b(mf|mutual|funds?)\b", label):
        return label
    return f"{label[:76]} MF"


def broker_to_preview(parsed: dict, broker: str, account_label: str | None) -> dict:
    if parsed.get("mfStatement"):
        account = {"key": f"{broker}:mf", "kind": "mf_folio", "provider": broker,
                   "label": mf_account_label(broker, account_label), "externalRefMasked": None}
    else:
        account = {"key": f"{broker}:main", "kind": "demat", "provider": broker,
                   "label": (account_label or "").strip() or BROKER_NAMES.get(broker, broker.title()),
                   "externalRefMasked": None}
    return {
        "version": PREVIEW_VERSION,
        "source": f"csv_{broker}",
        "fileType": "CSV",
        "statementDate": parsed.get("statementDate"),
        "accounts": [account],
        "rows": parsed["rows"],
        "warnings": list(parsed.get("warnings") or []),
    }


# ---------------------------------------------------------------- reading


def _read_grids(path: Path) -> list[tuple[str, list[list[str]]]]:
    suffix = path.suffix.lower()
    data = path.read_bytes()
    if suffix in (".xlsx", ".xlsm", ".xls") or data[:4] in (b"PK\x03\x04", b"\xd0\xcf\x11\xe0"):
        if data[:4] == b"PK\x03\x04":
            return _read_excel(data, "openpyxl")
        if data[:4] == b"\xd0\xcf\x11\xe0":
            try:
                return _read_excel(data, None)
            except ImportError:
                raise ImportUserError(
                    "Old .xls files are not supported; please re-save it as .xlsx or CSV") from None
        # Many brokers' ".xls" downloads are really HTML or text tables.
        text = _decode(data)
        if "<table" in text.lower():
            return [("", _html_table_rows(text))]
        return [("", _read_csv_text(text))]
    return [("", _read_csv_text(_decode(data)))]


def _read_excel(data: bytes, engine) -> list[tuple[str, list[list[str]]]]:
    import pandas as pd

    try:
        sheets = pd.read_excel(io.BytesIO(data), sheet_name=None, header=None, dtype=object, engine=engine)
    except ImportError:
        raise
    except Exception:  # noqa: BLE001
        raise ImportUserError("Could not open this spreadsheet; is it a valid Excel file?") from None
    out = []
    for name, df in sheets.items():
        grid = [[_cell(v) for v in row] for row in df.itertuples(index=False, name=None)]
        out.append((str(name), grid))
    return out


def _cell(v) -> str:
    if v is None:
        return ""
    if isinstance(v, float):
        if math.isnan(v):
            return ""
        if v.is_integer() and abs(v) < 1e15:
            return str(int(v))
        return format(Decimal(repr(v)), "f")
    return str(v).strip()


def _decode(data: bytes) -> str:
    for enc in ("utf-8-sig", "utf-16", "cp1252", "latin-1"):
        try:
            text = data.decode(enc)
        except UnicodeDecodeError:
            continue
        if enc == "utf-16" and not data[:2] in (b"\xff\xfe", b"\xfe\xff"):
            continue
        return text
    return data.decode("latin-1", errors="replace")


def _read_csv_text(text: str) -> list[list[str]]:
    sample = "\n".join(text.splitlines()[:50])
    delim = ","
    counts = {d: sample.count(d) for d in (",", "\t", ";", "|")}
    best = max(counts, key=counts.get)
    if counts[best] > 0:
        delim = best
    return [[c.strip() for c in row] for row in csv.reader(io.StringIO(text), delimiter=delim)]


def _html_table_rows(text: str) -> list[list[str]]:
    rows = []
    for tr in re.findall(r"(?is)<tr[^>]*>(.*?)</tr>", text):
        cells = re.findall(r"(?is)<t[dh][^>]*>(.*?)</t[dh]>", tr)
        rows.append([re.sub(r"\s+", " ", re.sub(r"(?s)<[^>]+>", "", c)).replace("&amp;", "&").strip()
                     for c in cells])
    return rows


# ---------------------------------------------------------------- header detection


def _match_row(row: list[str]) -> dict[str, int]:
    """field -> column index for a candidate header row (best synonym per field)."""
    best: dict[str, tuple[int, int]] = {}
    for col, cell in enumerate(row):
        h = norm_header(cell)
        if not h:
            continue
        hit = _LOOKUP.get(h)
        if hit is None:
            continue
        field, prio = hit
        if field not in best or prio < best[field][0]:
            best[field] = (prio, col)
    return {f: c for f, (_, c) in best.items()}


def _usable(colmap: dict[str, int]) -> bool:
    return "qty" in colmap and any(k in colmap for k in ("isin", "symbol", "name"))


def _find_header(grid: list[list[str]]) -> tuple[int, dict[str, int]] | None:
    best = None
    for i, row in enumerate(grid[:HEADER_SCAN_ROWS]):
        colmap = _match_row(row)
        if not _usable(colmap):
            continue
        if best is None or len(colmap) > len(best[1]):
            best = (i, colmap)
    return best


def _statement_date(rows: list[list[str]]):
    for row in rows:
        text = " ".join(str(c) for c in row if c)
        m = _AS_ON_RX.search(text)
        if m:
            d = find_date(text[m.end():])
            if d:
                return d
    for row in rows:  # "Statement date: 30-11-2026" style
        text = " ".join(str(c) for c in row if c)
        if re.search(r"(?i)\b(date|statement|holding)", text):
            d = find_date(text)
            if d:
                return d
    return None


# ---------------------------------------------------------------- rows


def _get(row: list[str], colmap: dict[str, int], field: str) -> str:
    c = colmap.get(field)
    if c is None or c >= len(row):
        return ""
    return str(row[c] or "").strip()


def _data_rows(grid, hdr_idx, colmap, sheet_mf: bool, mf_layout: bool = False) -> list[dict]:
    out = []
    section_mf = sheet_mf
    for row in grid[hdr_idx + 1:]:
        cells = [str(c or "").strip() for c in row]
        nonempty = [c for c in cells if c]
        if not nonempty:
            continue
        if _TOTAL_RX.match(nonempty[0]):
            continue
        # A repeated header (e.g. a second section) re-maps the columns.
        again = _match_row(cells)
        if _usable(again) and len(again) >= 2:
            colmap = again
            continue
        if len(nonempty) == 1:  # section label like "Mutual Funds" / "Equity"
            if _MF_SECTION_RX.search(nonempty[0]):
                section_mf = True
            elif _EQ_SECTION_RX.match(nonempty[0]):
                section_mf = False
            continue
        qty = dec(_get(cells, colmap, "qty"))
        if qty is None:
            continue
        for extra in ("qty_pledged_margin", "qty_pledged_loan"):
            q = dec(_get(cells, colmap, extra))
            if q is not None and q > 0:
                qty += q
        if qty <= 0:
            continue
        isin = _get(cells, colmap, "isin").upper().replace(" ", "")
        if not _ISIN_RX.match(isin):
            isin = ""
        symbol, name_fallback = _split_symbol(_get(cells, colmap, "symbol"))
        name = _get(cells, colmap, "name") or name_fallback
        if not isin and not symbol and not name:
            continue
        if any(_TOTAL_RX.match(x) for x in (symbol, name) if x):
            continue
        asset = asset_type_for_isin(isin)
        if asset == "mf" and not section_mf and symbol and " " not in symbol:
            asset = "equity"  # ETF (INF ISIN) traded on the exchange
        if mf_layout and not isin.startswith("INE"):
            asset = "mf"  # MF statement: every row is a fund, even without an ISIN
        if asset != "mf" and not isin and not symbol and name and " " not in name.strip():
            symbol, _ = _split_symbol(name)
        extra = {}
        if asset == "mf":
            extra = {"amc": _get(cells, colmap, "amc") or None,
                     "category": _get(cells, colmap, "sub_category") or _get(cells, colmap, "category") or None}
        out.append({
            **extra,
            "assetType": asset,
            "isin": isin or None,
            "symbol": symbol or None,
            "name": name or symbol or isin,
            "_qty": qty,
            "_avg": dec(_get(cells, colmap, "avg")),
            "_cost": dec(_get(cells, colmap, "cost_total")),
            "_price": dec(_get(cells, colmap, "price")),
            "_value": dec(_get(cells, colmap, "value")),
        })
    return out


_SYMBOL_SUFFIX_WORDS = {"EQ", "BE", "BZ", "SM", "ST", "NSE", "BSE"}


def _split_symbol(raw: str) -> tuple[str, str]:
    """(symbol, name_fallback). Multi-word text in a symbol column is a name, not a ticker."""
    words = (raw or "").strip().upper().split()
    if not words:
        return "", ""
    if len(words) == 2 and words[1] in _SYMBOL_SUFFIX_WORDS:
        words = words[:1]
    if len(words) > 1:
        return "", raw.strip()
    return re.sub(r"[^A-Z0-9&\-_.]", "", words[0]), ""


def _merge(rows: list[dict]) -> list[dict]:
    groups: dict[str, list[dict]] = {}
    for r in rows:
        k = r["isin"] or f"sym:{r['symbol'] or r['name']}"
        groups.setdefault(k, []).append(r)
    out = []
    for grp in groups.values():
        first = grp[0]
        qty = sum((r["_qty"] for r in grp), Decimal(0))
        with_avg = [r for r in grp if r["_avg"] is not None]
        avg = None
        if with_avg:
            wq = sum((r["_qty"] for r in with_avg), Decimal(0))
            avg = sum((r["_qty"] * r["_avg"] for r in with_avg), Decimal(0)) / wq if wq else None
        costs = [r["_cost"] for r in grp if r["_cost"] is not None]
        cost = sum(costs, Decimal(0)) if len(costs) == len(grp) else (avg * qty if avg is not None else None)
        if avg is None and cost is not None and qty:
            avg = cost / qty
        values = [r["_value"] for r in grp if r["_value"] is not None]
        price = next((r["_price"] for r in grp if r["_price"] is not None), None)
        value = sum(values, Decimal(0)) if len(values) == len(grp) else (price * qty if price else None)
        mf_extra = {}
        if first["assetType"] == "mf" and ("amc" in first or "category" in first):
            mf_extra = {"amc": first.get("amc"), "category": first.get("category")}
        out.append({
            **mf_extra,
            "rowId": "",
            "accountKey": "",
            "assetType": first["assetType"],
            "isin": first["isin"],
            "symbol": first["symbol"] or next((r["symbol"] for r in grp if r["symbol"]), None),
            "name": first["name"],
            "instrumentId": None,
            "schemeCode": None,
            "qty": dstr(qty),
            "avgCost": dstr(avg, 4) if avg is not None else None,
            "costTotal": dstr(cost, 2) if cost is not None else None,
            "price": dstr(price),
            "value": dstr(value, 2) if value is not None else None,
            "txns": [],
            "txnsComplete": False,
        })
    return out
