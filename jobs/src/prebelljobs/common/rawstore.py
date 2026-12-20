"""Raw downloads → var/raw/<source>/<date>/<name> (local stand-in for R2 raw/) + a raw_blob row."""
from __future__ import annotations

import hashlib
from datetime import date
from pathlib import Path

from .config import settings


def raw_path(source: str, for_date: date | None, name: str) -> Path:
    d = for_date.isoformat() if for_date else "undated"
    return settings().raw_dir / source / d / name


def cached(source: str, for_date: date | None, name: str) -> bytes | None:
    p = raw_path(source, for_date, name)
    return p.read_bytes() if p.exists() and p.stat().st_size > 0 else None


def save_raw(conn, source: str, for_date: date | None, name: str, data: bytes) -> Path:
    """Write the file and record it in raw_blob (idempotent on source+date+sha256)."""
    p = raw_path(source, for_date, name)
    p.parent.mkdir(parents=True, exist_ok=True)
    p.write_bytes(data)
    sha = hashlib.sha256(data).hexdigest()
    conn.execute(
        """insert into raw_blob (source, for_date, storage_path, bytes, sha256)
           values (%s, %s, %s, %s, %s) on conflict (source, for_date, sha256) do nothing""",
        (source, for_date, str(p.relative_to(settings().raw_dir)), len(data), sha),
    )
    return p
