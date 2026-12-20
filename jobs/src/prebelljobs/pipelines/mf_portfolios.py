"""`mf_portfolios` (monthly, 12th): AMC monthly portfolio disclosures → mf_holding (look-through).

There is no free consolidated source (AMFI's Portfolio Disclosure page only links to each AMC's site),
so each supported AMC has an adapter in adapters/amc_portfolios.py that discovers that month's file(s).
Only schemes in tracked_scheme (held or starred) are written, plus any passed via --scheme-codes;
--all writes every scheme of every supported AMC (testing).

Args (via JOB_ARGS):
  --month YYYY-MM          portfolio month (default: previous month, falling back one more month per AMC)
  --scheme-codes a,b,...   also load these schemes (and their sibling plans/options)
  --all                    every mapped scheme of the supported AMCs
  --amc ppfas,sbi,...      limit to these adapters
  --file axis=<url|path>   supply a file for an AMC whose URL cannot be discovered (axis, bandhan; repeatable)

Retention (§17.3): rows older than 12 months, and rows of schemes no longer tracked (and not loaded in
this run), are deleted.
"""
from __future__ import annotations

import argparse
import logging
import re
from collections import defaultdict
from datetime import date, datetime
from pathlib import Path

from ..adapters import amc_portfolios as ap
from ..common.config import IST
from ..common.db import connect
from ..common.fetch import client, get
from ..common.jobrun import JobSkipped
from ..common.rawstore import cached, save_raw
from ..registry import JOB_ARGS, job

log = logging.getLogger(__name__)
RETENTION_MONTHS = 12


def month_start(d: date) -> date:
    return d.replace(day=1)


def add_months(d: date, n: int) -> date:
    y, m = divmod(d.year * 12 + d.month - 1 + n, 12)
    return date(y, m + 1, 1)


def parse_args(argv: list[str]) -> argparse.Namespace:
    p = argparse.ArgumentParser(prog="mf_portfolios")
    p.add_argument("--month")
    p.add_argument("--scheme-codes", default="")
    p.add_argument("--all", action="store_true")
    p.add_argument("--amc", default="")
    p.add_argument("--file", action="append", default=[])
    return p.parse_args(argv)


def map_funds(portfolios: list[ap.FundPortfolio], schemes: list[tuple[int, str]]) -> dict[str, list[int]]:
    """fund_name → scheme codes of that fund within one AMC (all plans/options share the portfolio).
    Exact normalised-name match; else a unique prefix match either way."""
    by_key: dict[str, list[int]] = defaultdict(list)
    for code, name in schemes:
        by_key[ap.norm_fund_key(name)].append(code)
    out: dict[str, list[int]] = {}
    for fp in portfolios:
        k = ap.norm_fund_key(fp.fund_name)
        codes = by_key.get(k)
        if not codes:
            cands = [sk for sk in by_key if sk.startswith(k) or k.startswith(sk)]
            if len(cands) == 1:
                codes = by_key[cands[0]]
        if codes:
            out[fp.fund_name] = sorted(codes)
    return out


def _fetch(conn, c, adapter: ap.Adapter, month: date, ref: ap.FileRef) -> bytes | None:
    source = f"amc_portfolio/{adapter.key}"
    data = cached(source, month, ref.name)
    if data is not None:
        return data
    if not re.match(r"https?://", ref.url):
        data = Path(ref.url).expanduser().read_bytes()
    else:
        r = get(c, ref.url, ok_404=True)
        if r is None:
            return None
        data = r.content
    if data[:2] != b"PK":                       # every supported format is xlsx or zip
        log.warning("%s: %s is not an xlsx/zip (%d bytes)", adapter.key, ref.url, len(data))
        return None
    save_raw(conn, source, month, ref.name, data)
    return data


