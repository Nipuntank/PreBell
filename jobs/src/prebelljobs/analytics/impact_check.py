"""`impact_check` (~16:15 IST, Mon–Fri): score AI impact predictions against the real move (§11.5).

For each news_impact row not yet checked (last 30 days):
  reaction day R = the first NSE session that started after the news was published
                   (news during market hours → that same day; after 15:30 / holiday → next session),
                   taken from NIFTY 50 dates in index_value (= actual trading days);
  stock_return   = close(R) / close(previous trading day) − 1        (price_daily)
  index_return   = same for NIFTY 50                                  (index_value)
  excess_return  = stock_return − index_return
  direction_correct:
      positive → excess > 0      negative → excess < 0
      neutral  → |excess| < 1%   mixed    → null (not scored)
Rows whose reaction day has no close yet are left for the next run. Idempotent (primary key impact_id).
"""
from __future__ import annotations

from datetime import date, datetime, time
from decimal import Decimal

from ..common.config import IST
from ..common.db import connect
from ..registry import job

NEUTRAL_BAND = Decimal("0.01")
OPEN, CLOSE = time(9, 15), time(15, 30)


def reaction_day(published: datetime, trading_days: list[date]) -> date | None:
    """First trading day whose session started after `published` (IST). trading_days sorted ascending."""
    p = published.astimezone(IST)
    d, t = p.date(), p.time()
    for td in trading_days:
        if td < d:
            continue
        if td == d and t >= CLOSE:
            continue  # after the close → next session
        return td
    return None


def direction_correct(direction: str, excess: Decimal) -> bool | None:
    if direction == "positive":
        return excess > 0
    if direction == "negative":
        return excess < 0
    if direction == "neutral":
        return abs(excess) < NEUTRAL_BAND
    return None


@job("impact_check")
def impact_check():
    checked = pending = 0
    with connect() as conn:
        days = [r[0] for r in conn.execute(
            "select trade_date from index_value where index_code = 'NIFTY50' and trade_date >= current_date - 60 "
            "order by trade_date")]
        nifty = dict(conn.execute(
            "select trade_date, close from index_value where index_code = 'NIFTY50' and trade_date >= current_date - 70"))
        rows = conn.execute("""
            select ni.id, ni.instrument_id, ni.direction,
                   coalesce(ni.published_at, n.published_at, f.published_at) as published
            from news_impact ni
            left join news_item n on n.id = ni.news_id
            left join filing f on f.id = ni.filing_id
            left join impact_check c on c.impact_id = ni.id
            where c.impact_id is null and ni.created_at >= now() - interval '30 days'""").fetchall()
        for impact_id, instrument_id, direction, published in rows:
            r = reaction_day(published, days)
            if r is None:
                pending += 1
                continue
            prev_days = [d for d in days if d < r]
            if not prev_days or r not in nifty or prev_days[-1] not in nifty:
                pending += 1
                continue
            px = dict(conn.execute(
                "select trade_date, close from price_daily where instrument_id = %s and trade_date between %s and %s",
                (instrument_id, prev_days[-1], r)).fetchall())
            # the stock's own previous close (it may not have traded on the index's previous day)
            if r not in px:
                pending += 1
                continue
            prev = conn.execute(
                "select close from price_daily where instrument_id = %s and trade_date < %s order by trade_date desc limit 1",
                (instrument_id, r)).fetchone()
            if not prev or not prev[0]:
                pending += 1
                continue
            sr = Decimal(px[r]) / Decimal(prev[0]) - 1
            ir = Decimal(nifty[r]) / Decimal(nifty[prev_days[-1]]) - 1
            ex = sr - ir
            conn.execute("""
                insert into impact_check (impact_id, check_date, stock_return, index_return, excess_return, direction_correct)
                values (%s,%s,%s,%s,%s,%s) on conflict (impact_id) do nothing""",
                         (impact_id, r, round(sr, 4), round(ir, 4), round(ex, 4), direction_correct(direction, ex)))
            checked += 1
        conn.commit()
    return checked, {"checked": checked, "waiting_for_prices": pending, "candidates": len(rows)}
