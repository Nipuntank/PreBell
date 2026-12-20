"""Settings from environment (loads jobs/.env in local dev)."""
import os
from dataclasses import dataclass
from pathlib import Path
from zoneinfo import ZoneInfo

from dotenv import load_dotenv

load_dotenv(Path(__file__).resolve().parents[3] / ".env")

IST = ZoneInfo("Asia/Kolkata")


@dataclass(frozen=True)
class Settings:
    database_url: str
    raw_dir: Path          # local stand-in for R2 raw/ until R2 is set up
    archive_dir: Path      # local stand-in for R2 archive/
    user_agent: str


def settings() -> Settings:
    root = Path(__file__).resolve().parents[3]
    return Settings(
        database_url=os.environ.get(
            "DATABASE_URL", "postgresql://postgres:postgres@127.0.0.1:54322/postgres"
        ),
        raw_dir=Path(os.environ.get("RAW_DIR", root / "var" / "raw")),
        archive_dir=Path(os.environ.get("ARCHIVE_DIR", root / "var" / "archive")),
        user_agent=os.environ.get(
            "HTTP_USER_AGENT",
            "Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0) AppleWebKit/537.36 (KHTML, like Gecko) "
            "Chrome/126.0 Safari/537.36",
        ),
    )
