"""IBJA (ibjarates.com) homepage parser — benchmark gold/silver rates, AM & PM sessions."""
from __future__ import annotations

import html as htmlmod
import json
import re
from dataclasses import dataclass, field
from datetime import date, datetime
from decimal import Decimal

IBJA_URL = "https://ibjarates.com/"

# span id on the page → (metal code in metal_rate, unit)
LABELS = {
    "Gold999": ("gold_999", "10g"),
    "Gold995": ("gold_995", "10g"),
    "Gold916": ("gold_916", "10g"),
    "Silver999": ("silver_999", "1kg"),
}


@dataclass
class IbjaPage:
    rate_date: date | None
    # (metal, session) -> rate
    rates: dict[tuple[str, str], Decimal] = field(default_factory=dict)
    # PM history from the page's chart data: (metal, date, rate)
    history: list[tuple[str, date, Decimal]] = field(default_factory=list)


def _span(h: str, span_id: str) -> Decimal | None:
    m = re.search(r'id="' + re.escape(span_id) + r'"[^>]*>\s*([\d,\.]+)\s*<', h)
    if not m:
        return None
    v = Decimal(m.group(1).replace(",", ""))
    return v if v > 0 else None


def _hidden_json(h: str, input_id: str) -> dict | None:
    m = re.search(r'id="' + re.escape(input_id) + r'"\s+value="([^"]*)"', h)
    if not m:
        return None
    try:
        return json.loads(htmlmod.unescape(m.group(1)))
    except json.JSONDecodeError:
        return None


def parse_ibja(h: str, today: date) -> IbjaPage:
    """Current AM/PM rates (lblGold999_AM ...) + ~4 months of PM history (HdnGold / HdnSilver chart data).

    The rates table has no date of its own. The chart's last point is the latest PM rate, so when the
    PM span equals that point the table belongs to the chart's last date; otherwise (AM published,
    PM not yet) the rates are today's.
    """
    page = IbjaPage(rate_date=None)
    for label, (metal, _unit) in LABELS.items():
        for sess in ("AM", "PM"):
            v = _span(h, f"lbl{label}_{sess}")
            if v is not None:
                page.rates[(metal, sess.lower())] = v

    series = {
        "gold_999": ("HdnGold", "purity999"),
        "gold_916": ("HdnGold", "purity916"),
        "silver_999": ("HdnSilver", "silverRate"),
    }
    last_label: date | None = None
    last_gold: Decimal | None = None
    for metal, (inp, key) in series.items():
        d = _hidden_json(h, inp)
        if not d:
            continue
        labels = d.get("labels", [])
        vals = d.get(key, [])
        for lab, val in zip(labels, vals, strict=False):
            if val in (None, 0, ""):
                continue
            dt = datetime.strptime(lab, "%d/%m/%Y").date()
            page.history.append((metal, dt, Decimal(str(val))))
        if metal == "gold_999" and labels and vals:
            last_label = datetime.strptime(labels[-1], "%d/%m/%Y").date()
            last_gold = Decimal(str(vals[-1]))

    pm = page.rates.get(("gold_999", "pm"))
    if last_label and pm is not None and last_gold == pm:
        page.rate_date = last_label
    elif page.rates:
        page.rate_date = today
    return page
