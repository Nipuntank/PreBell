import copy
import json

import pytest
from casparser.types import CASData, NSDLCASData
from conftest import FAKE_EMAIL, FAKE_NAME, FAKE_PAN, load_json

from prebelljobs.importers import cas
from prebelljobs.importers.cas import cas_to_preview, parse_cas_pdf
from prebelljobs.importers.util import ImportUserError


def dumped(name, model):
    """Round-trip through the casparser model so the fixture matches its real output shape."""
    return model.model_validate(load_json(name)).model_dump(mode="json", by_alias=True)


@pytest.fixture
def cams():
    return dumped("cas_cams_detailed.json", CASData)


@pytest.fixture
def nsdl():
    return dumped("cas_nsdl.json", NSDLCASData)


def assert_no_pii(preview):
    s = json.dumps(preview)
    for secret in (FAKE_PAN, FAKE_NAME, FAKE_EMAIL, "9999900000", "Fake Street",
                   "1234567890", "9876543", "IN300123", "10234567", "12081600", "87654321", "77775555"):
        assert secret not in s, secret


def test_cams_accounts(cams):
    p = cas_to_preview(cams)
    assert p["source"] == "cas_pdf" and p["fileType"] == "CAMS" and p["version"] == 1
    assert p["statementDate"] == "2026-11-30"
    assert p["accounts"] == [
        {"key": "cams:9012", "kind": "mf_folio", "provider": "cams", "label": "PPFAS folio …9012",
         "externalRefMasked": "XXXX9012"},
        {"key": "kfintech:6543", "kind": "mf_folio", "provider": "kfintech",
         "label": "Mirae Asset folio …6543", "externalRefMasked": "XXXX6543"},
    ]
    assert_no_pii(p)


def test_cams_rows(cams):
    p = cas_to_preview(cams)
    rows = {r["isin"]: r for r in p["rows"]}
    # closed scheme without transactions is dropped; fully redeemed one with history is kept
    assert set(rows) == {"INF879O01027", "INF769K01AX2", "INF769K01DM9"}
    assert [r["rowId"] for r in p["rows"]] == ["r1", "r2", "r3"]
    pp = rows["INF879O01027"]
    assert pp["schemeCode"] == 122639 and pp["assetType"] == "mf"
    assert pp["qty"] == "19.245" and pp["price"] == "80.1234" and pp["value"] == "1541.98"
    assert pp["costTotal"] == "750" and pp["avgCost"] == "38.9712"  # 750 / 19.245
    assert pp["txnsComplete"] is True
    kinds = [(t["kind"], t["qty"], t["amount"]) for t in pp["txns"]]
    # stamp duty folded into the purchase; STT skipped; dividend has qty 0; redemption positive
    assert kinds == [("buy", "12.345", "500.03"), ("sip", "11.9", "500"), ("dividend", "0", "25"),
                     ("redeem", "5", "250")]
    assert all(len(t["externalId"]) == 40 for t in pp["txns"])
    assert len({t["externalId"] for t in pp["txns"]}) == 4

    mirae = rows["INF769K01AX2"]
    assert mirae["txnsComplete"] is False  # opening balance > 0
    assert mirae["txns"][0]["kind"] == "sip"
    elss = rows["INF769K01DM9"]
    assert elss["qty"] == "0" and elss["txnsComplete"] is True and elss["avgCost"] is None
    assert [t["kind"] for t in elss["txns"]] == ["buy", "redeem"]


def test_cams_warnings_are_generic(cams):
    p = cas_to_preview(cams)
    assert any("mismatch" in w for w in p["warnings"])
    assert not any("Folio" in w or "1234567890" in w for w in p["warnings"])


