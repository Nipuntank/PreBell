"""Job registry: any module under these packages that uses @job("name") is auto-registered.
Add a new file with @job — no central list to edit (avoids merge conflicts between phases)."""
import importlib
import pkgutil
from collections.abc import Callable

JOBS: dict[str, Callable] = {}
# Extra CLI args after the job name (set by cli.main), e.g. ["--job-id", "5"].
JOB_ARGS: list[str] = []

JOB_PACKAGES = [
    "prebelljobs.pipelines",
    "prebelljobs.importers",
    "prebelljobs.analytics",
    "prebelljobs.maintenance",
]


def job(name: str):
    def deco(fn):
        if name in JOBS:
            raise RuntimeError(f"duplicate job name {name!r}")
        JOBS[name] = fn
        return fn
    return deco


def load_all() -> None:
    for pkg_name in JOB_PACKAGES:
        pkg = importlib.import_module(pkg_name)
        for m in pkgutil.walk_packages(pkg.__path__, pkg_name + "."):
            importlib.import_module(m.name)