def load_amc(conn, c, adapter: ap.Adapter, months: list[date], wanted: set[str] | None,
             files: list[str]) -> tuple[date | None, list[ap.FundPortfolio], dict]:
    """Discover + fetch + parse one AMC. Returns (portfolio month, portfolios, status detail)."""
    st: dict = {}

    def want(name: str) -> bool:
        if wanted is None:
            return True
        k = ap.norm_fund_key(name)
        return any(k == w or k.startswith(w) or w.startswith(k) for w in wanted)

    for month in months:
        if files:
            refs = [ap.FileRef(u, re.sub(r"[^A-Za-z0-9._-]+", "_", u.split("?")[0].rsplit("/", 1)[-1])[:150])
                    for u in files]
        else:
            try:
                refs = adapter.discover(c, month)
            except Exception as exc:  # noqa: BLE001 — one AMC's site being down must not fail the job
                st[month.isoformat()] = f"discover failed: {exc}"
                continue
        if not refs:
            st[month.isoformat()] = "not published / not discoverable"
            continue
        if adapter.per_fund_files and wanted is not None:
            hit = [r for r in refs if not r.label or want(r.label)]
            named = {ap.norm_fund_key(r.label) for r in hit if r.label}
            unnamed = [w for w in wanted if not any(k == w or k.startswith(w) or w.startswith(k) for k in named)]
            # Invesco's file titles are free text ('GOLD ETF' for 'Gold Exchange Traded Fund'): when a
            # wanted fund has no file by name, read them all and let the sheet's own fund name decide.
            if not (adapter.labels_are_hints and unnamed):
                refs = hit
        portfolios: list[ap.FundPortfolio] = []
        for ref in refs:
            data = _fetch(conn, c, adapter, month, ref)
            if data is None:
                continue
            portfolios.extend(adapter.parse(data, label=ref.label, want=want if wanted is not None else None))
        conn.commit()
        if portfolios:
            st[month.isoformat()] = f"ok: {len(refs)} file(s), {len(portfolios)} fund(s)"
            # A file supplied with --file decides its own month.
            if files and portfolios[0].as_of_date:
                month = month_start(portfolios[0].as_of_date)
            return month, portfolios, st
        st[month.isoformat()] = f"{len(refs)} file(s) but no matching fund parsed"
    return None, [], st


def write_scheme(conn, code: int, month: date, rows: list[ap.Row], ids: dict[str, int], source: str) -> int:
    conn.execute("delete from mf_holding where scheme_code = %s and as_of_month = %s", (code, month))
    batch = [(code, month, ids.get(r.isin) if r.isin else None, r.security_name[:500], r.isin, r.weight_pct,
              r.asset_type, r.sector, r.market_value_cr, source) for r in rows]
    with conn.cursor() as cur:
        cur.executemany(
            """insert into mf_holding (scheme_code, as_of_month, instrument_id, security_name, isin, weight_pct,
                                       asset_type, sector, market_value_cr, source)
               values (%s, %s, %s, %s, %s, %s, %s, %s, %s, %s)""", batch)
    return len(batch)


