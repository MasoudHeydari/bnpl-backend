"""Offline regression tests for the terminal smoke client and its transport."""

import contextlib
import io
import json
import os
import tempfile
from pathlib import Path
import unittest
import urllib.error
from unittest.mock import MagicMock, Mock, patch

import terminal_lifecycle_flow as flow


OUTLET = "11111111-1111-4111-8111-111111111111"
JWT = "synthetic.signed.token"
KEY_ONE = "bnpl_test-key-not-for-logging-1"
KEY_TWO = "bnpl_test-key-not-for-logging-2"
TEST_ENV = {
    "BNPL_API_BASE": "https://127.0.0.1:9443",
    "BNPL_EXTERNAL_OUTLET_ID": OUTLET,
    "BNPL_MERCHANT_JWT": JWT,
    "BNPL_TERMINAL_CHANNEL": "pos",
}
TERMINAL_PATH = f"/api/v1/merchant/outlets/{OUTLET}/terminal"


class TerminalLifecycleFlowTest(unittest.TestCase):
    def test_explicit_channel_is_mandatory_and_exact(self):
        for invalid in ("", "POS", "payment_link", "online "):
            with self.subTest(invalid=invalid):
                with patch.dict(os.environ, {"BNPL_TERMINAL_CHANNEL": invalid}, clear=True):
                    with self.assertRaisesRegex(SystemExit, "BNPL_TERMINAL_CHANNEL"):
                        flow.required_channel()

    def test_rejects_malformed_credentials_without_echo(self):
        for key, raw in (
            ("api_key", KEY_ONE + "\nHeader: value"),
            ("terminal_id", JWT),
            ("credential_id", JWT),
        ):
            with self.subTest(key=key):
                with self.assertRaises(SystemExit) as result:
                    flow.require_str({key: raw}, key)
                self.assertNotIn(raw, str(result.exception))

    def test_gateway_refuses_nonlocal_insecure_or_redirect_targets(self):
        for url in (
            "https://example.com",
            "http://127.0.0.1",
            "https://127.0.0.1/redirect",
            "https://user:secret@127.0.0.1",
            "https://127.0.0.1?attempt=1",
        ):
            with self.subTest(url=url):
                with patch.dict(os.environ, {"BNPL_API_BASE": url}, clear=True):
                    with self.assertRaisesRegex(SystemExit, "BNPL_API_BASE"):
                        flow.verified_local_gateway_url()

        redirect = flow.RejectRedirects()
        self.assertIsNone(redirect.redirect_request(None, None, 302, "", {}, "https://remote.test"))

    def test_gateway_dns_must_return_only_loopback(self):
        with patch.dict(os.environ, {"BNPL_API_BASE": "https://api.bnpl.test"}, clear=True):
            with patch.object(flow.socket, "getaddrinfo", return_value=[
                (None, None, None, None, ("127.0.0.1", 443)),
                (None, None, None, None, ("192.0.2.1", 443)),
            ]):
                with self.assertRaisesRegex(SystemExit, "loopback"):
                    flow.verified_local_gateway_url()

    def test_provision_and_exact_replay_on_outlet_with_bearer_only(self):
        transport = Mock()
        issue = {"terminal_id": "731400", "api_key": KEY_ONE}
        active = {"terminal_id": "731400", "active_credential": {"version": 2}}
        retiring = {"credential_id": "22222222-2222-4222-8222-222222222222"}
        transport.request.side_effect = [
            (200, {"data": []}),
            (201, {"data": issue}),
            (200, {"data": {**issue, "replayed": True}}),
            (401, {"code": "UNAUTHORIZED"}),
            (200, {"data": {**issue, "api_key": KEY_TWO, "retiring": retiring}}),
            (200, {"data": [{**active, "retiring": retiring}]}),
            (404, {"code": "RESOURCE_NOT_FOUND"}),
            (404, {"code": "RESOURCE_NOT_FOUND"}),
            (200, {"data": {**retiring, "retired_at": "2026-01-01T00:00:00Z"}}),
            (401, {"code": "UNAUTHORIZED"}),
            (404, {"code": "RESOURCE_NOT_FOUND"}),
            (200, {"data": [active]}),
        ]
        output = io.StringIO()
        with (
            patch.dict(os.environ, TEST_ENV, clear=True),
            patch.object(flow, "build_gateway_client", return_value=transport),
            patch.object(flow, "pause"),
            contextlib.redirect_stdout(output),
        ):
            flow.run_lifecycle(non_interactive=True, confirmed=True)

        calls = transport.request.call_args_list
        self.assertEqual(calls[0].args, ("GET", TERMINAL_PATH))
        self.assertEqual(calls[1].args, ("POST", TERMINAL_PATH))
        self.assertEqual(calls[1].kwargs["body"], {"channel": "pos"})
        self.assertEqual(calls[1].kwargs, calls[2].kwargs)
        self.assertEqual(calls[1].args, calls[2].args)
        self.assertEqual(calls[0].kwargs["headers"], {"Authorization": f"Bearer {JWT}"})
        self.assertEqual(calls[4].args, ("POST", f"{TERMINAL_PATH}/credentials/rotate"))
        self.assertEqual(calls[8].args, ("POST", f"{TERMINAL_PATH}/credentials/{retiring['credential_id']}/retire"))
        self.assertEqual(calls[11].args, ("GET", TERMINAL_PATH))
        for value in (JWT, KEY_ONE, KEY_TWO, retiring["credential_id"]):
            self.assertNotIn(value, output.getvalue())

    def test_lifecycle_denies_rotation_without_explicit_confirmation(self):
        transport = Mock()
        transport.request.return_value = (200, {"data": [{"terminal_id": "42"}]})
        with (
            patch.dict(os.environ, TEST_ENV, clear=True),
            patch.object(flow, "build_gateway_client", return_value=transport),
            patch.object(flow, "pause"),
            contextlib.redirect_stdout(io.StringIO()),
            self.assertRaisesRegex(SystemExit, "explicit --confirm-write"),
        ):
            flow.run_lifecycle(non_interactive=True)
        transport.request.assert_called_once()
        self.assertEqual(transport.request.call_args.args, ("GET", TERMINAL_PATH))

    def test_independent_provision_secret_delivery_is_explicit_and_private(self):
        session = Mock()
        session.state = {}
        session.perform.return_value = {"data": {"api_key": KEY_ONE, "terminal_id": "731400"}}
        output = io.StringIO()
        with (
            tempfile.TemporaryDirectory() as directory,
            patch.object(flow.FlowSession, "from_args", return_value=session),
            contextlib.redirect_stdout(output),
        ):
            path = Path(directory) / "terminal.key"
            args = [
                "provision", "--non-interactive", "--confirm-write", "--external-outlet-id", OUTLET,
                "--channel", "pos", "--credential-output", str(path),
            ]
            self.assertEqual(flow.main(args), 0)
            self.assertEqual(path.read_text(), KEY_ONE + "\n")
            self.assertEqual(path.stat().st_mode & 0o777, 0o600)
            self.assertTrue(session.perform.call_args.args[0].sensitive_response)
            self.assertEqual(session.perform.call_args.kwargs["body"], {"channel": "pos"})
            with contextlib.redirect_stderr(io.StringIO()):
                self.assertEqual(flow.main(args), 1)
            session.perform.assert_called_once()
        self.assertNotIn(KEY_ONE, output.getvalue())

    def test_nonverbose_transport_never_logs_sensitive_payloads(self):
        opener = MagicMock()
        response = opener.open.return_value
        response.read.return_value = json.dumps({"data": {"api_key": KEY_ONE}}).encode()
        response.code = 201
        response.headers.get_content_type.return_value = "application/json"
        out = io.StringIO()
        err = io.StringIO()
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            client = flow.APIClient(TEST_ENV["BNPL_API_BASE"], None, verbose=False, opener=opener)
            code, payload = client.request("POST", TERMINAL_PATH, headers={"Authorization": f"Bearer {JWT}"})
            status = urllib.error.HTTPError(
                TEST_ENV["BNPL_API_BASE"], 403, JWT, response.headers, io.BytesIO(KEY_TWO.encode()),
            )
            opener.open.side_effect = status
            with self.assertRaises(SystemExit):
                client.request("GET", TERMINAL_PATH, headers={"X-API-Key": KEY_TWO}, expect_statuses={200})

        self.assertEqual(code, 201)
        self.assertEqual(payload["data"]["api_key"], KEY_ONE)
        for value in (JWT, KEY_ONE, KEY_TWO):
            self.assertNotIn(value, out.getvalue() + err.getvalue())
