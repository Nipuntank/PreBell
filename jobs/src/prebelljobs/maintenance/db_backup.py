"""`db_backup` (Sunday 3:30 IST): pg_dump (custom format, compressed) → var/backups/, keep the last 8.

Local: runs pg_dump inside the Supabase Postgres container (PG_DOCKER_CONTAINER, default
supabase_db_stockagent), so no local pg_dump of the matching version is needed. In CI / prod set
BACKUP_MODE=pg_dump to use the pg_dump binary against DATABASE_URL (then upload to R2 backups/).
"""
from __future__ import annotations

import os
import shutil
import subprocess
from datetime import datetime

from ..common.config import IST, settings
from ..registry import job

KEEP = 8


def backup_dir():
    return settings().archive_dir.parent / "backups"


def prune(keep: int = KEEP) -> list[str]:
    files = sorted(backup_dir().glob("prebell-*.dump"))
    removed = files[:-keep] if len(files) > keep else []
    for f in removed:
        f.unlink()
    return [f.name for f in removed]


@job("db_backup")
def db_backup():
    out_dir = backup_dir()
    out_dir.mkdir(parents=True, exist_ok=True)
    out = out_dir / f"prebell-{datetime.now(IST):%Y%m%d-%H%M%S}.dump"
    mode = os.environ.get("BACKUP_MODE", "docker")
    if mode == "docker":
        container = os.environ.get("PG_DOCKER_CONTAINER", "supabase_db_stockagent")
        if not shutil.which("docker"):
            raise RuntimeError("docker not found; set BACKUP_MODE=pg_dump")
        cmd = ["docker", "exec", container, "pg_dump", "-U", "postgres", "-Fc", "-Z", "6", "postgres"]
    else:
        cmd = ["pg_dump", "-Fc", "-Z", "6", "--dbname", settings().database_url]
    tmp = out.with_suffix(".partial")
    with tmp.open("wb") as f:
        proc = subprocess.run(cmd, stdout=f, stderr=subprocess.PIPE, timeout=1800, check=False)
    if proc.returncode != 0 or tmp.stat().st_size == 0:
        tmp.unlink(missing_ok=True)
        raise RuntimeError(f"pg_dump failed ({proc.returncode}): {proc.stderr.decode()[-500:]}")
    tmp.rename(out)
    removed = prune()
    return 1, {"file": str(out), "mb": round(out.stat().st_size / 1024 / 1024, 2), "pruned": removed,
               "kept": len(list(out_dir.glob("prebell-*.dump")))}
