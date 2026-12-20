import shutil

import pytest
from conftest import load_json

from prebelljobs.importers import import_parse
from prebelljobs.importers.import_parse import build_preview, resolve_upload
from prebelljobs.importers.util import ImportUserError


def test_resolve_upload(tmp_path, monkeypatch, fixtures):
    monkeypatch.setenv("VAR_DIR", str(tmp_path))
    (tmp_path / "uploads").mkdir()
    shutil.copy(fixtures / "angel_holdings.csv", tmp_path / "uploads" / "abc.csv")
    assert resolve_upload("uploads/abc.csv") == (tmp_path / "uploads" / "abc.csv").resolve()
    with pytest.raises(ImportUserError, match="missing"):
        resolve_upload("uploads/nope.csv")
    with pytest.raises(ImportUserError, match="Invalid"):
        resolve_upload("../etc/passwd")


def test_build_preview_broker(fixtures):
    p = build_preview("csv_zerodha", fixtures / "zerodha_console_holdings.xlsx", "Dad's Zerodha", None)
    assert p["source"] == "csv_zerodha" and p["accounts"][0]["label"] == "Dad's Zerodha"
    assert p["statementDate"] == "2026-11-30" and len(p["rows"]) == 4
    with pytest.raises(ImportUserError, match="CSV or Excel"):
        build_preview("csv_groww", fixtures / "cas_nsdl.json", None, None)


def test_build_preview_cas(monkeypatch, tmp_path):
    monkeypatch.setattr(import_parse, "parse_cas_pdf", lambda path, pw: load_json("cas_nsdl.json"))
    p = build_preview("cas_pdf", tmp_path / "x.pdf", None, "pw")
    assert p["fileType"] == "NSDL" and len(p["accounts"]) == 3


def test_job_is_registered():
    from prebelljobs.registry import JOBS, load_all
    load_all()
    assert "import_parse" in JOBS
