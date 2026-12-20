"""`instrument_master`: all NSE equities (main board + SME) and ETFs, plus tracked indices → instrument.

Sources (nsearchives.nseindia.com, one request each, cached under var/raw/nse_lists/<date>/):
  EQUITY_L.csv, SME_EQUITY_L.csv, eq_etfseclist.csv, ind_nifty500list.csv (+ sector),
  ind_nifty100list / ind_niftymidcap150list / ind_niftysmallcap250list (market-cap bucket).
Optional: Angel One scrip master → instrument.angel_token (only when ANGEL_API_KEY is set).
"""
from __future__ import annotations

import json
import logging
import os
from datetime import datetime

from ..adapters import nse
from ..common.config import IST
from ..common.db import connect
from ..common.fetch import NseSession, client, get
from ..common.rawstore import cached, save_raw
from ..registry import job

log = logging.getLogger(__name__)

LISTS = {
    "EQUITY_L.csv": "/content/equities/EQUITY_L.csv",
    "SME_EQUITY_L.csv": "/emerge/corporates/content/SME_EQUITY_L.csv",
    "eq_etfseclist.csv": "/content/equities/eq_etfseclist.csv",
    "ind_nifty500list.csv": "/content/indices/ind_nifty500list.csv",
    "ind_nifty100list.csv": "/content/indices/ind_nifty100list.csv",
    "ind_niftymidcap150list.csv": "/content/indices/ind_niftymidcap150list.csv",
    "ind_niftysmallcap250list.csv": "/content/indices/ind_niftysmallcap250list.csv",
}
ANGEL_SCRIP_MASTER = "https://margincalculator.angelbroking.com/OpenAPI_File/files/OpenAPIScripMaster.json"


def _fetch_lists(conn) -> dict[str, bytes]:
    today = datetime.now(IST).date()
    files: dict[str, bytes] = {}
    with NseSession() as s:
        for name, path in LISTS.items():
            data = cached("nse_lists", today, name)
            if data is None:
                try:
                    r = s.archive(path, ok_404=True)
                except Exception as exc:  # noqa: BLE001 — optional lists must not fail the job
                    log.warning("could not fetch %s: %s", name, exc)
                    r = None
                if r is None:
                    continue
                data = r.content
                save_raw(conn, "nse_lists", today, name, data)
            files[name] = data
    return files


def _upsert_securities(conn, rows: list[tuple[str, str, str, str, str]]) -> int:
    """rows: (isin, symbol, name, series, kind). Upsert by ISIN; a symbol re-used by a new ISIN moves over."""
    conn.execute("""create temp table stage_instr (isin text primary key, symbol text, name text,
                    series text, kind text) on commit drop""")
    with conn.cursor().copy("copy stage_instr (isin, symbol, name, series, kind) from stdin") as cp:
        for r in rows:
            cp.write_row(r)
    conn.execute("""update instrument i set nse_symbol = null
                    from stage_instr s where i.nse_symbol = s.symbol and i.isin is distinct from s.isin""")
    cur = conn.execute("""
        insert into instrument (isin, nse_symbol, name, kind, series, yahoo_symbol, is_active)
        select isin, symbol, name, kind, series, symbol || '.NS', true from stage_instr
        on conflict (isin) do update set
          nse_symbol = excluded.nse_symbol, name = excluded.name, series = excluded.series,
          kind = case when instrument.kind in ('sgb','reit','invit') then instrument.kind else excluded.kind end,
          yahoo_symbol = excluded.yahoo_symbol, is_active = true
        where (instrument.nse_symbol, instrument.name, instrument.series, instrument.is_active)
              is distinct from (excluded.nse_symbol, excluded.name, excluded.series, true)""")
    n = cur.rowcount
    conn.execute("""update instrument set is_active = false
                    where kind in ('stock','etf') and is_active
                      and isin not in (select isin from stage_instr)""")
    return n


def _upsert_indices(conn) -> int:
    n = 0
    for d in nse.INDEX_DEFS:
        cur = conn.execute("""
            insert into instrument (nse_symbol, name, kind, index_code, yahoo_symbol, is_active)
            values (%s, %s, 'index', %s, %s, true)
            on conflict (index_code) do update set nse_symbol = excluded.nse_symbol, name = excluded.name,
              yahoo_symbol = excluded.yahoo_symbol, is_active = true""",
                           (d["symbol"], d["name"], d["code"], d["yahoo"]))
        n += cur.rowcount
    return n


