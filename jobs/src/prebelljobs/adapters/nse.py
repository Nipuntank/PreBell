"""Parsers for NSE public files (pure functions — unit-tested with fixtures under tests/fixtures)."""
from __future__ import annotations

import csv
import io
import json
import zipfile
from dataclasses import dataclass
from datetime import date, datetime
from decimal import Decimal, InvalidOperation

# Indices we track: NSE index name in ind_close_all → (index_code, instrument symbol/name, yahoo symbol)
INDEX_DEFS: list[dict[str, str]] = [
    {"code": "NIFTY50", "symbol": "NIFTY 50", "name": "Nifty 50", "nse_name": "Nifty 50", "yahoo": "^NSEI"},
    {"code": "SENSEX", "symbol": "SENSEX", "name": "BSE Sensex", "nse_name": "", "yahoo": "^BSESN"},
    {"code": "BANKNIFTY", "symbol": "NIFTY BANK", "name": "Nifty Bank", "nse_name": "Nifty Bank",
     "yahoo": "^NSEBANK"},
    {"code": "NIFTYMIDCAP100", "symbol": "NIFTY MIDCAP 100", "name": "Nifty Midcap 100",
     "nse_name": "NIFTY Midcap 100", "yahoo": "NIFTY_MIDCAP_100.NS"},
    {"code": "NIFTYSMALLCAP100", "symbol": "NIFTY SMALLCAP 100", "name": "Nifty Smallcap 100",
     "nse_name": "NIFTY Smallcap 100", "yahoo": "^CNXSC"},
    {"code": "INDIAVIX", "symbol": "INDIA VIX", "name": "India VIX", "nse_name": "India VIX",
     "yahoo": "^INDIAVIX"},
    {"code": "NIFTY500", "symbol": "NIFTY 500", "name": "Nifty 500", "nse_name": "Nifty 500", "yahoo": "^CRSLDX"},
]


def dec(v: str | None) -> Decimal | None:
    if v is None:
        return None
    v = v.strip().replace(",", "")
    if v in ("", "-", "NA", "N.A.", "nan"):
        return None
    try:
        return Decimal(v)
    except InvalidOperation:
        return None


def _rows(data: bytes) -> list[dict[str, str]]:
    text = data.decode("utf-8-sig", errors="replace")
    rdr = csv.DictReader(io.StringIO(text))
    return [{(k or "").strip(): (v or "").strip() for k, v in r.items()} for r in rdr]


@dataclass
class EquityRow:
    symbol: str
    name: str
    series: str
    isin: str


def parse_equity_list(data: bytes) -> list[EquityRow]:
    """EQUITY_L.csv / SME_EQUITY_L.csv: SYMBOL, NAME OF COMPANY, SERIES, ..., ISIN NUMBER."""
    out = []
    for r in _rows(data):
        r = {k.replace("_", " "): v for k, v in r.items()}  # SME list uses NAME_OF_COMPANY, ISIN_NUMBER
        isin = r.get("ISIN NUMBER", "")
        if not r.get("SYMBOL") or not isin:
            continue
        out.append(EquityRow(r["SYMBOL"], r.get("NAME OF COMPANY", r["SYMBOL"]), r.get("SERIES", ""), isin))
    return out


def parse_etf_list(data: bytes) -> list[EquityRow]:
    """eq_etfseclist.csv: Symbol, Underlying Asset, SecurityName, ..., ISINNumber."""
    out = []
    for r in _rows(data):
        if not r.get("Symbol") or not r.get("ISINNumber"):
            continue
        underlying = r.get("Underlying Asset", "")
        name = underlying if "etf" in underlying.lower() else f"{r['Symbol']} ETF ({underlying})"
        out.append(EquityRow(r["Symbol"], name, "EQ", r["ISINNumber"]))
    return out


@dataclass
class ConstituentRow:
    symbol: str
    isin: str
    name: str
    industry: str


def parse_index_constituents(data: bytes) -> list[ConstituentRow]:
    """ind_nifty500list.csv: Company Name, Industry, Symbol, Series, ISIN Code."""
    return [
        ConstituentRow(r["Symbol"], r.get("ISIN Code", ""), r.get("Company Name", ""), r.get("Industry", ""))
        for r in _rows(data)
        if r.get("Symbol")
    ]


@dataclass
class BhavRow:
    trade_date: date
    isin: str
    symbol: str
    series: str
    name: str
    open: Decimal | None
    high: Decimal | None
    low: Decimal | None
    close: Decimal
    prev_close: Decimal | None
    volume: int | None


