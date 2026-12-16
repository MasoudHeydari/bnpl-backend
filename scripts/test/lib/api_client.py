"""Bounded HTTP exchange for the shared, guarded BNPL test session."""

from __future__ import annotations

import urllib.error
import urllib.request


class APIClient:
    def __init__(self, opener: urllib.request.OpenerDirector, *, timeout: float) -> None:
        self.opener = opener
        self.timeout = timeout

    def exchange(
        self, request: urllib.request.Request, *, max_bytes: int | None = None
    ) -> tuple[int, str, bytes]:
        """Return status, MIME type, and bounded bytes without logging the wire data."""
        try:
            response = self.opener.open(request, timeout=self.timeout)
        except urllib.error.HTTPError as error:
            response = error
        with response:
            data = response.read() if max_bytes is None else response.read(max_bytes + 1)
            if max_bytes is not None and len(data) > max_bytes:
                raise ValueError("response exceeds size limit")
            return response.code, response.headers.get_content_type(), data
