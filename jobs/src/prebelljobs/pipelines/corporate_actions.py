"""Phase 4 exchange calendars: corporate actions, board meetings, shareholding.

`corporate_actions` (daily): NSE corporate actions (ex-date window: 14 days back → 60 days ahead)
    → corporate_action. Ratio convention is Phase 2's "old : new" (internal/portfolio/engine.go):
      split 1 share → 5 shares  = (ratio_from 1, ratio_to 5)   [from face value Rs 10 to Rs 2]
      bonus 1 new for every 2 held = (2, 1)                      [NSE writes "Bonus 1:2"]
      rights 5 new for every 12 held = (12, 5)                   [NSE writes "Rights 5:12"]
    Dividends / REIT-InvIT distributions carry amount_per_share (several parts on one line are summed).
    Rows already applied to holdings (applied_at set) keep their ratio.
    It also loads forthcoming NSE board meetings (results dates) into `filing` with
    category 'board_meeting_scheduled', event_date = meeting date, already marked processed so they
    never alert on their own; briefs and the company page read them via the view
    `upcoming_corporate_event`.

`shareholding` (weekly): NSE shareholding-pattern master (promoter %, public %) + promoter pledge data
    → shareholding. NSE's master list has no FII / DII / MF split (that needs each company's XBRL
    filing), so those columns stay null; see docs/data-sources.md.
"""
from __future__ import annotations

import json
import logging
import os
import re
from dataclasses import dataclass
from datetime import date, datetime, timedelta
from decimal import Decimal, InvalidOperation
from math import gcd

from ..common.config import IST
from ..common.db import connect
from ..common.fetch import NseSession
from ..common.jobrun import JobSkipped
from ..common.rawstore import save_raw
from ..registry import job

log = logging.getLogger(__name__)


@dataclass
class Action:
    symbol: str
    isin: str
    kind: str                 # split | bonus | dividend | buyback | rights | demerger | merger
    ex_date: date
    record_date: date | None
    ratio_from: Decimal | None
    ratio_to: Decimal | None
    amount: Decimal | None
    description: str


def _date(s: str | None) -> date | None:
    s = (s or "").strip()
    for fmt in ("%d-%b-%Y", "%d-%B-%Y", "%d-%m-%Y", "%Y-%m-%d", "%d-%b-%y"):
        try:
            return datetime.strptime(s.title() if "-" in s else s, fmt).date()
        except ValueError:
            continue
    return None


_AMT = re.compile(r"(?:Rs\.?|Re\.?|₹|INR)\s*([0-9]+(?:\.[0-9]+)?)", re.IGNORECASE)
_RATIO = re.compile(r"(\d+(?:\.\d+)?)\s*:\s*(\d+(?:\.\d+)?)")
_FV = re.compile(r"From\s+(?:Rs\.?|Re\.?)\s*([0-9.]+)\s*/?-?\s*Per\s+Share\s+To\s+(?:Rs\.?|Re\.?)\s*([0-9.]+)", re.IGNORECASE)


def _dec(s: str) -> Decimal | None:
    try:
        return Decimal(s)
    except (InvalidOperation, TypeError):
        return None


