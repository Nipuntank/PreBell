"""CAS PDF (CAMS / KFintech / NSDL / CDSL) -> preview JSON.

`cas_to_preview` is pure: it takes casparser's output as a plain dict
(`model.model_dump(mode="json", by_alias=True)`) and never copies investor name, PAN, email,
address, mobile, full folio / DP / client ids or PRAN into the result.
"""
import hashlib
import re
from collections import Counter
from decimal import Decimal
from typing import Any

from .util import PREVIEW_VERSION, ImportUserError, dec, dstr, iso, last4, mask, parse_date

_TXN_KIND = {
    "PURCHASE": "buy",
    "PURCHASE_SIP": "sip",
    "REDEMPTION": "redeem",
    "SWITCH_IN": "switch_in",
    "SWITCH_IN_MERGER": "switch_in",
    "SWITCH_OUT": "switch_out",
    "SWITCH_OUT_MERGER": "switch_out",
    "DIVIDEND_PAYOUT": "dividend",
    "DIVIDEND_REINVEST": "buy",
    "GIFT_IN": "buy",
    "GIFT_OUT": "redeem",
}
_SKIP_TXN = {"STT_TAX", "STAMP_DUTY_TAX", "TDS_TAX", "MISC", "SEGREGATION", "UNKNOWN"}
WHAT_TO_UPLOAD = (
    "Download your CAS from CAMS/KFintech (mailbackservices) or NSDL/CDSL, or upload the Groww "
    "Mutual Funds holdings statement (xlsx) as \"Groww holdings statement\"")
_UNITS_TOL = Decimal("0.001")


def parse_cas_pdf(path, password: str | None) -> dict:
    """Parse a CAS PDF with casparser and return its output as a plain dict.

    Raises ImportUserError with a friendly message on a wrong password / unreadable file.
    The password is never included in any message.
    """
    import casparser
    from casparser.exceptions import CASParseError, IncorrectPasswordError

    try:
        data = casparser.read_cas_pdf(str(path), password or "")
    except IncorrectPasswordError:
        if not password:
            raise ImportUserError("This PDF is password protected; please enter the CAS password") from None
        raise ImportUserError("Wrong PDF password") from None
    except CASParseError as exc:
        msg = str(exc).lower()
        if "password" in msg:
            raise ImportUserError("Wrong PDF password") from None
        if "issuer" in msg:
            raise ImportUserError(
                f"Not a supported CAS statement (expected CAMS, KFintech, NSDL or CDSL). {WHAT_TO_UPLOAD}.") from None
        raise ImportUserError(f"Could not read this CAS statement. {WHAT_TO_UPLOAD}.") from None
    except Exception as exc:  # noqa: BLE001 — pdfium / parser internals; message may hold file content
        raise ImportUserError(f"Could not read this PDF ({type(exc).__name__}). {WHAT_TO_UPLOAD}.") from None
    if hasattr(data, "model_dump"):
        return data.model_dump(mode="json", by_alias=True)
    return data


def cas_to_preview(data: dict) -> dict:
    """casparser dict (CASData or NSDLCASData shape) -> preview contract."""
    file_type = str(data.get("file_type") or "").upper()
    period = data.get("statement_period") or {}
    statement_date = iso(parse_date(period.get("to")))
    if "accounts" in data:
        accounts, rows, warnings = _depository(data, file_type)
    else:
        accounts, rows, warnings = _rta(data, file_type)
    for i, r in enumerate(rows, start=1):
        r["rowId"] = f"r{i}"
    n_warn = len(data.get("parse_warnings") or [])
    if n_warn:
        # casparser's own warning text can quote folio labels; summarise instead of copying.
        warnings.append(
            f"{n_warn} scheme(s) had transaction/balance mismatches in the statement; "
            "their transaction history may be incomplete")
    return {
        "version": PREVIEW_VERSION,
        "source": "cas_pdf",
        "fileType": file_type or "CAMS",
        "statementDate": statement_date,
        "accounts": accounts,
        "rows": rows,
        "warnings": warnings,
    }


# ---------------------------------------------------------------- NSDL / CDSL


