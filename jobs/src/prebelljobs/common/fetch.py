"""HTTP helpers for public data sources (NSE, AMFI, IBJA, mfapi.in).

Be gentle: one shared client per job, browser User-Agent, small retry with back-off,
and callers cache raw files under var/raw (see rawstore.py) so re-runs don't re-download.
"""
from __future__ import annotations

import logging
import time
from typing import Self

import httpx

from .config import settings

log = logging.getLogger(__name__)

# NSE moved its website/API host to nseindia.in (nseindia.com 301-redirects API calls there).
# Static archives (bhavcopy, equity lists) stay on nsearchives.nseindia.com.
NSE_WEB = "https://www.nseindia.in"
NSE_ARCHIVES = "https://nsearchives.nseindia.com"


def client(timeout: float = 60.0, **headers: str) -> httpx.Client:
    h = {
        "User-Agent": settings().user_agent,
        "Accept": "*/*",
        "Accept-Language": "en-US,en;q=0.9",
    }
    h.update(headers)
    return httpx.Client(headers=h, timeout=timeout, follow_redirects=True)


def get(c: httpx.Client, url: str, *, retries: int = 2, ok_404: bool = False, **kw) -> httpx.Response | None:
    """GET with a short back-off. Returns None on 404 when ok_404 (file not published yet)."""
    last: Exception | None = None
    for attempt in range(retries + 1):
        try:
            r = c.get(url, **kw)
            if r.status_code == 404 and ok_404:
                return None
            r.raise_for_status()
            return r
        except httpx.HTTPError as exc:
            last = exc
            if isinstance(exc, httpx.HTTPStatusError) and exc.response.status_code in (400, 401, 404):
                break
            wait = 2 * (attempt + 1)
            log.warning("GET %s failed (%s); retry in %ss", url, exc, wait)
            time.sleep(wait)
    assert last is not None
    raise last


class NseSession:
    """NSE JSON APIs need the cookies the website sets; warm up once, then call /api/... ."""

    def __init__(self) -> None:
        self.c = client(Referer=NSE_WEB + "/")
        self._warm = False

    def __enter__(self) -> Self:
        return self

    def __exit__(self, *exc) -> None:
        self.c.close()

    def warm(self) -> None:
        if self._warm:
            return
        try:  # the homepage may 403 for bots but still sets the cookies the API needs
            self.c.get(NSE_WEB + "/", headers={"Accept": "text/html"})
        except httpx.HTTPError as exc:
            log.info("NSE warm-up: %s (continuing)", exc)
        self._warm = True
        time.sleep(1)

    def api(self, path: str, referer_path: str = "/") -> httpx.Response:
        self.warm()
        return get(self.c, NSE_WEB + path, headers={"Accept": "application/json", "Referer": NSE_WEB + referer_path})

    def archive(self, path: str, ok_404: bool = False) -> httpx.Response | None:
        return get(self.c, NSE_ARCHIVES + path, ok_404=ok_404)
