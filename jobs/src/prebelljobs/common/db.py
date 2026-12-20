"""Postgres connection helper (psycopg 3)."""
from contextlib import contextmanager

import psycopg

from .config import settings


@contextmanager
def connect():
    with psycopg.connect(settings().database_url, autocommit=False) as conn:
        yield conn
