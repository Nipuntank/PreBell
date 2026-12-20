"""Signal track record (job `signal_track` -> signal_outcome): paper result after every saved signal.

Entry = adjusted close on the signal date. Forward returns after 21 / 63 / 126 / 252 trading sessions
(1 / 3 / 6 / 12 months) on adjusted closes; bench = Nifty 50 over the same calendar window
(close on the stock's exit date vs close on the signal date). A horizon stays null until enough sessions exist.
"""
from __future__ import annotations

import logging

import numpy as np
import pandas as pd

from ..common.db import connect
from ..registry import job
from .adjust import load_adjusted

log = logging.getLogger(__name__)

HORIZONS = {"1m": 21, "3m": 63, "6m": 126, "12m": 252}


def forward_returns(dates: list, closes: np.ndarray, signal_date, horizons: dict = HORIZONS) -> dict:
    """{'entry': close, 'entry_date', '1m': %, ..., '1m_exit_date': date} — entry = last close on/before signal_date."""
    pos = int(np.searchsorted(np.array(dates, dtype=object), signal_date, side="right")) - 1
    if pos < 0:
        return {}
    entry = float(closes[pos])
    out = {"entry": entry, "entry_date": dates[pos]}
    for k, n in horizons.items():
        if pos + n < len(closes) and entry > 0:
            out[k] = round((float(closes[pos + n]) / entry - 1) * 100, 4)
            out[f"{k}_exit_date"] = dates[pos + n]
        else:
            out[k] = None
    return out


def bench_return(nifty: pd.Series, start, end) -> float | None:
    a = nifty[nifty.index <= start]
    b = nifty[nifty.index <= end]
    if a.empty or b.empty or a.iloc[-1] <= 0:
        return None
    return round((b.iloc[-1] / a.iloc[-1] - 1) * 100, 4)


UPSERT = """
insert into signal_outcome (instrument_id, signal_date, signal, entry_close, ret_1m, ret_3m, ret_6m, ret_12m,
                            bench_1m, bench_3m, bench_6m, bench_12m, updated_at)
values (%(iid)s, %(d)s, %(signal)s, %(entry)s, %(1m)s, %(3m)s, %(6m)s, %(12m)s,
        %(b1m)s, %(b3m)s, %(b6m)s, %(b12m)s, now())
on conflict (instrument_id, signal_date) do update set signal = excluded.signal, entry_close = excluded.entry_close,
  ret_1m = excluded.ret_1m, ret_3m = excluded.ret_3m, ret_6m = excluded.ret_6m, ret_12m = excluded.ret_12m,
  bench_1m = excluded.bench_1m, bench_3m = excluded.bench_3m, bench_6m = excluded.bench_6m,
  bench_12m = excluded.bench_12m, updated_at = now()
"""


def run_track(conn) -> int:
    sig = conn.execute("""select s.instrument_id, s.signal_date, s.signal from signal_daily s
                          left join signal_outcome o using (instrument_id, signal_date)
                          where o.ret_12m is null order by 1, 2""").fetchall()
    if not sig:
        return 0
    nrows = conn.execute("select trade_date, close::float8 from index_value where index_code='NIFTY50' "
                         "order by trade_date").fetchall()
    nifty = pd.Series([c for _, c in nrows], index=[d for d, _ in nrows], dtype=float)
    by_inst: dict[int, list] = {}
    for iid, d, s in sig:
        by_inst.setdefault(iid, []).append((d, s))
    ids = list(by_inst)
    n = 0
    for i in range(0, len(ids), 100):
        data = load_adjusted(conn, ids[i:i + 100])
        rows = []
        for iid, df in data.items():
            dates, closes = list(df.index), df["close"].to_numpy(dtype=float)
            for d, s in by_inst[iid]:
                fr = forward_returns(dates, closes, d)
                if not fr:
                    continue
                row = {"iid": iid, "d": d, "signal": s, "entry": round(fr["entry"], 4)}
                for k in HORIZONS:
                    row[k] = fr.get(k)
                    row[f"b{k}"] = bench_return(nifty, fr["entry_date"], fr[f"{k}_exit_date"]) \
                        if fr.get(k) is not None else None
                rows.append(row)
        with conn.cursor() as cur:
            cur.executemany(UPSERT, rows)
        n += len(rows)
    return n


@job("signal_track")
def signal_track():
    with connect() as conn:
        n = run_track(conn)
        conn.commit()
    return n, {"rows": n}