def test_external_ids_stable_and_seq(cams):
    a = cas_to_preview(cams)
    b = cas_to_preview(copy.deepcopy(cams))
    assert [t["externalId"] for t in a["rows"][0]["txns"]] == [t["externalId"] for t in b["rows"][0]["txns"]]
    # two identical txns on the same day get distinct ids
    s = cams["folios"][0]["schemes"][0]
    s["transactions"].append(dict(s["transactions"][2]))
    s["transactions"].append(dict(s["transactions"][2]))
    ids = [t["externalId"] for t in cas_to_preview(cams)["rows"][0]["txns"] if t["kind"] == "sip"]
    assert len(ids) == 3 and len(set(ids)) == 3


def test_txn_kind_mapping():
    base = {"description": "x", "nav": "10", "balance": None, "dividend_rate": None, "gift_folio": None}
    txns = [
        {**base, "date": "2024-01-01", "type": t, "units": u, "amount": a}
        for t, u, a in [
            ("SWITCH_IN", "5", "50"), ("SWITCH_IN_MERGER", "1", "10"), ("SWITCH_OUT", "-1", "-10"),
            ("SWITCH_OUT_MERGER", "-1", "-10"), ("DIVIDEND_REINVEST", "1", "10"), ("GIFT_IN", "2", "20"),
            ("GIFT_OUT", "-1", "-10"), ("REVERSAL", "-1", "-10"), ("REVERSAL", "1", "10"),
            ("TDS_TAX", None, "1"), ("MISC", None, None), ("SEGREGATION", "1", "0"), ("UNKNOWN", "1", "1"),
        ]
    ]
    data = {"statement_period": {"from": "01-Jan-2024", "to": "31-Jan-2024"}, "file_type": "KFINTECH",
            "folios": [{"folio": "11112222", "amc": "Test Mutual Fund", "schemes": [{
                "scheme": "Test Fund", "rta": "KFINTECH", "isin": "INF000000001", "amfi": None, "open": "0",
                "close": "5", "valuation": {"nav": "10", "value": "50", "cost": None}, "transactions": txns}]}]}
    row = cas_to_preview(data)["rows"][0]
    assert [t["kind"] for t in row["txns"]] == [
        "switch_in", "switch_in", "switch_out", "switch_out", "buy", "buy", "redeem", "redeem", "buy"]
    assert all(not t["qty"].startswith("-") and not t["amount"].startswith("-") for t in row["txns"])
    assert row["avgCost"] is None and row["schemeCode"] is None
    # signed units of ALL txns (incl. skipped segregation/unknown) = 8, close = 5 -> not complete
    assert row["txnsComplete"] is False


def test_txns_incomplete_when_units_mismatch(cams):
    cams["folios"][0]["schemes"][0]["close"] = "25.000"
    row = cas_to_preview(cams)["rows"][0]
    assert row["txnsComplete"] is False
    assert row["txns"]  # txns kept so Go can decide


def test_folio_key_collision():
    def folio(no):
        return {"folio": no, "amc": "X Mutual Fund", "schemes": [{
            "scheme": "S", "rta": "CAMS", "isin": "INF111111111", "amfi": "1", "open": "0", "close": "1",
            "valuation": {"nav": "1", "value": "1", "cost": "1"}, "transactions": []}]}
    data = {"statement_period": {"from": "", "to": "30-Nov-2026"}, "file_type": "CAMS",
            "folios": [folio("10001234"), folio("20001234")]}
    keys = [a["key"] for a in cas_to_preview(data)["accounts"]]
    assert keys == ["cams:1234", "cams:1234-2"]