def _depository(data: dict, file_type: str):
    default_provider = "cdsl" if file_type == "CDSL" else "nsdl"
    accounts: list[dict] = []
    rows: list[dict] = []
    warnings: list[str] = []
    keys: dict[str, str] = {}  # raw ref -> key
    bonds = 0

    def account_key(provider: str, kind: str, ref: str, label_prefix: str) -> str:
        raw = f"{provider}|{kind}|{ref}"
        if raw in keys:
            return keys[raw]
        base = f"{provider}:{'mf-' if kind == 'mf_folio' else ''}{last4(ref)}"
        key, n = base, 1
        while any(a["key"] == key for a in accounts):
            n += 1
            key = f"{base}-{n}"
        keys[raw] = key
        accounts.append({
            "key": key, "kind": kind, "provider": provider,
            "label": f"{label_prefix} …{last4(ref)}", "externalRefMasked": mask(ref),
        })
        return key

    for acc in data.get("accounts") or []:
        acc_type = str(acc.get("type") or "")
        bonds += len(acc.get("bonds") or [])
        t = acc_type.upper()
        provider = "cdsl" if t.startswith("CDSL") else "nsdl" if t.startswith("NSDL") else default_provider
        is_mf_folios = "MUTUAL FUND" in t and "DEMAT" not in t
        demat_key = None
        if not is_mf_folios and (acc.get("equities") or acc.get("mutual_funds")):
            ref = f"{acc.get('dp_id') or ''}{acc.get('client_id') or ''}"
            demat_key = account_key(provider, "demat", ref, f"{provider.upper()} demat")

        for eq in acc.get("equities") or []:
            qty = dec(eq.get("num_shares"))
            if qty is None or qty <= 0:
                continue
            rows.append(_row(
                demat_key, "equity", eq.get("isin"), eq.get("symbol"), eq.get("name"),
                qty=qty, price=dec(eq.get("price")), value=dec(eq.get("value")),
            ))
        for mf in acc.get("mutual_funds") or []:
            qty = dec(mf.get("balance"))
            if qty is None or qty <= 0:
                continue
            if is_mf_folios:
                key = account_key(provider, "mf_folio", mf.get("folio") or mf.get("isin") or "", "MF folio")
            else:
                key = demat_key
            rows.append(_row(
                key, "mf", mf.get("isin"), None, mf.get("name"),
                qty=qty, price=dec(mf.get("nav")), value=dec(mf.get("value")),
                avg=dec(mf.get("avg_cost")), cost=dec(mf.get("total_cost")),
                scheme_code=_amfi(mf.get("amfi")),
            ))
    if bonds:
        warnings.append(f"Skipped {bonds} bond holding(s); bonds are not supported yet")
    nps = data.get("nps") or {}
    if nps:
        warnings.append(f"Skipped NPS holdings ({len(nps.get('schemes') or [])} scheme(s)); "
                        "NPS is not supported yet")
    return accounts, rows, warnings


# ---------------------------------------------------------------- CAMS / KFintech


def _rta(data: dict, file_type: str):
    accounts: list[dict] = []
    rows: list[dict] = []
    warnings: list[str] = []
    keys: dict[str, str] = {}
    incomplete = 0

    for folio in data.get("folios") or []:
        folio_no = str(folio.get("folio") or "")
        schemes = folio.get("schemes") or []
        provider = _provider(schemes, file_type)
        key = keys.get(f"{provider}|{folio_no}")
        if key is None and any(_include_scheme(s) for s in schemes):
            base = f"{provider}:{last4(folio_no)}"
            key, n = base, 1
            while any(a["key"] == key for a in accounts):
                n += 1
                key = f"{base}-{n}"
            keys[f"{provider}|{folio_no}"] = key
            accounts.append({
                "key": key, "kind": "mf_folio", "provider": provider,
                "label": f"{_amc_short(folio.get('amc'))} folio …{last4(folio_no)}",
                "externalRefMasked": mask(folio_no),
            })
        for s in schemes:
            if not _include_scheme(s):
                continue
            close = dec(s.get("close")) or Decimal(0)
            val = s.get("valuation") or {}
            cost = dec(val.get("cost"))
            avg = (cost / close) if (cost is not None and close > 0) else None
            txns = _txns(folio_no, s)
            opening = dec(s.get("open")) or Decimal(0)
            signed = sum((dec(t.get("units")) or Decimal(0) for t in s.get("transactions") or []), Decimal(0))
            complete = opening == 0 and abs(signed - close) < _UNITS_TOL
            if not complete:
                incomplete += 1
            row = _row(
                key, "mf", s.get("isin"), None, s.get("scheme"),
                qty=close, price=dec(val.get("nav")), value=dec(val.get("value")),
                avg=avg, cost=cost, scheme_code=_amfi(s.get("amfi")),
            )
            row["qty"] = dstr(close)
            row["txns"] = txns
            row["txnsComplete"] = complete
            rows.append(row)
    if incomplete:
        warnings.append(
            f"{incomplete} scheme(s) have history before this statement's period; "
            "only their current holdings will be imported")
    return accounts, rows, warnings


