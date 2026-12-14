"""Shared HTTP client for BNPL API smoke scripts."""

from __future__ import annotations

import json
import ssl
import sys
import uuid
import urllib.error
import urllib.request
from typing import Any

from . import cli_style


class APIClient:
    def __init__(
        self,
        base_url: str,
        ssl_context: ssl.SSLContext | None,
        *,
        verbose: bool = True,
        timeout: float = 60,
        opener: urllib.request.OpenerDirector | None = None,
    ) -> None:
        self.base_url = base_url.rstrip("/")
        self.ssl_context = ssl_context
        self.verbose = verbose
        self.timeout = timeout
        self.opener = opener

    def request(
        self,
        method: str,
        path: str,
        *,
        body: dict[str, Any] | None = None,
        headers: dict[str, str] | None = None,
        expect_statuses: set[int] | None = None,
        accept_any_status: bool = False,
    ) -> tuple[int, dict[str, Any]]:
        """Send an HTTP request. Verbose mode prints request and response data.

        expect_statuses: when set, status must be one of these (unless
        accept_any_status is true).
        accept_any_status: return whatever HTTP status the server sent without
        treating 4xx/5xx as a hard script failure (useful for auth probes).
        """
        url = f"{self.base_url}{path}"
        payload = None if body is None else json.dumps(body).encode("utf-8")
        req_headers = {
            "Accept": "application/json",
            "X-Correlation-Id": str(uuid.uuid4()),
            "X-Request-Id": str(uuid.uuid4()),
            "X-Trace-Id": str(uuid.uuid4()),
        }
        if body is not None:
            req_headers["Content-Type"] = "application/json"

        if headers:
            req_headers.update(headers)

        if self.verbose:
            cli_style.print_request(method, url, req_headers, body)

        request = urllib.request.Request(url, data=payload, headers=req_headers, method=method)
        try:
            status, _, data = self.exchange(request)
            raw = data.decode("utf-8", errors="replace")
        except (OSError, ValueError) as err:
            message = f"request failed: {method} {url}: {err}" if self.verbose else "gateway request failed"
            print(cli_style.err(message), file=sys.stderr)
            raise SystemExit(1) from err

        try:
            parsed: Any = json.loads(raw) if raw else {}
        except json.JSONDecodeError:
            if self.verbose:
                cli_style.print_response(method, url, status, raw, file=sys.stderr)
            print(cli_style.err("response is not JSON"), file=sys.stderr)
            raise SystemExit(1)

        if not isinstance(parsed, dict):
            if self.verbose:
                cli_style.print_response(method, url, status, parsed, file=sys.stderr)
            print(cli_style.err("response JSON root must be an object"), file=sys.stderr)
            raise SystemExit(1)

        if self.verbose:
            cli_style.print_response(method, url, status, parsed)

        if (
            not accept_any_status
            and (status >= 400 if expect_statuses is None else status not in expect_statuses)
        ):
            expected = "a success response" if expect_statuses is None else str(sorted(expect_statuses))
            raise SystemExit(f"expected HTTP {expected}, got {status}")

        return status, parsed

    def exchange(
        self, request: urllib.request.Request, *, max_bytes: int | None = None
    ) -> tuple[int, str, bytes]:
        """Return status, MIME type, and bounded bytes without logging the wire data."""
        try:
            response = (
                self.opener.open(request, timeout=self.timeout)
                if self.opener is not None
                else urllib.request.urlopen(request, context=self.ssl_context, timeout=self.timeout)
            )
        except urllib.error.HTTPError as error:
            response = error
        with response:
            data = response.read() if max_bytes is None else response.read(max_bytes + 1)
            if max_bytes is not None and len(data) > max_bytes:
                raise ValueError("response exceeds size limit")
            return response.code, response.headers.get_content_type(), data
