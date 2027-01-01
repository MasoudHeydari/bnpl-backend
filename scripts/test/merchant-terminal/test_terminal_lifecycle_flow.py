"""Offline regression tests for the terminal smoke client and its transport."""

import contextlib
import io
import os
import tempfile
from pathlib import Path
import unittest
from unittest.mock import Mock, patch

import terminal_lifecycle_flow as flow

OUTLET = "11111111-1111-4111-8111-111111111111"
MERCHANT = "33333333-3333-4333-8333-333333333333"
SECRET_VALUE = "unrelated-secret-value"
KEY_ONE = "bnpl_test-key-not-for-logging-1"
KEY_TWO = "bnpl_test-key-not-for-logging-2"
TEST_ENV = {
    "BNPL_EXTERNAL_OUTLET_ID": OUTLET,
    "BNPL_TERMINAL_CHANNEL": "pos",
}
TERMINAL_PATH = f"/api/v1/merchant/outlets/{OUTLET}/terminal"

class IssueTerminalTest(unittest.TestCase):
    def run_issue(self, responses, args=(), environment=None):
        output = io.StringIO()
        errors = io.StringIO()
        session = Mock()
        session.request.side_effect = [
            (status, data) if status in {200, 201, 404} else flow.FlowError("unexpected status")
            for status, data in responses
        ]
        if "--confirm-write" not in args:
            session.confirm.side_effect = flow.FlowError("mutating step requires --confirm-write")
        with (
            patch.dict(os.environ, {
                "BNPL_BASE_URL": "http://127.0.0.1:7080",
                "BNPL_EXTERNAL_MERCHANT_ID": MERCHANT, "BNPL_EXTERNAL_OUTLET_ID": OUTLET,
                **(environment or {}),
            }, clear=True),
            patch.object(flow, "FlowSession", return_value=session),
            contextlib.redirect_stdout(output),
            contextlib.redirect_stderr(errors),
        ):
            status = flow.main(["issue", "--non-interactive", *args])

        return status, output.getvalue(), errors.getvalue(), session.request.call_args_list

    def profile(self, merchant=MERCHANT, status="active"):
        return (200, {"data": {"external_merchant_id": merchant, "status": status}})

    def test_provisions_default_online_and_prints_only_api_values_after_partner_probe(self):
        issued = {"external_merchant_id": MERCHANT, "terminal_id": "731400", "api_key": KEY_ONE}
        status, out, err, calls = self.run_issue([
            self.profile(), (200, {"data": []}), (201, {"data": issued}),
            (404, {"code": "RESOURCE_NOT_FOUND"}),
        ], args=("--confirm-write",))

        self.assertEqual(status, 0)
        self.assertEqual([call.args[0] for call in calls], ["GET", "GET", "POST", "GET"])
        self.assertEqual(calls[0].args[1], "/api/v1/merchant")
        self.assertEqual(calls[2].args[1], flow.TERMINAL_PATH.format(external_outlet_id=OUTLET))
        self.assertEqual(calls[2].kwargs["body"], {"purchase_channel": "online"})
        self.assertTrue(calls[2].kwargs["headers"]["Idempotency-Key"])
        for request in calls[:3]:
            self.assertEqual(request.kwargs["actor"], "merchant")
            self.assertTrue(request.kwargs["sensitive_response"])
            self.assertFalse(any(key.lower().startswith("x-auth-") for key in request.kwargs.get("headers", {})))
        self.assertIsNone(calls[3].kwargs.get("actor"))
        self.assertEqual(calls[3].kwargs["headers"]["X-Terminal-Id"], "731400")
        self.assertEqual(calls[3].kwargs["headers"]["X-API-Key"], KEY_ONE)
        self.assertEqual(out.splitlines(), [
            f"Merchant ID: {MERCHANT}",
            f"Outlet ID:   {OUTLET}",
            "Terminal ID: 731400",
            f"API Key:     {KEY_ONE}",
        ])
        self.assertNotIn(KEY_ONE, err)
        self.assertNotIn(SECRET_VALUE, out + err)

    def test_missing_merchant_or_outlet_never_sends(self):
        for key in ("BNPL_EXTERNAL_MERCHANT_ID", "BNPL_EXTERNAL_OUTLET_ID"):
            with self.subTest(key=key):
                status, out, err, calls = self.run_issue([], ("--confirm-write",), {key: ""})
                self.assertEqual(status, 1)
                self.assertEqual(calls, [])
                self.assertIn("must be a nonzero UUID", err)
                self.assertNotIn("API Key:", out)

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
        self.assertTrue(calls[2].args[1].endswith(TERMINAL_PATH + "/credentials/rotate"))
        self.assertEqual(calls[2].kwargs["body"], {"grace_period_seconds": 42})
        self.assertEqual(calls[2].kwargs["headers"]["Idempotency-Key"], "rotate-uuid")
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
        issued = {"external_merchant_id": MERCHANT, "terminal_id": "42", "api_key": KEY_ONE}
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

    def test_rejects_state_and_file_output_before_http(self):
        for args in (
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
            ("terminal_id", SECRET_VALUE),
            ("credential_id", SECRET_VALUE),
        ):
            with self.subTest(key=key):
                with self.assertRaises(SystemExit) as result:
                    flow.require_str({key: raw}, key)
                self.assertNotIn(raw, str(result.exception))

    def test_shared_origin_refuses_nonlocal_or_redirect_targets(self):
        from lib.merchant_flow import local_origin

        self.assertEqual(local_origin("http://127.0.0.1:7080"), "http://127.0.0.1:7080")
        for url in (
            "https://127.0.0.1:7080",
            "http://example.com",
            "http://127.0.0.1/redirect",
            "http://user:secret@127.0.0.1",
            "http://127.0.0.1?attempt=1",
        ):
            with self.subTest(url=url):
                with self.assertRaises(flow.FlowError):
                    local_origin(url)

    def test_provision_and_exact_replay_use_merchant_actor(self):
        transport = Mock()
        issue = {"terminal_id": "731400", "api_key": KEY_ONE}
        active = {"terminal_id": "731400", "active_credential": {"version": 2}}
        retiring = {"credential_id": "22222222-2222-4222-8222-222222222222"}
        transport.request.side_effect = [
            (200, {"data": []}),
            (201, {"data": issue}),
            (200, {"data": {**issue, "replayed": True}}),
            (401, {"code": "UNAUTHORIZED"}),
            (200, {"data": {**issue, "api_key": KEY_TWO, "retiring_credential": retiring}}),
            (200, {"data": [{**active, "retiring_credential": retiring}]}),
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
            patch.object(flow, "pause"),
            contextlib.redirect_stdout(output),
        ):
            flow.run_lifecycle(transport, non_interactive=True, confirmed=True)

        calls = transport.request.call_args_list
        self.assertEqual(calls[0].args, ("GET", TERMINAL_PATH))
        self.assertEqual(calls[1].args, ("POST", TERMINAL_PATH))
        self.assertEqual(calls[1].kwargs["body"], {"purchase_channel": "pos"})
        self.assertEqual(calls[1].kwargs, calls[2].kwargs)
        self.assertEqual(calls[1].args, calls[2].args)
        self.assertEqual(calls[0].kwargs["actor"], "merchant")
        for i in (0, 1, 2, 4, 5, 8, 11):
            self.assertEqual(calls[i].kwargs["actor"], "merchant")
        for i in (3, 6, 7, 9, 10):
            self.assertIsNone(calls[i].kwargs.get("actor"))
            self.assertIn("X-API-Key", calls[i].kwargs["headers"])
        self.assertEqual(calls[4].args, ("POST", f"{TERMINAL_PATH}/credentials/rotate"))
        self.assertEqual(calls[8].args, ("POST", f"{TERMINAL_PATH}/credentials/{retiring['credential_id']}/retire"))
        self.assertEqual(calls[11].args, ("GET", TERMINAL_PATH))
        for value in (SECRET_VALUE, KEY_ONE, KEY_TWO, retiring["credential_id"]):
            self.assertNotIn(value, output.getvalue())

    def test_lifecycle_denies_rotation_without_explicit_confirmation(self):
        transport = Mock()
        transport.request.return_value = (200, {"data": [{"terminal_id": "42"}]})
        with (
            patch.dict(os.environ, TEST_ENV, clear=True),
            patch.object(flow, "pause"),
            contextlib.redirect_stdout(io.StringIO()),
            self.assertRaisesRegex(SystemExit, "explicit --confirm-write"),
        ):
            flow.run_lifecycle(transport, non_interactive=True)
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
            self.assertEqual(session.perform.call_args.kwargs["body"], {"purchase_channel": "pos"})
            with contextlib.redirect_stderr(io.StringIO()):
                self.assertEqual(flow.main(args), 1)
            session.perform.assert_called_once()
        self.assertNotIn(KEY_ONE, output.getvalue())

    def test_issue_delegates_transport_errors_without_printing_secrets(self):
        profile = (200, {"data": {"external_merchant_id": MERCHANT, "status": "active"}})
        reads = [profile, (200, {"data": []})]
        status, out, err, calls = IssueTerminalTest().run_issue(
            reads + [(403, {"message": KEY_ONE})], ("--confirm-write",)
        )
        self.assertEqual(status, 1)
        self.assertEqual(len(calls), 3)
        self.assertNotIn(KEY_ONE, out + err)
