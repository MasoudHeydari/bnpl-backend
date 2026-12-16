"""Offline contract tests through a disposable loopback HTTP server."""

from __future__ import annotations

from contextlib import contextmanager, redirect_stdout
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from io import StringIO
import json
import os
from pathlib import Path
import tempfile
from threading import Thread
import unittest
from unittest.mock import patch

import hosted_confirm_flow
import checkout_negative_flow
import development_payment_flow
import payment_link_checkout_flow
from checkout_cli import private_handoff
from checkout_steps import CheckoutError, HOSTED, PARTNER, fake_session, poll
from lib.merchant_flow import FlowError, FlowSession


TOKEN = "cs_" + "a" * 64
LINK = "mpl_" + "b" * 42 + "A"
OUTLET = "0b486eb7-31a7-4a32-808b-900becbb0cf2"
KEY = "bnpl_sample_issued_terminal_credential"
CODE = "654321"


@contextmanager
def loopback(replies):
    calls = []

    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *_):
            pass

        def do_GET(self):
            self.respond()

        def do_POST(self):
            self.respond()

        def do_PUT(self):
            self.respond()

        def respond(self):
            body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
            calls.append((self.command, self.path, dict(self.headers), json.loads(body) if body else None))
            status, reply = replies.get((self.command, self.path), (404, {"code": "UNEXPECTED_ROUTE"}))
            raw = json.dumps(reply).encode()
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)

    server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    thread = Thread(target=server.serve_forever, kwargs={"poll_interval": 0.01}, daemon=True)
    thread.start()
    try:
        yield f"http://127.0.0.1:{server.server_port}", calls
    finally:
        server.shutdown()
        thread.join()
        server.server_close()


def d(**fields):
    return 200, {"data": fields}