def _apply_index_membership(conn, files: dict[str, bytes]) -> dict[str, int]:
    out = {}
    if "ind_nifty500list.csv" in files:
        cons = nse.parse_index_constituents(files["ind_nifty500list.csv"])
        isins = [c.isin for c in cons if c.isin]
        conn.execute("update instrument set is_nifty500 = (isin = any(%s)) where kind = 'stock'", (isins,))
        for c in cons:
            conn.execute("update instrument set sector = %s where isin = %s and sector is distinct from %s",
                         (c.industry or None, c.isin, c.industry or None))
        out["nifty500"] = len(isins)
    buckets = [("ind_nifty100list.csv", "large"), ("ind_niftymidcap150list.csv", "mid"),
               ("ind_niftysmallcap250list.csv", "small")]
    if all(f in files for f, _ in buckets):
        conn.execute("update instrument set mcap_bucket = null where kind = 'stock'")
        for f, bucket in buckets:
            isins = [c.isin for c in nse.parse_index_constituents(files[f]) if c.isin]
            conn.execute("update instrument set mcap_bucket = %s where isin = any(%s)", (bucket, isins))
            out[bucket] = len(isins)
    return out


def _angel_tokens(conn) -> int:
    """Map NSE equity/index symbols to Angel One symbol tokens (needed only for live quotes)."""
    if not os.environ.get("ANGEL_API_KEY"):
        return 0
    with client(timeout=120) as c:
        data = get(c, ANGEL_SCRIP_MASTER).content
    scrips = json.loads(data)
    eq = {}
    idx = {}
    for s in scrips:
        exch, sym, tok = s.get("exch_seg"), s.get("symbol", ""), s.get("token")
        if exch == "NSE" and sym.endswith("-EQ"):
            eq[sym[:-3]] = tok
        elif s.get("instrumenttype") == "AMXIDX" and exch in ("NSE", "BSE"):
            idx[(exch, s.get("name", "").upper())] = tok
    n = 0
    for sym, tok in eq.items():
        n += conn.execute("update instrument set angel_token = %s where nse_symbol = %s and kind in ('stock','etf')"
                          " and angel_token is distinct from %s", (tok, sym, tok)).rowcount
    for d in nse.INDEX_DEFS:
        exch = "BSE" if d["code"] == "SENSEX" else "NSE"
        tok = idx.get((exch, d["symbol"].upper())) or idx.get((exch, d["name"].upper()))
        if tok:  # "BSE:<token>" tells the Go client which exchange to query
            conn.execute("update instrument set angel_token = %s where index_code = %s",
                         (f"{exch}:{tok}" if exch == "BSE" else tok, d["code"]))
            n += 1
    return n


@job("instrument_master")
def instrument_master():
    with connect() as conn:
        files = _fetch_lists(conn)
        if "EQUITY_L.csv" not in files or "eq_etfseclist.csv" not in files:
            raise RuntimeError("NSE equity / ETF lists not available")
        rows: dict[str, tuple[str, str, str, str, str]] = {}
        for f in ("EQUITY_L.csv", "SME_EQUITY_L.csv"):
            if f in files:
                for e in nse.parse_equity_list(files[f]):
                    rows.setdefault(e.isin, (e.isin, e.symbol, e.name, e.series, "stock"))
        # ETF names: prefer the AMFI scheme name when the ETF's ISIN is in mf_scheme.
        amfi = dict(conn.execute("""select isin_growth, name from mf_scheme where isin_growth like 'INF%'""").fetchall())
        for e in nse.parse_etf_list(files["eq_etfseclist.csv"]):
            rows[e.isin] = (e.isin, e.symbol, amfi.get(e.isin, e.name), e.series, "etf")
        changed = _upsert_securities(conn, list(rows.values()))
        idx = _upsert_indices(conn)
        membership = _apply_index_membership(conn, files)
        try:
            tokens = _angel_tokens(conn)
        except Exception as exc:  # noqa: BLE001 — optional
            log.warning("angel tokens skipped: %s", exc)
            tokens = 0
        conn.commit()
        counts = dict(conn.execute("select kind, count(*) from instrument where is_active group by kind").fetchall())
    return changed + idx, {"securities": len(rows), "changed": changed, "by_kind": counts, **membership,
                           "angel_tokens": tokens, "lists": sorted(files)}
