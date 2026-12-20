"""CLI: `uv run prebelljobs <job-name> [--list]`."""
import argparse
import logging
import sys

from prebelljobs.common.jobrun import run_job
from prebelljobs.registry import JOB_ARGS, JOBS, load_all


def main() -> None:
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(name)s: %(message)s")
    load_all()
    p = argparse.ArgumentParser(prog="prebelljobs")
    p.add_argument("job", nargs="?", help="job name")
    p.add_argument("--list", action="store_true", help="list jobs")
    # Extra args after the job name (e.g. `import_parse --job-id 5`) are left for the job to read
    # via prebelljobs.registry.JOB_ARGS.
    a, extra = p.parse_known_args()
    if a.list or not a.job:
        print("\n".join(sorted(JOBS)))
        return
    if a.job not in JOBS:
        sys.exit(f"unknown job {a.job!r}; use --list")
    JOB_ARGS[:] = extra
    sys.exit(run_job(a.job, JOBS[a.job]))
