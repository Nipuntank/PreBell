"""Job `import_parse --job-id N`: parse an uploaded CAS PDF / broker file into import_job.preview.

The CAS password is read from env CAS_PASSWORD and removed from the environment immediately; it is
never logged or stored. Only the given import_job row is updated. The uploaded file is left in
place (Go deletes it after commit).
"""
import argparse
import json
import logging
import os
from pathlib import Path

from prebelljobs.common import config
from prebelljobs.common.db import connect
from prebelljobs.registry import JOB_ARGS, job

from .broker_csv import broker_to_preview, parse_broker_statement
from .cas import cas_to_preview, parse_cas_pdf
from .mapping import DbLookup, map_rows
from .util import ImportUserError

log = logging.getLogger(__name__)

BROKER_SOURCES = {"csv_zerodha": "zerodha", "csv_groww": "groww", "csv_upstox": "upstox", "csv_angel": "angel"}
BROKER_SUFFIXES = {".csv", ".txt", ".xlsx", ".xlsm", ".xls"}


class ImportParseFailed(RuntimeError):
    """Raised (without context) so job_run records only the safe message."""


def var_dir() -> Path:
    env = os.environ.get("VAR_DIR")
    if env:
        return Path(env)
    # config.py lives at <repo>/jobs/src/prebelljobs/common/config.py
    return Path(config.__file__).resolve().parents[4] / "var"


def resolve_upload(storage_path: str) -> Path:
    base = var_dir().resolve()
    p = (base / storage_path).resolve()
    if base not in p.parents:
        raise ImportUserError("Invalid upload path")
    if not p.is_file():
        raise ImportUserError("The uploaded file is missing; please upload it again")
    return p


def build_preview(source: str, path: Path, account_label: str | None, password: str | None) -> dict:
    if source == "cas_pdf":
        return cas_to_preview(parse_cas_pdf(path, password))
    broker = BROKER_SOURCES.get(source)
    if broker is None:
        raise ImportUserError(f"Unsupported import source: {source}")
    if path.suffix.lower() not in BROKER_SUFFIXES:
        raise ImportUserError("Please upload the holdings file as CSV or Excel (.csv, .xlsx, .xls)")
    return broker_to_preview(parse_broker_statement(path, broker), broker, account_label)


def _job_id() -> int:
    p = argparse.ArgumentParser(prog="prebelljobs import_parse")
    p.add_argument("--job-id", type=int, required=True)
    a, _ = p.parse_known_args(JOB_ARGS)
    return a.job_id


@job("import_parse")
def import_parse():
    password = os.environ.pop("CAS_PASSWORD", None)
    job_id = _job_id()
    with connect() as conn:
        row = conn.execute(
            "select id, source, storage_path, account_label, status from import_job where id = %s",
            (job_id,),
        ).fetchone()
        if row is None:
            raise ImportParseFailed(f"import_job {job_id} not found")
        _, source, storage_path, account_label, status = row
        if status in ("committed", "cancelled"):
            raise ImportParseFailed(f"import_job {job_id} is already {status}")
        conn.execute("update import_job set status = 'parsing', error = null where id = %s", (job_id,))
        conn.commit()

        try:
            if not storage_path:
                raise ImportUserError("The uploaded file is missing; please upload it again")
            path = resolve_upload(storage_path)
            preview = build_preview(source, path, account_label, password)
            password = None
            map_rows(preview["rows"], DbLookup(conn))
            open_rows = [r for r in preview["rows"] if r["instrumentId"] is None and r["schemeCode"] is None]
            review = sum(1 for r in open_rows if r.get("candidates"))
            unmatched = len(open_rows) - review
            if review:
                preview["warnings"].append(
                    f"{review} fund(s) could not be matched for sure by name — pick the right scheme in the preview")
            if unmatched:
                preview["warnings"].append(
                    f"{unmatched} row(s) could not be matched to a known stock or fund")
        except Exception as exc:  # noqa: BLE001 — every failure must leave the row 'failed'
            password = None
            conn.rollback()
            msg = str(exc) if isinstance(exc, ImportUserError) else (
                f"Could not read this file (internal error: {type(exc).__name__})")
            if not isinstance(exc, ImportUserError):
                log.error("import_parse job %s: unexpected %s", job_id, type(exc).__name__)
            conn.execute("update import_job set status = 'failed', error = %s where id = %s", (msg, job_id))
            conn.commit()
            raise ImportParseFailed(f"import_job {job_id}: {msg}") from None

        conn.execute(
            "update import_job set status = 'preview_ready', preview = %s::jsonb, error = null where id = %s",
            (json.dumps(preview), job_id),
        )
        conn.commit()
    n = len(preview["rows"])
    log.info("import_parse job %s: %s row(s), %s account(s)", job_id, n, len(preview["accounts"]))
    return n, {"job_id": job_id, "rows": n}
