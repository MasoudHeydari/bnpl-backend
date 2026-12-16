"""Use real Merchant and Partner authentication over a verified HTTPS origin."""

from __future__ import annotations

import re
import ssl
import urllib.request
from urllib.parse import urlsplit

from .merchant_flow import FlowError, FlowSession


_UUID = r"[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}"
_TERMINAL = rf"/api/v1/merchant/outlets/{_UUID}/terminal"
_PARTNER_PROBE = re.compile(rf"/api/v1/partner/checkout-sessions/{_UUID}")
_MERCHANT_ROUTES = {
    "GET": re.compile(rf"(?:/api/v1/merchant|{_TERMINAL})"),
    "POST": re.compile(rf"{_TERMINAL}(?:/credentials/(?:rotate|{_UUID}/retire))?"),
}
_BEARER = re.compile(r"[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+")


class GatewayTerminalSession(FlowSession):
    """Never sends fixture identity, and never mixes JWT and Partner credentials."""

    def __init__(self, base_url: str, *, ca_cert: str | None = None, **options):
        self._ca_cert = ca_cert
        self._merchant_token: str | None = None
        super().__init__(base_url, **options)

    @staticmethod
    def _request_origin(value: str) -> str:
        try:
            target = urlsplit(value)
            port = target.port
        except ValueError:
            raise FlowError("Gateway URL must be an HTTPS origin") from None
        if (
            target.scheme != "https" or not target.hostname or target.username is not None
            or target.password is not None or target.path not in {"", "/"}
            or port == 0 or any(ch in value for ch in "\\?#%@")
            or any(ord(ch) <= 32 or ord(ch) >= 127 for ch in value)
        ):
            raise FlowError("Gateway URL must be an HTTPS origin without path, credentials, query or fragment")
        return "https://" + target.netloc

    def _transport_handlers(self) -> tuple[urllib.request.BaseHandler, ...]:
        try:
            context = ssl.create_default_context()
            if self._ca_cert:
                context.load_verify_locations(cafile=self._ca_cert)
        except (OSError, ValueError):
            raise FlowError("Could not load the Gateway CA certificate") from None
        return (urllib.request.HTTPSHandler(context=context),)

    def _authorize(self, method: str, path: str, actor: str | None, req_headers: dict[str, str]) -> None:
        supplied = {key.lower() for key in req_headers}
        common = {"accept", "x-correlation-id", "x-request-id"}
        if actor == "merchant":
            route = _MERCHANT_ROUTES.get(method)
            if route is None or not route.fullmatch(path) or supplied - common - {"idempotency-key"}:
                raise FlowError("Only authenticated Merchant terminal routes are allowed in Gateway mode")
            if self._merchant_token is None:
                token = self.secret("BNPL_MERCHANT_ACCESS_TOKEN", "Merchant access JWT")
                if len(token) > 16384 or not _BEARER.fullmatch(token):
                    raise FlowError("Merchant access token must be a compact JWT, without the Bearer prefix")
                self._merchant_token = token
            req_headers["Authorization"] = "Bearer " + self._merchant_token
            return

        if (
            actor is not None or method != "GET" or not _PARTNER_PROBE.fullmatch(path)
            or supplied != common | {"x-terminal-id", "x-api-key"}
        ):
            raise FlowError("Only the Partner checkout read probe is allowed without Merchant authentication")