class CheckoutFlowTests(unittest.TestCase):
    def run_main(self, main, base, args, env, *, actor_calls=None, file_settings=""):
        capture = StringIO()
        request = FlowSession.request

        def observe(session, method, path, *, actor=None, **kwargs):
            if actor_calls is not None:
                actor_calls.append((method, path, actor))
            # The shared client/guard tests cover isolated actor resolution.
            # Here the HTTP fixture checks the checkout path/DTO and credentials.
            return request(session, method, path, **kwargs)

        with (tempfile.NamedTemporaryFile(mode="w", encoding="utf-8") as settings,
              patch.dict(os.environ, {"BNPL_TEST_ISOLATED": "1", **env}, clear=True),
              patch.object(FlowSession, "request", observe),
              patch("lib.merchant_flow.verify_test_listener"),
              redirect_stdout(capture)):
            settings.write(file_settings)
            settings.flush()
            main(["--env-file", settings.name, "--base-url", base, "--non-interactive", "--confirm-write", *args])
        return capture.getvalue()

    def test_hosted_resume_verifies_deferred_purchase_without_payment_attempt(self):
        hosted = HOSTED + TOKEN
        partner = PARTNER + "/" + TOKEN
        partner_reads = iter([d(status="open", merchant_order_id="order"), d(status="verify_pending", merchant_order_id="order")])
        class Replies(dict):
            def get(self, pair, default):
                if pair == ("GET", partner):
                    return next(partner_reads)
                return super().get(pair, default)
        replies = Replies({
            ("GET", hosted): d(status="open", evaluation_generation=3, offer={"outcome": "approved"}),
            ("POST", hosted + "/confirm"): d(status="verify_pending", payment_required=False, reconfirm_required=False),
            ("GET", hosted + "/confirmation-status"): d(status="verify_pending"),
            ("POST", partner + "/verify"): d(status="completed", merchant_order_id="order"),
        })
        with loopback(replies) as (base, calls):
            log = self.run_main(hosted_confirm_flow.main, base, ["--resume", "--otp-already-issued"], {
                "BNPL_TERMINAL_ID": "123", "BNPL_API_KEY": KEY, "BNPL_CHECKOUT_TOKEN": TOKEN, "BNPL_CHECKOUT_OTP": CODE,
            }, file_settings="BNPL_AMOUNT_MINOR=\nBNPL_CREDIT_KIND=\nBNPL_FAKE_OUTCOME=\n")
        self.assertEqual([call[:2] for call in calls], [
            ("GET", partner), ("GET", hosted), ("POST", hosted + "/confirm"),
            ("GET", hosted + "/confirmation-status"), ("GET", partner), ("POST", partner + "/verify"),
        ])
        self.assertEqual(calls[2][3], {"evaluation_generation": 3, "otp": CODE})
        self.assertIsNone(calls[2][2].get("X-Api-Key"))
        self.assertEqual(calls[-1][2]["X-Api-Key"], KEY)
        self.assertEqual(calls[-1][3], {"merchant_order_id": "order"})
        for value in (KEY, TOKEN, CODE):
            self.assertNotIn(value, log)

    def test_payment_link_auth_no_otp_and_server_selected_generation(self):
        root = "/api/v1/payment/links"
        public = root + "/" + LINK
        path = root + "/checkout/sessions/" + TOKEN
        reads = iter([d(status="open", evaluation_generation=1), d(status="completed")])
        class Replies(dict):
            def get(self, pair, default):
                if pair == ("GET", path):
                    return next(reads)
                return super().get(pair, default)
        replies = Replies({
            ("GET", public): d(merchant_display_name="Offline merchant"),
            ("POST", public + "/checkout/sessions"): (201, {"data": {
                "checkout_session_token": TOKEN, "purchase_channel": "payment_link",
            }}),
            ("PUT", path + "/selection"): d(offer={"outcome": "approved"}, evaluation_generation=2),
            ("POST", path + "/confirm"): d(status="completed", payment_required=False),
        })
        actor_calls = []
        with loopback(replies) as (base, calls):
            log = self.run_main(payment_link_checkout_flow.main, base,
                                ["--kind", "pay_next_month", "--amount-minor", "1000", "--idempotency-key", "stable"],
                                {"BNPL_AMOUNT_MINOR": "500"},
                                actor_calls=actor_calls,
                                file_settings=f"BNPL_PAYMENT_LINK_TOKEN={LINK}\nBNPL_AMOUNT_MINOR=999\n")
        self.assertEqual(actor_calls[0], ("GET", public, None))
        self.assertEqual(actor_calls[1:], [(method, path, "customer") for method, path, _, _ in calls[1:]])
        self.assertTrue(all(call[2].get("Authorization") is None for call in calls))
        self.assertEqual(calls[1][2]["Idempotency-Key"], "stable")
        self.assertEqual(calls[1][3], {"requested_amount_minor": 1000, "currency": "IRR"})
        for _, _, headers, payload in calls:
            self.assertFalse(any(name.lower().startswith("x-auth-") for name in headers))
            if isinstance(payload, dict):
                self.assertNotIn("customer_phone", payload)
        self.assertEqual(calls[3][3], {"credit_kind": "pay_next_month", "expected_evaluation_generation": 1})
        self.assertEqual(calls[4][3], {"evaluation_generation": 2})
        for value in (TOKEN, LINK):
            self.assertNotIn(value, log)

    def test_prepare_replay_keeps_order_and_key_and_does_not_confirm(self):
        class Replies(dict):
            def get(self, pair, default):
                if pair == ("POST", PARTNER):
                    seen[0] += 1
                    return (201 if seen[0] == 1 else 200, {"data": {"checkout_session_id": TOKEN}})
                return super().get(pair, default)
        seen = [0]
        args = ["idempotent-replay", "--outlet-id", OUTLET, "--amount-minor", "1000",
                "--order-id", "order-correlation-23", "--idempotency-key", "stable-23",
                "--destination", "test-return"]
        with loopback(Replies()) as (base, calls):
            log = self.run_main(checkout_negative_flow.main, base, args, {
                "BNPL_CUSTOMER_PHONE": "+989120000123", "BNPL_API_KEY": KEY, "BNPL_TERMINAL_ID": "123",
            })
        self.assertEqual([entry[:2] for entry in calls], [("POST", PARTNER), ("POST", PARTNER)])
        self.assertEqual(calls[0][3], calls[1][3])
        self.assertEqual(calls[1][3]["idempotency_key"], "stable-23")
        self.assertEqual(calls[1][3]["outlet_id"], OUTLET)
        for value in (TOKEN, KEY, "+989120000123"):
            self.assertNotIn(value, log)

    def test_fake_publish_202_does_not_claim_purchase_completed(self):
        control_path = "/control/payments/" + OUTLET
        with loopback({("POST", control_path): (202, {"published": True})}) as (base, calls):
            log = self.run_main(development_payment_flow.main, base, [
                "--fake-control-base", base, "--fake-outcome", "success",
            ], {"BNPL_DEV_CONTROL_TOKEN": "secret-authorized-local-token",
                "BNPL_PAYMENT_REDIRECT": base + "/fake-payment/" + OUTLET})
        self.assertEqual(calls[0][:2], ("POST", control_path))
        self.assertEqual(calls[0][2]["Authorization"], "Bearer secret-authorized-local-token")
        self.assertEqual(calls[0][3], {"outcome": "success"})
        self.assertIn("not confirmation", log)
        self.assertNotIn("secret-authorized-local-token", log)
        self.assertNotIn(OUTLET, log)

    def test_non_interactive_missing_kind_fails_before_network(self):
        with loopback({}) as (base, calls):
            with self.assertRaises(CheckoutError):
                self.run_main(payment_link_checkout_flow.main, base, ["--amount-minor", "1"], {})
        self.assertEqual(calls, [])

    def test_non_loopback_and_tls_not_accepted(self):
        for origin in ("http://example.test", "https://127.0.0.1:7080"):
            with self.subTest(origin=origin), self.assertRaises(FlowError):
                self.run_main(payment_link_checkout_flow.main, origin,
                              ["--kind", "pay_next_month", "--amount-minor", "1"], {})

    def test_official_entry_rejects_missing_isolation_before_http(self):
        with (loopback({}) as (base, calls),
              tempfile.NamedTemporaryFile() as settings,
              patch.dict(os.environ, {"BNPL_PAYMENT_LINK_TOKEN": LINK}, clear=True),
              redirect_stdout(StringIO())):
            with self.assertRaisesRegex(FlowError, "BNPL_TEST_ISOLATED"):
                payment_link_checkout_flow.main([
                    "--env-file", settings.name, "--base-url", base, "--non-interactive",
                    "--confirm-write", "--idempotency-key", "stable", "--kind", "pay_next_month",
                    "--amount-minor", "1",
                ])
        self.assertEqual(calls, [])

    def test_credential_handoff_is_private_and_not_printed(self):
        capture = StringIO()
        with redirect_stdout(capture):
            private_handoff("checkout-token", TOKEN)
        self.assertNotIn(TOKEN, capture.getvalue())
        filename = next(part for part in capture.getvalue().split() if part.startswith("/tmp/")).rstrip(";")
        path = Path(filename)
        try:
            self.assertEqual(path.stat().st_mode & 0o777, 0o600)
            self.assertEqual(path.read_text().strip(), TOKEN)
        finally:
            path.unlink()

    def test_provider_identity_and_bounded_status_poll(self):
        candidate = "http://127.0.0.1:38173/fake-payment/" + OUTLET
        self.assertEqual(fake_session("http://127.0.0.1:38173", candidate), OUTLET)
        with self.assertRaises(CheckoutError):
            fake_session("http://127.0.0.1:37751", candidate)
        delays = []
        with self.assertRaises(CheckoutError):
            poll(lambda: {"status": "processing", "retry_after_seconds": 30}, attempts=3, delay=.1, sleep=delays.append)
        self.assertEqual(delays, [10.0, 10.0])


if __name__ == "__main__":
    unittest.main()
