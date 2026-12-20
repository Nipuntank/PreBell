"""Record every Python job run in job_run (same table the Go service uses)."""
import json
import logging
import traceback
from collections.abc import Callable
from typing import Any

from .db import connect

log = logging.getLogger(__name__)

# fn returns (rows_written, detail_dict_or_None)
JobFn = Callable[[], tuple[int, dict[str, Any] | None]]


class JobSkipped(Exception):
    """Raise from a job to record status 'skipped' (e.g. missing API keys, no file published yet)."""

    def __init__(self, reason: str, detail: dict[str, Any] | None = None):
        super().__init__(reason)
        self.detail = {"skipped": reason, **(detail or {})}


def run_job(name: str, fn: JobFn) -> int:
    with connect() as conn:
        job_id = conn.execute(
            "insert into job_run (job_name, runner) values (%s, 'python') returning id", (name,)
        ).fetchone()[0]
        conn.commit()

    status, rows, detail, error = "ok", 0, None, None
    try:
        rows, detail = fn()
    except JobSkipped as skip:
        status, detail = "skipped", skip.detail
        log.info("job %s skipped: %s", name, skip)
    except Exception as exc:
        status, error = "failed", f"{exc}\n{traceback.format_exc(limit=5)}"
        log.exception("job %s failed", name)

    with connect() as conn:
        conn.execute(
            "update job_run set finished_at=now(), status=%s, rows_written=%s, detail=%s, error=%s where id=%s",
            (status, rows, json.dumps(detail, default=str) if detail else None, error, job_id),
        )
        conn.commit()
    return 0 if status in ("ok", "skipped") else 1