def test_nsdl(nsdl):
    p = cas_to_preview(nsdl)
    assert p["fileType"] == "NSDL" and p["statementDate"] == "2026-11-30"
    assert [(a["key"], a["kind"], a["provider"], a["label"], a["externalRefMasked"]) for a in p["accounts"]] == [
        ("nsdl:4567", "demat", "nsdl", "NSDL demat …4567", "XXXX4567"),
        ("cdsl:4321", "demat", "cdsl", "CDSL demat …4321", "XXXX4321"),
        ("nsdl:mf-5531", "mf_folio", "nsdl", "MF folio …5531", "XXXX5531"),
    ]
    rows = {(r["accountKey"], r["isin"]): r for r in p["rows"]}
    assert len(rows) == 5  # zero-share RELIANCE dropped, bond skipped
    infy = rows[("nsdl:4567", "INE009A01021")]
    assert infy["assetType"] == "equity" and infy["symbol"] == "INFY" and infy["qty"] == "10"
    assert infy["avgCost"] is None and infy["costTotal"] is None and infy["price"] == "1500.1"
    etf = rows[("nsdl:4567", "INF204KB14I2")]
    assert etf["assetType"] == "equity" and etf["symbol"] == "NIFTYBEES"
    mf = rows[("nsdl:4567", "INF179K01WA6")]
    assert mf["assetType"] == "mf" and mf["schemeCode"] == 119063
    assert mf["qty"] == "100.123" and mf["price"] == "230.5" and mf["avgCost"] == "200"
    assert mf["costTotal"] == "20024.6"
    assert rows[("cdsl:4321", "INE467B01029")]["qty"] == "5"
    assert rows[("nsdl:mf-5531", "INF769K01AX2")]["costTotal"] == "9000"
    assert p["warnings"] == ["Skipped 1 bond holding(s); bonds are not supported yet"]
    assert all(r["txns"] == [] and r["txnsComplete"] is False for r in p["rows"])
    assert_no_pii(p)


def test_nps_warning(nsdl):
    nsdl["nps"] = {"pran": "110012345678", "nps_sp": "PROT", "value": "100",
                   "schemes": [{"scheme": "SBI E", "units": "1", "nav": "100", "value": "100"}]}
    p = cas_to_preview(nsdl)
    assert any("NPS" in w and "1 scheme" in w for w in p["warnings"])
    assert "110012345678" not in json.dumps(p)


def test_parse_cas_pdf_wrong_password(monkeypatch, tmp_path):
    import casparser
    from casparser.exceptions import IncorrectPasswordError

    def boom(path, password):
        raise IncorrectPasswordError("Incorrect PDF password!")

    monkeypatch.setattr(casparser, "read_cas_pdf", boom)
    with pytest.raises(ImportUserError, match="^Wrong PDF password$") as ei:
        parse_cas_pdf(tmp_path / "x.pdf", "s3cret-pass")
    assert "s3cret-pass" not in str(ei.value)
    with pytest.raises(ImportUserError, match="password protected"):
        parse_cas_pdf(tmp_path / "x.pdf", None)


def test_parse_cas_pdf_other_errors(monkeypatch, tmp_path):
    import casparser
    from casparser.exceptions import CASParseError

    def unknown(path, password):
        raise CASParseError("Could not identify the CAS issuer.")

    monkeypatch.setattr(casparser, "read_cas_pdf", unknown)
    with pytest.raises(ImportUserError, match="Not a supported CAS"):
        parse_cas_pdf(tmp_path / "x.pdf", "pw")

    def internal(path, password):
        raise ValueError("row text with Ravi Testkumar ABCDE1234F")

    monkeypatch.setattr(casparser, "read_cas_pdf", internal)
    with pytest.raises(ImportUserError) as ei:
        parse_cas_pdf(tmp_path / "x.pdf", "pw")
    assert FAKE_PAN not in str(ei.value) and "ValueError" in str(ei.value)


def test_parse_cas_pdf_dumps_model(monkeypatch, tmp_path):
    import casparser

    model = NSDLCASData.model_validate(load_json("cas_nsdl.json"))
    monkeypatch.setattr(casparser, "read_cas_pdf", lambda path, password: model)
    d = parse_cas_pdf(tmp_path / "x.pdf", "pw")
    assert isinstance(d, dict) and d["statement_period"]["from"] == "01-Nov-2026"
    assert cas_to_preview(d)["rows"]


def test_module_has_no_print():
    import inspect
    assert "print(" not in inspect.getsource(cas)
