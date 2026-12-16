"""Direct BNPL base-URL helpers for the smoke scripts."""

from __future__ import annotations

import re
from urllib.parse import urlsplit

DEFAULT_BASE_URL = "http://127.0.0.1:7080"

class TargetError(ValueError):
    """The configured BNPL_BASE_URL is not a usable direct origin."""

def direct_origin(value: str) -> str:
    """Normalize a loopback HTTP origin used by the smoke scripts."""
    if not value or re.fullmatch(r"http://(?:127\.0\.0\.1|localhost)(?::[0-9]{1,5})?/?", value) is None:
        raise TargetError("BNPL_BASE_URL must be direct HTTP on 127.0.0.1, with no path or credentials")
    try:
        port = urlsplit(value).port
    except ValueError:
        raise TargetError("BNPL_BASE_URL contains an invalid port") from None
    if port == 0:
        raise TargetError("BNPL_BASE_URL must use a nonzero port")
    return f"http://127.0.0.1:{port or 80}"
