"""Offline checks for the optional HTTPS Gateway session helper."""

from __future__ import annotations

import json
import ssl
import unittest
from unittest.mock import patch
import urllib.request

from lib.merchant_flow import FlowError
from lib.terminal_gateway import GatewayTerminalSession

TERMINAL = "/api/v1/merchant/outlets/06a2ad8d-3ac9-49bd-acab-5bb5d39a8ec2/terminal"
PROBE = "/api/v1/partner/checkout-sessions/082720da-c840-4ee5-b9b1-a70faeb39f33"

class GatewayTerminalSessionTest(unittest.TestCase):
    def session(self):
        return GatewayTerminalSession("https://gateway.example:8443", non_interactive=True, verbose=False)

    def test_merchant_jwt_only_on_merchant_routes(self):
        session = self.session()
        with patch.dict("os.environ", {"BNPL_MERCHANT_ACCESS_TOKEN": "header.claim.signature"}):
            with patch.object(session._client, "exchange", return_value=(200, "application/json", b"{}")) as exchange:
                session.request("GET", "/api/v1/merchant", actor="merchant")
                session.request(
                    "POST", TERMINAL, actor="merchant", body={"purchase_channel": "online"},
                    headers={"Idempotency-Key": "synthetic"},
                )
                for call in exchange.call_args_list:
                    request = call.args[0]
                    headers = {key.lower(): value for key, value in request.header_items()}
                    self.assertEqual(request.host, "gateway.example:8443")
                    self.assertEqual(headers["authorization"], "Bearer header.claim.signature")
                    self.assertFalse(any(h.startswith("x-auth-") for h in headers))
                self.assertEqual(json.loads(exchange.call_args.args[0].data), {"purchase_channel": "online"})

    def test_partner_probe_has_no_merchant_jwt(self):
        session = self.session()
        with patch.object(session, "secret", side_effect=AssertionError("probe must not request JWT")):
            with patch.object(session._client, "exchange", return_value=(404, "application/json", b"{}")) as exchange:
                session.request(
                    "GET", PROBE, statuses=(404,),
                    headers={"X-Terminal-Id": "123", "X-API-Key": "bnpl_test"},
                )
        headers = {key.lower(): val for key, val in exchange.call_args.args[0].header_items()}
        self.assertNotIn("authorization", headers)
        self.assertEqual(headers["x-terminal-id"], "123")
        self.assertEqual(headers["x-api-key"], "bnpl_test")

    def test_rejects_non_https_mixed_credentials_and_other_routes(self):
        for value in ("http://localhost:7080", "https://user@host", "https://host/path", "https://host/?a=b"):
            with self.subTest(value=value), self.assertRaises(FlowError):
                GatewayTerminalSession(value)
        session = self.session()
        with patch.object(session._client, "exchange") as exchange:
            for path, actor, headers in (
                ("/api/v1/admin/contracts", "merchant", {}),
                (TERMINAL, "merchant", {"X-API-Key": "bnpl_test"}),
                (TERMINAL, "merchant", {"X-Auth-Merchant-Id": "test"}),
                (PROBE, None, {"Authorization": "Bearer header.claim.signature"}),
            ):
                with self.subTest(path=path, headers=headers), self.assertRaises(FlowError):
                    session.request("GET", path, actor=actor, headers=headers)
            exchange.assert_not_called()

    def test_gateway_verifies_tls_and_does_not_redirect(self):
        session = self.session()
        tls = next(h for h in session._client.opener.handlers if isinstance(h, urllib.request.HTTPSHandler))
        self.assertTrue(tls._context.check_hostname)
        self.assertEqual(tls._context.verify_mode, ssl.CERT_REQUIRED)
        handler = next(h for h in session._client.opener.handlers if isinstance(h, urllib.request.HTTPRedirectHandler))
        self.assertIsNone(handler.redirect_request(None, None, 302, "", {}, "https://other.example/"))

if __name__ == "__main__":
    unittest.main()
