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


class IssueTerminalTest(unittest.TestCase):
    def run_issue(self, responses, args=(), environment=None):
        output = io.StringIO()
        errors = io.StringIO()
        with (
            patch.dict(os.environ, {"BNPL_MERCHANT_JWT": JWT, **(environment or {})}, clear=True),
            patch.object(flow.APIClient, "exchange", side_effect=[
                (status, "application/json", json.dumps(data).encode()) for status, data in responses
            ]) as exchange,
            contextlib.redirect_stdout(output),
            contextlib.redirect_stderr(errors),
        ):
            status = flow.main(["issue", "--non-interactive", *args])

        return status, output.getvalue(), errors.getvalue(), [
            call.args[0] for call in exchange.call_args_list
        ]

    def profile(self, merchant=flow.DEFAULT_MERCHANT_ID, status="active"):
        return (200, {"data": {"external_merchant_id": merchant, "status": status}})

    def test_provisions_default_online_and_prints_only_api_values_after_partner_probe(self):
        issued = {"external_merchant_id": flow.DEFAULT_MERCHANT_ID, "terminal_id": "731400", "api_key": KEY_ONE}
        status, out, err, calls = self.run_issue([
            self.profile(), (200, {"data": []}), (201, {"data": issued}),
            (404, {"code": "RESOURCE_NOT_FOUND"}),
        ], args=("--confirm-write",))

        self.assertEqual(status, 0)
        self.assertEqual([call.get_method() for call in calls], ["GET", "GET", "POST", "GET"])
        base = "https://api.bnpl.test:8443"
        self.assertEqual(calls[0].full_url, base + "/api/v1/merchant")
        self.assertEqual(calls[2].full_url, base + flow.TERMINAL_PATH.format(external_outlet_id=flow.DEFAULT_OUTLET_ID))
        self.assertEqual(json.loads(calls[2].data), {"channel": "online"})
        self.assertTrue(calls[2].get_header("Idempotency-key"))
        for request in calls[:3]:
            self.assertEqual(request.get_header("Authorization"), f"Bearer {JWT}")
            self.assertFalse(any(key.lower().startswith("x-auth-") for key, _ in request.header_items()))
        self.assertIsNone(calls[3].get_header("Authorization"))
        self.assertEqual(calls[3].get_header("X-terminal-id"), "731400")
        self.assertEqual(calls[3].get_header("X-api-key"), KEY_ONE)
        self.assertEqual(out.splitlines(), [
            f"Merchant ID: {flow.DEFAULT_MERCHANT_ID}",
            f"Outlet ID:   {flow.DEFAULT_OUTLET_ID}",
            "Terminal ID: 731400",
            f"API Key:     {KEY_ONE}",
        ])
        self.assertNotIn(KEY_ONE, err)
        self.assertNotIn(JWT, out + err)

    def test_existing_terminal_requires_confirmation_and_rotates_exactly_once(self):
        merchant = "22222222-2222-4222-8222-222222222222"
        terminal = {"external_merchant_id": merchant, "terminal_id": "42", "status": "active"}
        metadata = [self.profile(merchant), (200, {"data": [terminal]})]
        args = ("--external-merchant-id", merchant, "--external-outlet-id", OUTLET)
        status, out, err, calls = self.run_issue(metadata, args)
        self.assertEqual(status, 1)
        self.assertIn("--confirm-write", err)
        self.assertEqual(len(calls), 2)
        self.assertNotIn("API Key:", out)

        status, out, err, calls = self.run_issue(metadata + [
            (201, {"data": {**terminal, "api_key": KEY_TWO}}), (404, {"code": "RESOURCE_NOT_FOUND"}),
        ], args + ("--confirm-write", "--grace-seconds", "42", "--idempotency-key", "rotate-uuid"))
        self.assertEqual(status, 0)
        self.assertTrue(calls[2].full_url.endswith(TERMINAL_PATH + "/credentials/rotate"))
        self.assertEqual(json.loads(calls[2].data), {"grace_period_seconds": 42})
        self.assertEqual(calls[2].get_header("Idempotency-key"), "rotate-uuid")
        self.assertIn(f"Outlet ID:   {OUTLET}", out)
        self.assertIn(KEY_TWO, out)
        self.assertNotIn(KEY_TWO, err)

    def test_refuses_wrong_workspace_or_inactive_profile_before_terminal_request(self):
        for profile in (self.profile(OUTLET), self.profile(status="suspended")):
            with self.subTest(profile=profile):
                status, out, err, calls = self.run_issue([profile], ("--confirm-write",))
                self.assertEqual(status, 1)
                self.assertEqual(len(calls), 1)
                self.assertNotIn("API Key:", out)
                self.assertTrue("workspace" in err or "not active" in err)

    def test_failed_probe_and_conflicting_provision_do_not_disclose_or_rotate(self):
        reads = [self.profile(), (200, {"data": []})]
        issued = {"external_merchant_id": flow.DEFAULT_MERCHANT_ID, "terminal_id": "42", "api_key": KEY_ONE}
        for probe in ((401, {"message": KEY_ONE}), (404, {"code": "ENVOY_NOT_FOUND", "message": KEY_ONE})):
            with self.subTest(probe=probe[0]):
                status, out, err, calls = self.run_issue(
                    reads + [(201, {"data": issued}), probe], ("--confirm-write",)
                )
                self.assertEqual(status, 1)
                self.assertEqual(len(calls), 4)
                self.assertNotIn(KEY_ONE, out + err)

        status, out, err, calls = self.run_issue(
            reads + [(409, {"message": KEY_TWO})], ("--confirm-write",)
        )
        self.assertEqual(status, 1)
        self.assertEqual(len(calls), 3)
        self.assertNotIn(KEY_TWO, out + err)
        self.assertIn("does not switch operations", err)

    def test_rejects_non_https_nonlocal_and_state_before_http(self):
        for args in (
            ("--base-url", "http://127.0.0.1:8080"),
            ("--base-url", "https://192.0.2.1"),
            ("--state-file", "/tmp/terminal-state-test"),
            ("--credential-output", "/tmp/terminal-key-test"),
        ):
            with self.subTest(args=args):
                status, out, err, calls = self.run_issue([], args)
                self.assertEqual(status, 1)
                self.assertEqual(calls, [])
                self.assertNotIn("API Key:", out)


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