def _include_scheme(s: dict) -> bool:
    close = dec(s.get("close")) or Decimal(0)
    return close > 0 or (close == 0 and bool(s.get("transactions")))


def _txns(folio_no: str, s: dict) -> list[dict]:
    isin = s.get("isin") or ""
    out: list[dict] = []
    seen: Counter = Counter()
    for t in s.get("transactions") or []:
        ttype = str(t.get("type") or "UNKNOWN").upper()
        units = dec(t.get("units"))
        amount = dec(t.get("amount"))
        nav = dec(t.get("nav"))
        tdate = iso(parse_date(t.get("date")))
        if ttype == "STAMP_DUTY_TAX":
            # Fold stamp duty into the purchase it belongs to (same day, just before it).
            if out and amount is not None and out[-1]["kind"] in ("buy", "sip", "switch_in") \
                    and out[-1]["date"] == tdate and out[-1]["amount"] is not None:
                out[-1]["amount"] = dstr(dec(out[-1]["amount"]) + abs(amount))
            continue
        if ttype in _SKIP_TXN or tdate is None:
            continue
        if ttype == "REVERSAL":
            if units is None:
                continue
            kind = "redeem" if units < 0 else "buy"
        else:
            kind = _TXN_KIND.get(ttype)
            if kind is None:
                continue
        if kind == "dividend":
            qty = Decimal(0)
        elif units is None:
            continue
        else:
            qty = abs(units)
        ident = (folio_no, isin, tdate, ttype, dstr(units), dstr(amount))
        seq = seen[ident]
        seen[ident] += 1
        ext = hashlib.sha1("|".join([*(x or "" for x in ident), str(seq)]).encode()).hexdigest()
        out.append({
            "date": tdate,
            "kind": kind,
            "qty": dstr(qty),
            "price": dstr(nav),
            "amount": dstr(abs(amount)) if amount is not None else None,
            "externalId": ext,
        })
    return out


def _provider(schemes: list[dict], file_type: str) -> str:
    for s in schemes:
        rta = str(s.get("rta") or "").lower()
        if "kfin" in rta or "karvy" in rta:
            return "kfintech"
        if "cams" in rta:
            return "cams"
    return "kfintech" if file_type == "KFINTECH" else "cams"


def _amc_short(amc: str | None) -> str:
    s = str(amc or "").strip()
    s = re.sub(r"(?i)\b(mutual\s+fund|asset\s+management\s+(company|co\.?)(\s+(pvt\.?|private))?"
               r"(\s+(ltd\.?|limited))?|amc|ltd\.?|limited)\b", "", s)
    s = re.sub(r"\s+", " ", s).strip(" -,")
    return s or "MF"


def _amfi(v: Any) -> int | None:
    try:
        return int(str(v).strip()) if v not in (None, "") else None
    except ValueError:
        return None


def _row(account_key, asset_type, isin, symbol, name, *, qty, price=None, value=None,
         avg=None, cost=None, scheme_code=None) -> dict:
    if cost is None and avg is not None and qty:
        cost = avg * qty
    return {
        "rowId": "",
        "accountKey": account_key,
        "assetType": asset_type,
        "isin": (isin or None) and str(isin).strip().upper(),
        "symbol": symbol or None,
        "name": (name or "").strip() or (isin or ""),
        "instrumentId": None,
        "schemeCode": scheme_code,
        "qty": dstr(qty),
        "avgCost": dstr(avg, 4) if avg is not None else None,
        "costTotal": dstr(cost, 2) if cost is not None else None,
        "price": dstr(price),
        "value": dstr(value),
        "txns": [],
        "txnsComplete": False,
    }
