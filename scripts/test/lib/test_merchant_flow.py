"""Offline regressions for the shared private manual-flow client."""

from contextlib import redirect_stderr, redirect_stdout
import io
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import tempfile
from threading import Thread
import unittest
from unittest.mock import patch
import uuid

from lib.merchant_flow import FlowError, FlowSession, Operation, local_origin, secure_output
from lib.test_target import TargetError


class LocalAPI(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_POST(self):
        size = int(self.headers.get("Content-Length", "0"))
        body = json.loads(self.rfile.read(size)) if size else {}
        self.server.calls.append((self.path, dict(self.headers), body))
        if self.path == "/redirect":
            self.send_response(307)
            self.send_header("Location", self.server.origin + "/should-not-run")
            self.end_headers()
            return
        if self.path == "/reject":
            self.send_response(403)
            response = {"code": "FORBIDDEN", "message": "caller may not act"}
        else:
            self.send_response(201)
            response = {"data": {"id": self.server.resource_id, "url": "https://example.com/private",
                                 "otp": "778811", "api_key": "PRIVATE-KEY", "message": body.get("message", "")}}
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(json.dumps(response).encode())


class MerchantFlowTests(unittest.TestCase):
    def setUp(self):
        guard = patch("lib.merchant_flow.verify_test_listener")
        guard.start()
        self.addCleanup(guard.stop)
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.path = Path(self.tmp.name)
        self.server = ThreadingHTTPServer(("127.0.0.1", 0), LocalAPI)
        self.server.calls = []
        self.server.origin = f"http://127.0.0.1:{self.server.server_port}"
        self.server.resource_id = str(uuid.uuid4())
        runner = Thread(target=self.server.serve_forever, daemon=True)
        runner.start()
        self.addCleanup(runner.join)
        self.addCleanup(self.server.server_close)
        self.addCleanup(self.server.shutdown)

    def session(self, **opts):
        return FlowSession(self.server.origin, non_interactive=True, **opts)

    def test_exchange_timing_excludes_guard_and_resets_on_refusal(self):
        session = self.session(verbose=False)
        clock = 0.0

        def verify(origin):
            nonlocal clock
            self.assertEqual(origin, session.origin)
            clock += 20.0

        def exchange(request, **_):
            nonlocal clock
            self.assertEqual(clock, 20.0)
            clock += 0.125
            return 201, "application/json", b'{"data":{}}'

        with (
            patch("lib.merchant_flow.verify_test_listener", side_effect=verify) as guard,
            patch("lib.merchant_flow.time.monotonic", side_effect=lambda: clock),
            patch.object(session._client, "exchange", side_effect=exchange) as wire,
        ):
            session.request("POST", "/x", statuses=(201,))
            self.assertEqual(session.last_exchange_seconds, 0.125)
            guard.side_effect = TargetError("target refused")
            with self.assertRaisesRegex(FlowError, "target refused"):
                session.request("POST", "/x", statuses=(201,))
            self.assertIsNone(session.last_exchange_seconds)

        self.assertEqual(guard.call_count, 2)
        wire.assert_called_once()

    def test_refuses_remote_hosts_and_ambiguous_origins(self):
        for origin in ("https://example.com", "https://api.bnpl.test.example", "https://api.bnpl.test:8443", "http://api.bnpl.test",
                       "http://127.0.0.1@evil.test", "http://127.0.0.1/a", "http://127.0.0.1?x",
                       "http://127.0.0.1:0", "http://127.0.0.1#"):
            with self.subTest(origin=origin), self.assertRaises(FlowError):
                local_origin(origin)
        self.assertEqual(local_origin("http://localhost:8888"), "http://127.0.0.1:8888")

    def test_redirect_and_forged_workspace_header_are_not_followed(self):
        session = self.session(verbose=False)
        with self.assertRaises(FlowError):
            session.request("POST", "/redirect")
        with self.assertRaises(FlowError):
            session.request("POST", "/x", headers={"x-auth-merchant-id": str(uuid.uuid4())})
        self.assertEqual([call[0] for call in self.server.calls], ["/redirect"])

    def test_logs_hide_token_otp_evidence_and_credentials(self):
        session = self.session()
        token = "cs_" + "a" * 64
        with patch.dict(os.environ, {
            "BNPL_CUSTOMER_SUBJECT_ID": "10000000-0000-4000-8000-000000000001",
            "BNPL_CUSTOMER_TENANT_ID": "10000000-0000-4000-8000-000000000002",
            "BNPL_CUSTOMER_CONTEXT_ID": "10000000-0000-4000-8000-000000000003",
        }), redirect_stdout(io.StringIO()) as output:
            status, result = session.request(
                "POST", "/api/v1/payment/links/checkout/sessions/" + token + "/confirm", actor="customer",
                body={"otp": "112233", "evidence_pdf_base64": "PRIVATE-PDF", "message": "unrelated"},
                statuses=(201,),
            )
        self.assertEqual(status, 201)
        self.assertEqual(result["data"]["otp"], "778811")
        headers = self.server.calls[0][1]
        self.assertNotIn("Authorization", headers)
        self.assertEqual(headers["X-Auth-Permissions"], "bnpl:checkoutsessions:start:self")
        self.assertNotIn("X-Auth-Merchant-Id", headers)
        for secret in (token, "112233", "PRIVATE-PDF", "PRIVATE-KEY", "778811", "example.com"):
            self.assertNotIn(secret, output.getvalue())

    def test_state_is_private_origin_bound_and_replays_exact_command(self):
        file = self.path / "state.json"
        operation = Operation("POST", "/submit", None, (201,), ("command_id", "value"),
                              save={"agreement_id": "data.id"}, idempotent=True)
        for _ in range(2):
            session = self.session(confirm_write=True, state_file=file, verbose=False)
            session.perform(operation, body={"value": 5})
        first, second = self.server.calls
        command = first[2]["command_id"]
        self.assertEqual(first[2], second[2])
        self.assertEqual(first[1]["Idempotency-Key"], command)
        self.assertEqual(second[1]["Idempotency-Key"], command)
        self.assertEqual(file.stat().st_mode & 0o777, 0o600)
        self.assertNotIn("PRIVATE-KEY", file.read_text())
        with self.assertRaises(FlowError):
            FlowSession("http://127.0.0.1:9", state_file=file)
        with self.assertRaises(FlowError):
            session.perform(operation, body={"value": 6}, replay_key=command)

    def test_busy_operator_never_mutates_without_approval(self):
        operation = Operation("POST", "/submit", "checker", (201,), ("value",))
        with self.assertRaises(FlowError):
            self.session().perform(operation, body={"value": 3})
        self.assertEqual(self.server.calls, [])
        with self.assertRaises(FlowError):
            self.session(confirm_write=True).perform(operation, body={"value": 3})
        self.assertEqual(self.server.calls, [])

    def test_secure_output_cannot_overwrite_or_follow_symlinks(self):
        destination = self.path / "private"
        secure_output(destination, b"secret")
        self.assertEqual(destination.stat().st_mode & 0o777, 0o600)
        for item in (destination, self.path / "alias"):
            if item != destination:
                item.symlink_to(destination)
            with self.assertRaises(FlowError):
                secure_output(item, b"not the issued value")
        self.assertEqual(destination.read_bytes(), b"secret")

    def test_non_success_not_confused_with_transport_success(self):
        session = self.session(verbose=False)
        with redirect_stdout(io.StringIO()), redirect_stderr(io.StringIO()), self.assertRaisesRegex(FlowError, "403"):
            session.request("POST", "/reject", statuses=(201,))