@job("mf_portfolios")
def mf_portfolios():
    a = parse_args(JOB_ARGS)
    today = datetime.now(IST).date()
    if a.month:
        months = [date.fromisoformat(a.month + "-01")]
    else:
        prev = add_months(month_start(today), -1)
        months = [prev, add_months(prev, -1)]
    extra = {int(x) for x in re.split(r"[,\s]+", a.scheme_codes) if x.strip()}
    only = {x.strip() for x in a.amc.split(",") if x.strip()}
    files: dict[str, list[str]] = defaultdict(list)
    for f in a.file:
        k, _, v = f.partition("=")
        files[k.strip().lower()].append(v.strip())

    with connect() as conn, client(timeout=120) as c:
        tracked = {r[0] for r in conn.execute("select distinct scheme_code from tracked_scheme").fetchall()}
        supported = {ad.amc: ad for ad in ap.ADAPTERS.values() if not only or ad.key in only}
        rows = conn.execute(
            "select scheme_code, name, amc from mf_scheme where is_active and amc = any(%s)",
            (list(supported),)).fetchall()
        schemes_by_amc: dict[str, list[tuple[int, str]]] = defaultdict(list)
        for code, name, amc in rows:
            schemes_by_amc[amc].append((code, name))
        targets = None if a.all else (tracked | extra)
        name_of = {code: name for code, name, _ in rows}
        # Expand --scheme-codes / tracked codes to sibling plans/options of the same fund.
        if targets is not None:
            target_keys = {ap.norm_fund_key(name_of[t]) for t in targets if t in name_of}
        amcs_needed = []
        for amc, ad in supported.items():
            sch = schemes_by_amc.get(amc, [])
            if targets is None:
                wanted = None
            else:
                wanted = {ap.norm_fund_key(n) for code, n in sch if ap.norm_fund_key(n) in target_keys}
                if not wanted:
                    continue
            amcs_needed.append((ad, wanted))
        if not amcs_needed:
            raise JobSkipped("no tracked scheme belongs to a supported AMC",
                             {"tracked": sorted(tracked), "supported_amcs": sorted(supported)})

        ids = dict(conn.execute("select isin, id from instrument where isin is not null").fetchall())
        detail: dict = {"amc": {}, "funds": {}, "warnings": []}
        written = 0
        loaded_codes: set[int] = set()
        months_loaded: set[date] = set()
        eq_w = eq_mapped = 0.0
        for ad, wanted in amcs_needed:
            month, portfolios, st = load_amc(conn, c, ad, months, wanted, files.get(ad.key, []))
            amc_detail = {"status": st, "month": month.isoformat() if month else None, "funds_parsed": len(portfolios)}
            detail["amc"][ad.key] = amc_detail
            if month is None:
                continue
            mapping = map_funds(portfolios, schemes_by_amc.get(ad.amc, []))
            unmapped = []
            for fp in portfolios:
                codes = mapping.get(fp.fund_name)
                if not codes:
                    unmapped.append(fp.fund_name)
                    continue
                codes = [cd for cd in codes if targets is None or ap.norm_fund_key(name_of[cd]) in target_keys]
                if not codes:
                    continue
                pm = month_start(fp.as_of_date) if fp.as_of_date else month
                rows_ = ap.collapse_rows(fp.rows)
                wsum = round(sum(r.weight_pct for r in rows_), 2)
                if not 95 <= wsum <= 105:
                    detail["warnings"].append(f"{fp.fund_name}: weights sum to {wsum}")
                for cd in codes:
                    written += write_scheme(conn, cd, pm, rows_, ids, f"amc_portfolio/{ad.key}")
                    loaded_codes.add(cd)
                months_loaded.add(pm)
                eq = [r for r in rows_ if r.asset_type == "equity"]
                ew = sum(r.weight_pct for r in eq)
                em = sum(r.weight_pct for r in eq if r.isin in ids)
                eq_w += ew * len(codes)
                eq_mapped += em * len(codes)
                detail["funds"][fp.fund_name] = {
                    "amc": ad.key, "as_of": (fp.as_of_date or pm).isoformat(), "rows": len(rows_),
                    "weight_sum": wsum, "equity_pct": round(ew, 2),
                    "equity_isin_mapped_pct": round(100 * em / ew, 1) if ew else None, "scheme_codes": codes}
            conn.commit()
            if targets is not None:
                amc_detail["unmatched_wanted"] = sorted(
                    w for w in (wanted or set())
                    if not any(ap.norm_fund_key(f) == w for f in mapping))
            elif unmapped:
                amc_detail["unmapped_funds"] = len(unmapped)

        # Retention (§17.3): 12 months, held/starred funds only (plus what this run loaded on request).
        cutoff = add_months(month_start(today), -RETENTION_MONTHS)
        old = conn.execute("delete from mf_holding where as_of_month < %s", (cutoff,)).rowcount
        keep = list(tracked | loaded_codes)
        untracked = conn.execute("delete from mf_holding where not (scheme_code = any(%s))", (keep,)).rowcount
        conn.commit()

        latest = max(months_loaded) if months_loaded else None
        covered = conn.execute(
            """select count(distinct t.scheme_code) from tracked_scheme t
               join mf_holding h on h.scheme_code = t.scheme_code
               where h.as_of_month >= %s""", (add_months(month_start(today), -3),)).fetchone()[0]
        detail.update({
            "months": sorted(m.isoformat() for m in months_loaded), "latest_month": latest and latest.isoformat(),
            "schemes_written": len(loaded_codes),
            "coverage": {
                "tracked_covered": covered, "tracked_total": len(tracked),
                "tracked_pct": round(100 * covered / len(tracked), 1) if tracked else None,
                "equity_weight_isin_mapped_pct": round(100 * eq_mapped / eq_w, 1) if eq_w else None,
                "tracked_uncovered": sorted(tracked - {r[0] for r in conn.execute(
                    "select distinct scheme_code from mf_holding where as_of_month >= %s",
                    (add_months(month_start(today), -3),)).fetchall()}),
            },
            "retention_deleted": {"older_than_12m": old, "untracked": untracked},
        })
    if not written:
        raise JobSkipped("no portfolio rows written", detail)
    return written, detail