def _reduce(a: Decimal, b: Decimal) -> tuple[Decimal, Decimal]:
    if a == a.to_integral_value() and b == b.to_integral_value():
        g = gcd(int(a), int(b)) or 1
        return Decimal(int(a) // g), Decimal(int(b) // g)
    return a, b


def parse_subject(subject: str) -> list[tuple[str, Decimal | None, Decimal | None, Decimal | None]]:
    """NSE corporate-action subject → [(kind, ratio_from, ratio_to, amount)]. Unknown → []."""
    s = subject.strip()
    low = s.lower()
    out: list[tuple[str, Decimal | None, Decimal | None, Decimal | None]] = []
    if "split" in low or "sub-division" in low:
        m = _FV.search(s)
        if m:
            old_fv, new_fv = _dec(m.group(1)), _dec(m.group(2))
            if old_fv and new_fv and new_fv > 0:
                # one old share (FV old) becomes old/new shares: old : new = new_fv : old_fv
                f, t = _reduce(new_fv, old_fv)
                out.append(("split", f, t, None))
        return out
    if low.startswith("bonus") or " bonus " in f" {low} ":
        m = _RATIO.search(s)
        if m:  # NSE "Bonus a:b" = a new shares for every b held → (b, a)
            out.append(("bonus", _dec(m.group(2)), _dec(m.group(1)), None))
        return out
    if low.startswith("rights"):
        m = _RATIO.search(s)
        prem = _AMT.search(s)
        if m:
            out.append(("rights", _dec(m.group(2)), _dec(m.group(1)), _dec(prem.group(1)) if prem else None))
        return out
    if "buy back" in low or "buyback" in low:
        a = _AMT.search(s)
        return [("buyback", None, None, _dec(a.group(1)) if a else None)]
    if "demerger" in low:
        return [("demerger", None, None, None)]
    if "amalgamation" in low or "merger" in low:
        return [("merger", None, None, None)]
    if "dividend" in low or low.startswith("distribution"):
        if low.startswith("distribution"):
            # "Distribution - Rs 1.625 Per Unit Consists Of ..." → the first amount is the total
            a = _AMT.search(s)
            return [("dividend", None, None, _dec(a.group(1)) if a else None)]
        total = Decimal(0)
        found = False
        for part in re.split(r"/|&|\band\b", s):
            if "dividend" in part.lower():
                a = _AMT.search(part)
                if a and _dec(a.group(1)) is not None:
                    total += _dec(a.group(1))  # type: ignore[operator]
                    found = True
        return [("dividend", None, None, total if found else None)]
    return out


def parse_actions(rows: list[dict]) -> list[Action]:
    """NSE /api/corporates-corporateActions rows → actions (one per kind per ex-date)."""
    merged: dict[tuple[str, str, date], Action] = {}
    for r in rows:
        ex = _date(r.get("exDate"))
        if not ex or not r.get("symbol"):
            continue
        subj = (r.get("subject") or "").strip()
        for kind, rf, rt, amt in parse_subject(subj):
            key = (r["symbol"], kind, ex)
            if key in merged:  # same kind twice on one ex-date (e.g. interim + special): add up
                prev = merged[key]
                if amt is not None:
                    prev.amount = (prev.amount or Decimal(0)) + amt
                prev.description = f"{prev.description} / {subj}"
                continue
            merged[key] = Action(symbol=r["symbol"].strip(), isin=(r.get("isin") or "").strip(), kind=kind, ex_date=ex,
                                 record_date=_date(r.get("recDate")), ratio_from=rf, ratio_to=rt, amount=amt,
                                 description=subj[:300])
    return list(merged.values())


@dataclass
class BoardMeeting:
    symbol: str
    isin: str
    meeting_date: date
    purpose: str
    description: str
    announced_at: datetime
    url: str


def parse_board_meetings(rows: list[dict]) -> list[BoardMeeting]:
    out = []
    for r in rows:
        d = _date(r.get("bm_date"))
        sym = (r.get("bm_symbol") or "").strip()
        if not d or not sym:
            continue
        try:
            ts = datetime.strptime((r.get("bm_timestamp") or "").strip(), "%d-%b-%Y %H:%M:%S").replace(tzinfo=IST)
        except ValueError:
            ts = datetime(d.year, d.month, d.day, tzinfo=IST)
        out.append(BoardMeeting(sym, (r.get("sm_isin") or "").strip(), d, (r.get("bm_purpose") or "Board Meeting").strip(),
                                (r.get("bm_desc") or "").strip()[:2000], ts, (r.get("attachment") or "").strip()))
    return out


def _instrument_maps(conn) -> tuple[dict[str, int], dict[str, int]]:
    by_isin, by_sym = {}, {}
    for iid, isin, sym in conn.execute("select id, isin, nse_symbol from instrument where kind <> 'index'"):
        if isin:
            by_isin[isin.upper()] = iid
        if sym:
            by_sym[sym.upper()] = iid
    return by_isin, by_sym


def _resolve(by_isin, by_sym, isin: str, sym: str) -> int | None:
    return by_isin.get((isin or "").upper()) or by_sym.get((sym or "").upper())


def _fetch_json(s: NseSession, path: str, referer: str):
    r = s.api(path, referer_path=referer)
    return r.content, json.loads(r.content)


@job("corporate_actions")
def corporate_actions():
    today = datetime.now(IST).date()
    # CA_BACK_DAYS widens the look-back for a one-off history backfill (e.g. 400 = ~13 months of dividends).
    back = int(os.environ.get("CA_BACK_DAYS", "14"))
    frm, to = today - timedelta(days=back), today + timedelta(days=60)
    q = f"from_date={frm:%d-%m-%Y}&to_date={to:%d-%m-%Y}"
    with NseSession() as s:
        ca_raw, ca_rows = _fetch_json(s, f"/api/corporates-corporateActions?index=equities&{q}",
                                      "/companies-listing/corporate-filings-actions")
        bm_to = today + timedelta(days=45)
        bm_raw, bm_rows = _fetch_json(s, f"/api/corporate-board-meetings?index=equities&from_date={today:%d-%m-%Y}&to_date={bm_to:%d-%m-%Y}",
                                      "/companies-listing/corporate-filings-board-meetings")
    if isinstance(ca_rows, dict):
        ca_rows = ca_rows.get("data", [])
    if isinstance(bm_rows, dict):
        bm_rows = bm_rows.get("data", [])
    actions = parse_actions(ca_rows)
    meetings = parse_board_meetings(bm_rows)

    n_ca = n_bm = unmatched = 0
    with connect() as conn:
        save_raw(conn, "nse_corporate_actions", today, "corporateActions.json", ca_raw)
        save_raw(conn, "nse_board_meetings", today, "boardMeetings.json", bm_raw)
        by_isin, by_sym = _instrument_maps(conn)
        for a in actions:
            iid = _resolve(by_isin, by_sym, a.isin, a.symbol)
            if iid is None:
                unmatched += 1
                continue
            n_ca += conn.execute("""
                insert into corporate_action (instrument_id, kind, ex_date, record_date, ratio_from, ratio_to,
                                              amount_per_share, description)
                values (%s,%s,%s,%s,%s,%s,%s,%s)
                on conflict (instrument_id, kind, ex_date) do update set
                  record_date = excluded.record_date,
                  amount_per_share = excluded.amount_per_share,
                  description = excluded.description,
                  ratio_from = case when corporate_action.applied_at is null then excluded.ratio_from else corporate_action.ratio_from end,
                  ratio_to   = case when corporate_action.applied_at is null then excluded.ratio_to   else corporate_action.ratio_to end""",
                (iid, a.kind, a.ex_date, a.record_date, a.ratio_from, a.ratio_to, a.amount, a.description)).rowcount
        for m in meetings:
            iid = _resolve(by_isin, by_sym, m.isin, m.symbol)
            subject = f"Board meeting on {m.meeting_date:%-d %b %Y}: {m.purpose}"
            n_bm += conn.execute("""
                insert into filing (exchange, exchange_ref, instrument_id, category, subject, url, published_at,
                                    importance, event_type, event_method, symbol, isin, body, event_date,
                                    processed_at, impact_state)
                values ('NSE', %s, %s, 'board_meeting_scheduled', %s, nullif(%s,''), %s, 2, 'board_meeting', 'rule',
                        %s, nullif(%s,''), nullif(%s,''), %s, now(), 'irrelevant')
                on conflict (exchange, exchange_ref) do update set subject = excluded.subject, body = excluded.body,
                  event_date = excluded.event_date, instrument_id = coalesce(filing.instrument_id, excluded.instrument_id)""",
                (f"BM:{m.symbol}:{m.meeting_date.isoformat()}", iid, subject, m.url, m.announced_at, m.symbol, m.isin,
                 m.description, m.meeting_date)).rowcount
        conn.commit()
    kinds: dict[str, int] = {}
    for a in actions:
        kinds[a.kind] = kinds.get(a.kind, 0) + 1
    return n_ca + n_bm, {"window": [frm.isoformat(), to.isoformat()], "actions_parsed": len(actions),
                         "actions_written": n_ca, "unmatched": unmatched, "by_kind": kinds,
                         "board_meetings": len(meetings), "board_meetings_written": n_bm}


# ---------------------------------------------------------------- shareholding (weekly)

@dataclass
class Holding:
    symbol: str
    isin: str
    name: str
    quarter_end: date
    promoter_pct: Decimal | None
    public_pct: Decimal | None


def parse_shareholding_master(rows: list[dict]) -> list[Holding]:
    out = []
    for r in rows:
        q = _date((r.get("date") or "").title())
        if not q or not r.get("symbol"):
            continue
        out.append(Holding(r["symbol"].strip(), (r.get("isin") or "").strip(), (r.get("name") or "").strip(), q,
                           _dec((r.get("pr_and_prgrp") or "").strip()), _dec((r.get("public_val") or "").strip())))
    return out


_NAME_STRIP = re.compile(r"\b(limited|ltd|the)\b|[^a-z0-9 ]")


def norm_name(s: str) -> str:
    return " ".join(_NAME_STRIP.sub(" ", s.lower()).split())


@dataclass
class Pledge:
    name: str
    quarter_end: date
    pledged_pct_of_promoter: Decimal | None
    promoter_pct: Decimal | None


def parse_pledge(payload) -> list[Pledge]:
    rows = payload.get("data", []) if isinstance(payload, dict) else payload
    out = []
    for r in rows:
        q = _date((r.get("shp") or "").strip())
        if not q or not r.get("comName"):
            continue
        out.append(Pledge(r["comName"].strip(), q, _dec((r.get("percPromoterShares") or "").strip()),
                          _dec((r.get("percPromoterHolding") or "").strip())))
    return out


@job("shareholding")
def shareholding():
    with NseSession() as s:
        sh_raw, sh_rows = _fetch_json(s, "/api/corporate-share-holdings-master?index=equities",
                                      "/companies-listing/corporate-filings-shareholding-pattern")
        pl_raw, pl_payload = _fetch_json(s, "/api/corporate-pledgedata?index=equities",
                                         "/companies-listing/corporate-filings-pledged-data")
    if isinstance(sh_rows, dict):
        sh_rows = sh_rows.get("data", [])
    holdings = parse_shareholding_master(sh_rows)
    pledges = parse_pledge(pl_payload)
    if not holdings:
        raise JobSkipped("NSE shareholding master returned no rows")
    pledge_by = {(norm_name(p.name), p.quarter_end): p for p in pledges}
    today = datetime.now(IST).date()
    n = unmatched = with_pledge = 0
    with connect() as conn:
        save_raw(conn, "nse_shareholding", today, "shareholdingMaster.json", sh_raw)
        save_raw(conn, "nse_pledge", today, "pledgedata.json", pl_raw)
        by_isin, by_sym = _instrument_maps(conn)
        for h in holdings:
            iid = _resolve(by_isin, by_sym, h.isin, h.symbol)
            if iid is None:
                unmatched += 1
                continue
            p = pledge_by.get((norm_name(h.name), h.quarter_end))
            pledged = p.pledged_pct_of_promoter if p else None
            with_pledge += 1 if p else 0
            n += conn.execute("""
                insert into shareholding (instrument_id, quarter_end, promoter_pct, pledged_pct, public_pct)
                values (%s,%s,%s,%s,%s)
                on conflict (instrument_id, quarter_end) do update set promoter_pct = excluded.promoter_pct,
                  public_pct = excluded.public_pct, pledged_pct = coalesce(excluded.pledged_pct, shareholding.pledged_pct)""",
                (iid, h.quarter_end, h.promoter_pct, pledged, h.public_pct)).rowcount
        conn.commit()
    return n, {"master_rows": len(holdings), "pledge_rows": len(pledges), "written": n, "unmatched": unmatched,
               "with_pledge": with_pledge, "note": "FII/DII/MF split not in NSE master list; left null"}
