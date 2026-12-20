"""Upstox Market Holidays API adapter (needs an access token; skipped when UPSTOX_ACCESS_TOKEN is empty).

Docs: GET https://api.upstox.com/v2/market/holidays  →
  {"status":"success","data":[{"date":"2026-01-26","description":"Republic Day","holiday_type":"TRADING_HOLIDAY",
    "closed_exchanges":["NSE","BSE",...],"open_exchanges":[{"exchange":"MCX","start_time":...}]}]}
"""
from __future__ import annotations

import json
import os
from dataclasses import dataclass
from datetime import date

import httpx

URL = "https://api.upstox.com/v2/market/holidays"


@dataclass
class UpstoxHoliday:
    holiday_date: date
    description: str
    special_session: bool   # SPECIAL_TIMING (e.g. Muhurat): NSE open for a special session


def token() -> str:
    return os.environ.get("UPSTOX_ACCESS_TOKEN", "").strip()


def parse_holidays(data: bytes | str) -> list[UpstoxHoliday]:
    d = json.loads(data)
    out = []
    for h in d.get("data", []):
        htype = h.get("holiday_type", "")
        closed = h.get("closed_exchanges") or []
        opened = [o.get("exchange") for o in (h.get("open_exchanges") or [])]
        if htype == "SPECIAL_TIMING" and "NSE" in opened:
            out.append(UpstoxHoliday(date.fromisoformat(h["date"]), h.get("description", ""), True))
        elif "NSE" in closed:
            out.append(UpstoxHoliday(date.fromisoformat(h["date"]), h.get("description", ""), False))
    return out


def fetch_holidays(tok: str) -> list[UpstoxHoliday]:
    r = httpx.get(URL, headers={"Authorization": f"Bearer {tok}", "Accept": "application/json"}, timeout=30)
    r.raise_for_status()
    return parse_holidays(r.content)
