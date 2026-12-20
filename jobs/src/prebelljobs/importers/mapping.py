"""Map preview rows to DB ids (instrument.id / mf_scheme.scheme_code).

Rows that cannot be matched keep instrumentId / schemeCode null (Go marks them 'unmatched').
An INF ISIN can be an exchange-traded ETF (instrument) or a mutual fund (mf_scheme), so each
asset type falls back to the other when its own table has no match.
"""
import re
from typing import Protocol

from . import mf_match

_SUFFIX_RX = re.compile(r"-(EQ|BE|BZ|BL|SM|ST|IL|E1|N\d|GB|GS|RR|IV)$")


class Lookup(Protocol):
    def instrument_by_isin(self, isin: str) -> int | None: ...
    def instrument_by_symbol(self, sym: str) -> int | None: ...
    def scheme_by_amfi(self, code: int) -> int | None: ...
    def scheme_by_isin(self, isin: str) -> int | None: ...
    def schemes_by_name(self, base: str, plan: str | None, option: str | None) -> list[dict]: ...


def symbol_candidates(sym: str | None) -> list[str]:
    s = (sym or "").strip().upper()
    if not s:
        return []
    out = [s]
    stripped = _SUFFIX_RX.sub("", s)
    if stripped != s:
        out.append(stripped)
    for suf in (".NS", ".BO"):
        if s.endswith(suf):
            out.append(s[: -len(suf)])
    return out


def _instrument(row: dict, lookup: Lookup) -> int | None:
    if row.get("isin"):
        iid = lookup.instrument_by_isin(row["isin"])
        if iid is not None:
            return iid
    for sym in symbol_candidates(row.get("symbol")):
        iid = lookup.instrument_by_symbol(sym)
        if iid is not None:
            return iid
    return None


def _scheme(row: dict, lookup: Lookup) -> int | None:
    code = row.get("schemeCode")
    if code is not None:
        try:
            found = lookup.scheme_by_amfi(int(code))
        except (TypeError, ValueError):
            found = None
        if found is not None:
            return found
    if row.get("isin"):
        return lookup.scheme_by_isin(row["isin"])
    return None


def _scheme_by_name(row: dict, lookup: Lookup) -> None:
    """Name-only fund (no ISIN / AMFI code, e.g. Groww's MF statement): see mf_match."""
    q = mf_match.query_for(row)
    if not q["base"]:
        return
    strict = lookup.schemes_by_name(q["base"], q["plan"], q["option"])
    found = mf_match.match(row, strict)
    if found["schemeCode"] is None and (q["plan"] or q["option"]):
        found = mf_match.match(row, strict, loose=lookup.schemes_by_name(q["base"], None, None))
    row["schemeCode"] = found["schemeCode"]
    row["schemeName"] = found["schemeName"]
    row["matchScore"] = found["matchScore"]
    row["candidates"] = found["candidates"]


def map_rows(rows: list[dict], lookup: Lookup) -> list[dict]:
    """Fill instrumentId / schemeCode in place (and fix assetType for ETFs vs funds). Returns rows."""
    for row in rows:
        isin = (row.get("isin") or "").upper()
        if row.get("assetType") == "mf":
            code = _scheme(row, lookup)
            row["schemeCode"] = code
            row["instrumentId"] = None
            if code is None and isin:
                iid = lookup.instrument_by_isin(isin)
                if iid is not None:  # exchange-traded fund held in demat
                    row["assetType"], row["instrumentId"] = "equity", iid
            if row["schemeCode"] is None and row["instrumentId"] is None and not isin and row.get("name"):
                _scheme_by_name(row, lookup)
        else:
            iid = _instrument(row, lookup)
            row["instrumentId"] = iid
            row["schemeCode"] = None
            if iid is None and isin.startswith("INF"):
                code = lookup.scheme_by_isin(isin)
                if code is not None:
                    row["assetType"], row["schemeCode"] = "mf", code
    return rows


class FakeLookup:
    """In-memory lookup for tests."""

    def __init__(self, instruments=None, schemes=None, named=None):
        # instruments: [(id, isin, symbol)], schemes: [(code, isin_growth, isin_reinvest)],
        # named: mf_scheme rows as dicts (schemeCode, name, amc, category, plan, optionType, latestNav, ...)
        self.instruments = list(instruments or [])
        self.schemes = list(schemes or [])
        self.named = list(named or [])

    def instrument_by_isin(self, isin):
        return next((i for i, isn, _ in self.instruments if isn and isn == isin.upper()), None)

    def instrument_by_symbol(self, sym):
        return next((i for i, _, s in self.instruments if s and s.upper() == sym.upper()), None)

    def scheme_by_amfi(self, code):
        return next((c for c, _, _ in self.schemes if c == code), None)

    def scheme_by_isin(self, isin):
        isin = isin.upper()
        return next((c for c, g, r in self.schemes if isin in (g, r)), None)

    def schemes_by_name(self, base, plan, option):
        return [s for s in self.named
                if (plan is None or s.get("plan") == plan) and mf_match.option_compatible(option, s.get("optionType"))
                and mf_match.similarity(base, mf_match.normalise(s["name"])) >= 0.2]


class DbLookup:
    """Lookup against instrument / mf_scheme, cached per job."""

    def __init__(self, conn):
        self.conn = conn
        self._cache: dict[tuple, int | None] = {}

    def _one(self, key: tuple, sql: str, params: tuple):
        if key not in self._cache:
            r = self.conn.execute(sql, params).fetchone()
            self._cache[key] = r[0] if r else None
        return self._cache[key]

    def instrument_by_isin(self, isin):
        return self._one(("ii", isin.upper()),
                         "select id from instrument where isin = %s and kind <> 'index' "
                         "order by is_active desc limit 1", (isin.upper(),))

    def instrument_by_symbol(self, sym):
        return self._one(("is", sym.upper()),
                         "select id from instrument where upper(nse_symbol) = %s and kind <> 'index' "
                         "order by is_active desc limit 1", (sym.upper(),))

    def scheme_by_amfi(self, code):
        return self._one(("sa", int(code)), "select scheme_code from mf_scheme where scheme_code = %s",
                         (int(code),))

    def schemes_by_name(self, base, plan, option):
        """Candidate schemes for a name-only fund: same plan, compatible option, trigram-similar name."""
        key = ("sn", base, plan, option)
        if key not in self._cache:
            rows = self.conn.execute(
                "select scheme_code, name, amc, category, plan, option_type, latest_nav, latest_nav_date "
                "from mf_scheme "
                "where is_active "
                "  and (%(plan)s::text is null or plan = %(plan)s) "
                "  and (%(opt)s::text is null or option_type is null or option_type = %(opt)s "
                "       or (%(opt)s = 'idcw' and option_type = 'idcw_reinvest')) "
                "  and (name %% %(q)s or word_similarity(%(q)s, name) >= 0.6) "
                "order by similarity(name, %(q)s) desc, latest_nav_date desc nulls last "
                "limit 40",
                {"q": base, "plan": plan, "opt": option},
            ).fetchall()
            self._cache[key] = [
                {"schemeCode": r[0], "name": r[1], "amc": r[2], "category": r[3], "plan": r[4],
                 "optionType": r[5], "latestNav": r[6], "latestNavDate": r[7]}
                for r in rows
            ]
        return self._cache[key]

    def scheme_by_isin(self, isin):
        return self._one(("si", isin.upper()),
                         "select scheme_code from mf_scheme where isin_growth = %s or isin_reinvest = %s "
                         "order by is_active desc limit 1", (isin.upper(), isin.upper()))
