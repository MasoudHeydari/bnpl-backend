"""Construct test-scoped actors from fixture IDs, not user-supplied permissions."""

from __future__ import annotations

import json
import os
import re
import uuid
from urllib.parse import urlsplit

from .auth_routes import ROUTES


class AuthFixtureError(ValueError):
    """The isolated actor or authorized test operation is not configured."""


_ACTORS = frozenset({"merchant", "customer", "admin", "maker", "checker", "validator", "signer"})
_SEPARATE = frozenset({"maker", "checker", "validator", "signer"})
_COMPILED = tuple(
    (
        method,
        re.compile("/".join("[^/]+" if part.startswith(":") else re.escape(part) for part in path.split("/"))),
        actors,
        permissions,
        workspace,
    )
    for method, path, actors, permissions, workspace in ROUTES
)


def _uuid(value: str, name: str) -> str:
    try:
        result = uuid.UUID(value)
        if result.int:
            return str(result)
    except (AttributeError, TypeError, ValueError):
        pass
    raise AuthFixtureError(f"{name} must be a nonzero UUID") from None


def _identifier(name: str, fallback: str = "") -> str:
    return _uuid(os.getenv(name) or (os.getenv(fallback) if fallback else ""), name)


def actor_headers(actor: str, method: str, path: str) -> dict[str, str]:
    if actor not in _ACTORS:
        raise AuthFixtureError("unknown test actor")
    route_path = urlsplit(path).path
    access = next(
        ((permissions, workspace) for verb, pattern, actors, permissions, workspace in _COMPILED
         if method == verb and actor in actors and pattern.fullmatch(route_path)), None,
    )
    if access is None:
        raise AuthFixtureError("This actor is not assigned to the requested test operation")

    prefix = f"BNPL_{actor.upper()}"
    subject = _identifier(prefix + "_SUBJECT_ID")
    if actor in _SEPARATE:
        for other in _SEPARATE - {actor}:
            name = f"BNPL_{other.upper()}_SUBJECT_ID"
            if os.getenv(name) and subject == _identifier(name):
                raise AuthFixtureError("Maker, Checker, Validator and Signer fixture subjects must be distinct")

    permissions, workspace = access
    headers = {
        "X-Auth-Subject-Id": subject,
        "X-Auth-Tenant-Id": _identifier(prefix + "_TENANT_ID", "BNPL_TEST_TENANT_ID"),
        "X-Auth-Context-Id": _identifier(prefix + "_CONTEXT_ID", "BNPL_TEST_CONTEXT_ID"),
        "X-Auth-Permissions": ",".join(permissions),
    }
    if not workspace:
        return headers

    scope = os.getenv(prefix + "_OUTLET_SCOPE") or os.getenv("BNPL_MERCHANT_OUTLET_SCOPE")
    if scope not in {"ALL_OUTLETS", "SELECTED_OUTLETS"}:
        raise AuthFixtureError("BNPL_MERCHANT_OUTLET_SCOPE must be ALL_OUTLETS or SELECTED_OUTLETS")
    raw = os.getenv(prefix + "_OUTLET_IDS") or os.getenv("BNPL_MERCHANT_OUTLET_IDS")
    try:
        parsed = json.loads(raw or "")
        if not isinstance(parsed, list):
            raise ValueError
        ids = [_uuid(value, "Outlet scope entry") for value in parsed]
        if len(set(ids)) != len(ids) or (scope == "ALL_OUTLETS" and ids):
            raise ValueError
    except (ValueError, AuthFixtureError):
        raise AuthFixtureError("BNPL_MERCHANT_OUTLET_IDS must be a JSON UUID array consistent with outlet scope") from None
    headers.update({
        "X-Auth-Merchant-Id": _identifier(prefix + "_EXTERNAL_MERCHANT_ID", "BNPL_EXTERNAL_MERCHANT_ID"),
        "X-Auth-Outlet-Scope": scope,
        "X-Auth-Outlet-Ids": json.dumps(ids, separators=(",", ":")),
    })
    return headers