def parse_udiff_bhavcopy(data: bytes) -> list[BhavRow]:
    """NSE CM UDiFF bhavcopy (BhavCopy_NSE_CM_0_0_0_YYYYMMDD_F_0000.csv[.zip]), format since July 2024."""
    if data[:2] == b"PK":
        with zipfile.ZipFile(io.BytesIO(data)) as z:
            name = next(n for n in z.namelist() if n.lower().endswith(".csv"))
            data = z.read(name)
    out = []
    for r in _rows(data):
        close = dec(r.get("ClsPric"))
        if close is None or not r.get("ISIN"):
            continue
        vol = dec(r.get("TtlTradgVol"))
        out.append(BhavRow(
            trade_date=date.fromisoformat(r["TradDt"]),
            isin=r["ISIN"], symbol=r.get("TckrSymb", ""), series=r.get("SctySrs", ""),
            name=r.get("FinInstrmNm", ""),
            open=dec(r.get("OpnPric")), high=dec(r.get("HghPric")), low=dec(r.get("LwPric")),
            close=close, prev_close=dec(r.get("PrvsClsgPric")),
            volume=int(vol) if vol is not None else None,
        ))
    return out


def parse_sec_bhavdata_delivery(data: bytes) -> dict[tuple[str, str], Decimal]:
    """sec_bhavdata_full_DDMMYYYY.csv → {(symbol, series): delivery %}."""
    out = {}
    for r in _rows(data):
        pct = dec(r.get("DELIV_PER"))
        if pct is not None and r.get("SYMBOL"):
            out[(r["SYMBOL"], r.get("SERIES", ""))] = pct
    return out


@dataclass
class IndexClose:
    nse_name: str
    trade_date: date
    open: Decimal | None
    high: Decimal | None
    low: Decimal | None
    close: Decimal
    change_pct: Decimal | None


def parse_ind_close_all(data: bytes) -> list[IndexClose]:
    """ind_close_all_DDMMYYYY.csv: Index Name, Index Date (dd-mm-yyyy), Open/High/Low/Closing Index Value, Change(%)."""
    out = []
    for r in _rows(data):
        close = dec(r.get("Closing Index Value"))
        if close is None:
            continue
        out.append(IndexClose(
            nse_name=r["Index Name"],
            trade_date=datetime.strptime(r["Index Date"], "%d-%m-%Y").date(),
            open=dec(r.get("Open Index Value")), high=dec(r.get("High Index Value")),
            low=dec(r.get("Low Index Value")), close=close, change_pct=dec(r.get("Change(%)")),
        ))
    return out


@dataclass
class Holiday:
    holiday_date: date
    description: str


def parse_holidays(data: bytes | str, segment_key: str = "CM") -> list[Holiday]:
    """/api/holiday-master?type=trading → {"CM": [{"tradingDate": "26-Jan-2026", "description": ...}]}."""
    d = json.loads(data)
    out = []
    for h in d.get(segment_key, []):
        desc = (h.get("description") or "").strip()
        # A trailing '*' marks the Diwali day when NSE later notifies a Muhurat session; the regular
        # session is still closed, so it stays a holiday.
        out.append(Holiday(datetime.strptime(h["tradingDate"], "%d-%b-%Y").date(), desc.rstrip("*").strip()))
    return out


@dataclass
class FiiDii:
    trade_date: date
    fii_buy: Decimal | None
    fii_sell: Decimal | None
    fii_net: Decimal | None
    dii_buy: Decimal | None
    dii_sell: Decimal | None
    dii_net: Decimal | None


def parse_fiidii(data: bytes | str) -> FiiDii | None:
    """/api/fiidiiTradeReact → [{"category":"DII"|"FII/FPI","date":"30-Nov-2026","buyValue",...}] (₹ crore)."""
    rows = json.loads(data)
    by = {}
    for r in rows:
        cat = (r.get("category") or "").upper()
        key = "fii" if cat.startswith("FII") else "dii" if cat.startswith("DII") else None
        if key:
            by[key] = r
    if not by:
        return None
    d = next(iter(by.values()))["date"]
    f, di = by.get("fii", {}), by.get("dii", {})
    return FiiDii(
        trade_date=datetime.strptime(d, "%d-%b-%Y").date(),
        fii_buy=dec(f.get("buyValue")), fii_sell=dec(f.get("sellValue")), fii_net=dec(f.get("netValue")),
        dii_buy=dec(di.get("buyValue")), dii_sell=dec(di.get("sellValue")), dii_net=dec(di.get("netValue")),
    )


def kind_for_series(series: str) -> str | None:
    """Bhavcopy series → instrument.kind for securities missing from the equity lists."""
    return {"GB": "sgb", "RR": "reit", "IV": "invit"}.get(series)
