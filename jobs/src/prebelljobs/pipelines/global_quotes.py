"""`global_quotes`: global cues via yfinance → global_quote (Dow, Nasdaq, crude, USD/INR, US 10Y)."""
from __future__ import annotations

from ..adapters import yahoo
from ..common.db import connect
from ..registry import job

# symbol → label (labels are repeated in the Go API for display)
SYMBOLS = {
    "^DJI": "Dow Jones",
    "^IXIC": "Nasdaq",
    "CL=F": "Crude oil (WTI)",
    "INR=X": "USD/INR",
    "^TNX": "US 10Y yield",
}


@job("global_quotes")
def global_quotes():
    bars = yahoo.download_with_retry(list(SYMBOLS), period="1mo", chunk=10)
    written = 0
    with connect() as conn:
        for sym, rows in bars.items():
            prev = None
            for b in rows:
                chg = round((b.close / prev - 1) * 100, 4) if prev else None
                written += conn.execute("""
                    insert into global_quote (symbol, quote_date, close, change_pct) values (%s, %s, %s, %s)
                    on conflict (symbol, quote_date) do update set close = excluded.close,
                      change_pct = coalesce(excluded.change_pct, global_quote.change_pct)
                    where (global_quote.close, global_quote.change_pct)
                      is distinct from (excluded.close, coalesce(excluded.change_pct, global_quote.change_pct))""",
                                        (sym, b.day, b.close, chg)).rowcount
                prev = b.close
        conn.commit()
    missing = [s for s in SYMBOLS if s not in bars]
    if len(missing) == len(SYMBOLS):
        raise RuntimeError("yfinance returned no data for any global symbol")
    return written, {"symbols": sorted(bars), "missing": missing}
