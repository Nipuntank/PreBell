"""`raw_cleanup` (Sunday 3:00 IST): delete raw downloads older than 90 days (files + raw_blob rows)."""
from __future__ import annotations

import time

from ..common.config import settings
from ..common.db import connect
from ..registry import job

KEEP_DAYS = 90


@job("raw_cleanup")
def raw_cleanup():
    root = settings().raw_dir
    cutoff = time.time() - KEEP_DAYS * 86400
    files = 0
    freed = 0
    if root.exists():
        for p in sorted(root.rglob("*"), reverse=True):  # children before parents
            if p.is_file() and p.stat().st_mtime < cutoff:
                freed += p.stat().st_size
                p.unlink()
                files += 1
            elif p.is_dir() and not any(p.iterdir()):
                p.rmdir()
    with connect() as conn:
        rows = conn.execute("delete from raw_blob where fetched_at < now() - make_interval(days => %s)",
                            (KEEP_DAYS,)).rowcount
        conn.commit()
    return files + rows, {"files_deleted": files, "mb_freed": round(freed / 1024 / 1024, 1), "raw_blob_rows": rows}
