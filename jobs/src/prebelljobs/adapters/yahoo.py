"""yfinance wrapper: chunked, single-threaded-ish downloads of daily OHLCV (unadjusted, to match bhavcopy)."""
from __future__ import annotations

import logging
import math
import time
from dataclasses import dataclass
from datetime import date, datetime
from datetime import time as dtime
from decimal import Decimal

from ..common.config import IST, settings

log = logging.getLogger(__name__)
_configured = False


def _yf():
    global _configured
    import yfinance as yf

    if not _configured:
        cache = settings().raw_dir.parent / "cache" / "yfinance"
        cache.mkdir(parents=True, exist_ok=True)
        yf.set_tz_cache_location(str(cache))
        _configured = True
    return yf


@dataclass
class Bar:
    day: date
    open: Decimal | None
    high: Decimal | None
    low: Decimal | None
    close: Decimal
    volume: int | None


def _d(v) -> Decimal | None:
    if v is None:
        return None
    try:
        f = float(v)
    except (TypeError, ValueError):
        return None
    if math.isnan(f):
        return None
    return Decimal(str(round(f, 4)))


def download(symbols: list[str], *, period: str | None = None, start: date | None = None,
             chunk: int = 50, pause: float = 1.5) -> dict[str, list[Bar]]:
    """Daily bars for each symbol. period e.g. '5y', '1y', '1mo'; or start date."""
    yf = _yf()
    out: dict[str, list[Bar]] = {}
    for i in range(0, len(symbols), chunk):
        batch = symbols[i:i + chunk]
        kw = {"period": period} if period else {"start": start.isoformat()}
        for attempt in range(3):
            try:
                df = yf.download(batch, interval="1d", auto_adjust=False, progress=False,
                                 group_by="ticker", threads=4, **kw)
                break
            except Exception as exc:  # noqa: BLE001 — yfinance raises assorted errors
                log.warning("yfinance batch %s failed (%s), retrying", i, exc)
                time.sleep(5 * (attempt + 1))
        else:
            continue
        for sym in batch:
            try:
                sub = df[sym] if len(batch) > 1 or sym in df.columns.get_level_values(0) else df
            except KeyError:
                continue
            bars = []
            for idx, row in sub.iterrows():
                close = _d(row.get("Close"))
                if close is None:
                    continue
                vol = row.get("Volume")
                bars.append(Bar(idx.date(), _d(row.get("Open")), _d(row.get("High")), _d(row.get("Low")), close,
                                int(vol) if vol is not None and not math.isnan(float(vol)) else None))
            if bars:
                out[sym] = bars
        if i + chunk < len(symbols):
            time.sleep(pause)
    return out


# NSE closes at 15:30 IST; until Yahoo's daily bar has settled, today's bar is a partial intraday one.
SESSION_SETTLED = dtime(16, 0)


def drop_unsettled(bars: dict[str, list[Bar]], now: datetime | None = None) -> dict[str, list[Bar]]:
    """Drop today's (IST) bar while the NSE session is still running, so a daytime run (e.g. a catch-up
    after the Mac was asleep) never stores a partial day as a close. Bhavcopy writes the real one."""
    now = (now or datetime.now(IST)).astimezone(IST)
    if now.time() >= SESSION_SETTLED:
        return bars
    today = now.date()
    return {sym: [b for b in bs if b.day < today] for sym, bs in bars.items()}


def download_with_retry(symbols: list[str], **kw) -> dict[str, list[Bar]]:
    """download(), then one sequential retry for symbols that came back empty (yfinance's threaded
    downloads occasionally fail a few tickers with transient errors such as 'database is locked')."""
    out = download(symbols, **kw)
    missing = [s for s in symbols if s not in out]
    if missing and len(missing) <= 30:
        kw = {**kw, "chunk": 1, "pause": 0.3}
        out.update(download(missing, **kw))
    return out
