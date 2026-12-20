import json
from pathlib import Path

import pytest

FIXTURES = Path(__file__).parent / "fixtures"

FAKE_PAN = "ABCDE1234F"
FAKE_NAME = "Ravi Testkumar"
FAKE_EMAIL = "ravi.testkumar@example.com"


@pytest.fixture
def fixtures() -> Path:
    return FIXTURES


def load_json(name: str) -> dict:
    return json.loads((FIXTURES / name).read_text())
