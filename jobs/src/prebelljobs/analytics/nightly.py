"""Nightly analytics chain (job `analytics_nightly`, ~20:00 IST Mon–Fri after bhavcopy):
price_adjust -> technicals -> valuation -> scores -> signals (+ signal_change alerts) -> signal_track.
Each step runs in its own transaction and is logged; a failing step stops the chain (later steps depend on it)."""
from __future__ import annotations

import logging
import time
from datetime import date, timedelta

from ..common.db import connect
from ..registry import job
from .adjust import build_factors
from .pit import Universe
from .scores import DEFAULT_WEIGHTS as SCORE_WEIGHTS
from .scores import load_weights, scores_asof, techs_asof, write_scores
from .signal_track import run_track
from .signals import run_signals
from .technicals import run_technicals
from .valuation import Valuer, write_valuations

log = logging.getLogger(__name__)


def _step(name: str, fn, detail: dict):
    t0 = time.monotonic()
    with connect() as conn:
        res = fn(conn)
        conn.commit()
    detail[name] = {"result": res, "seconds": round(time.monotonic() - t0, 1)}
    log.info("analytics_nightly %s: %s", name, detail[name])


def _valuation_and_scores(conn):
    u = Universe.load(conn, price_start=date.today() - timedelta(days=6 * 365))
    d = u.latest_date
    vals = Valuer(u).asof(d)
    nv = write_valuations(conn, d, vals)
    sc = scores_asof(u, d, vals, techs_asof(u, d), load_weights(conn, "score_weights", SCORE_WEIGHTS))
    ns = write_scores(conn, d, sc)
    return {"date": str(d), "valuation_rows": nv, "score_rows": ns}


@job("analytics_nightly")
def analytics_nightly():
    detail: dict = {}
    _step("price_adjust", build_factors, detail)
    _step("technicals", lambda c: run_technicals(c, 1), detail)
    _step("valuation_scores", _valuation_and_scores, detail)
    _step("signals", lambda c: run_signals(c, 0), detail)
    _step("signal_track", run_track, detail)
    rows = detail["technicals"]["result"] + detail["signals"]["result"]["rows"]
    return rows, detail
