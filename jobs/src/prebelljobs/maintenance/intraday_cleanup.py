"""`intraday_cleanup` (daily 6:00 IST): delete 5-minute quote points from before today (IST)."""
from ..common.db import connect
from ..registry import job


@job("intraday_cleanup")
def intraday_cleanup():
    with connect() as conn:
        n = conn.execute("""delete from quote_intraday
                            where quoted_at < (date_trunc('day', now() at time zone 'Asia/Kolkata')
                                               at time zone 'Asia/Kolkata')""").rowcount
        conn.commit()
    return n, {"deleted": n}
