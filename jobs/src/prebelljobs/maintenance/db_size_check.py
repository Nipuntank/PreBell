"""`db_size_check` (Sunday 2:30 IST): database size vs the 500 MB free-plan budget (§17.4).

Python never sends Telegram itself: at >= 400 MB (warning) or >= 450 MB (critical) the job is recorded as
failed, and the Go job-failure notifier messages the admin on its next tick.
"""
from ..common.db import connect
from ..registry import job

WARN_MB = 400
CRIT_MB = 450


@job("db_size_check")
def db_size_check():
    with connect() as conn:
        size = conn.execute("select pg_database_size(current_database())").fetchone()[0]
        top = conn.execute("""
            select c.relname, pg_total_relation_size(c.oid) from pg_class c
            join pg_namespace n on n.oid = c.relnamespace
            where n.nspname = 'public' and c.relkind = 'r'
            order by 2 desc limit 8""").fetchall()
    mb = round(size / 1024 / 1024, 1)
    detail = {"size_mb": mb, "warn_mb": WARN_MB, "critical_mb": CRIT_MB,
              "top_tables_mb": {t: round(s / 1024 / 1024, 1) for t, s in top}}
    if mb >= CRIT_MB:
        raise RuntimeError(f"DB size CRITICAL: {mb} MB (>= {CRIT_MB} MB of 500 MB) — {detail['top_tables_mb']}")
    if mb >= WARN_MB:
        raise RuntimeError(f"DB size WARNING: {mb} MB (>= {WARN_MB} MB of 500 MB) — {detail['top_tables_mb']}")
    return 0, detail
