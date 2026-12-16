"""Verify independent merchant route manifests and fixture-free flow decisions."""

import importlib.util
import json
import re
import subprocess
import sys
import unittest
from unittest.mock import patch
from uuid import uuid4
from pathlib import Path

FLOWS = Path(__file__).resolve().parents[1]
REPO = FLOWS.parents[1]
SPEC = json.loads((REPO / "gen/swagger/swagger.json").read_text())["paths"]
MERCHANT = "a0000000-0000-4000-8000-000000000001"
MAKER = "a0000000-0000-4000-8000-000000000002"
CHECKER = "a0000000-0000-4000-8000-000000000003"
FIXTURE_ENV = {
    "BNPL_MERCHANT_SUBJECT_ID": MERCHANT, "BNPL_MAKER_SUBJECT_ID": MAKER, "BNPL_CHECKER_SUBJECT_ID": CHECKER,
    "BNPL_TEST_TENANT_ID": "a0000000-0000-4000-8000-000000000004",
    "BNPL_TEST_CONTEXT_ID": "a0000000-0000-4000-8000-000000000005",
    "BNPL_EXTERNAL_MERCHANT_ID": "a0000000-0000-4000-8000-000000000006",
    "BNPL_MERCHANT_OUTLET_SCOPE": "ALL_OUTLETS", "BNPL_MERCHANT_OUTLET_IDS": "[]",
}
MODULES = (
    "merchant-participation/participation_flow.py",
    "merchant-policy/merchant_policy_flow.py",
    "merchant-agreement/agreement_flow.py",
    "merchant-agreement/signing_authority_flow.py",
    "merchant-financing-eligibility/financing_eligibility_flow.py",
    "merchant-channel-eligibility/channel_eligibility_flow.py",
    "merchant-commercial-terms/commercial_terms_flow.py",
)


def load(name):
    spec = importlib.util.spec_from_file_location(Path(name).stem, FLOWS / name)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def route_shape(path):
    return re.sub(r"\{[^/{}]+\}", "{}", path)


def swagger_entry(path, method):
    path = path.split("?", 1)[0]
    for documented, entry in SPEC.items():
        # The authority handler uses an action parameter, exposed as a fixed
        # list in the CLI. All other path segments must match.
        target = re.sub(
            r"/(?:approve|validate|reject|revoke|expire)$", "/{action}", path
        ) if "/signingauthorities/" in path else path
        if route_shape(documented) == route_shape(target):
            return entry.get(method.lower())
    return None


class MerchantCoreOperations(unittest.TestCase):
    def setUp(self):
        guard = patch("lib.merchant_flow.verify_test_listener")
        guard.start()
        self.addCleanup(guard.stop)

    def test_all_operations_match_documented_routes_and_success_codes(self):
        for name in MODULES:
            for operation, item in load(name).OPERATIONS.items():
                with self.subTest(module=name, operation=operation):
                    spec = swagger_entry(item.path, item.method)
                    self.assertIsNotNone(spec)
                    self.assertTrue(set(item.statuses).issubset(set(map(int, spec["responses"]))))
                    self.assertIsNotNone(item.actor)
                    if item.document:
                        self.assertTrue(item.sensitive_response)

    def test_financing_selection_uses_exact_current_version_not_seed_defaults(self):
        module = load(MODULES[4])
        eligible = {
            "plan": {"code": "requested", "id": "current-plan"},
            "financing_plan_version_id": "current-version",
            "rule": {"requestable": True},
        }
        admin = {
            "plan": {"code": "admin", "id": "admin-plan"},
            "financing_plan_version_id": "admin-version",
            "rule": {"requestable": False},
        }
        response = {"data": [admin, eligible]}
        self.assertEqual(
            module.select_plan(response, "requested", requestable=True),
            {"financing_plan_id": "current-plan", "financing_plan_version_id": "current-version"},
        )
        self.assertEqual(module.select_plan(response, "admin")["financing_plan_version_id"], "admin-version")
        with self.assertRaises(ValueError):
            module.select_plan(response, "admin", requestable=True)
        with self.assertRaises(ValueError):
            module.select_plan(response, "missing")


    def test_catalog_entry_point_uses_exact_response_version(self):
        module = load(MODULES[4])
        from lib.merchant_flow import FlowSession

        session = FlowSession("http://127.0.0.1:9091", non_interactive=True,
                              confirm_write=True, verbose=False)
        plan, version, command = (str(uuid4()) for _ in range(3))
        catalog = {"data": [{
            "plan": {"id": plan, "code": "pay_in_4_upfront"},
            "financing_plan_version_id": version,
            "rule": {"requestable": True},
        }]}
        reply = {"data": {"eligibility": {
            "financing_plan_id": plan,
            "financing_plan_version_id": version,
        }}}
        with patch.dict("os.environ", FIXTURE_ENV), (
            patch.object(FlowSession, "from_args", return_value=session)
        ), (
            patch.object(session._client, "exchange", side_effect=[
                (200, "application/json", json.dumps(catalog).encode()),
                (201, "application/json", json.dumps(reply).encode()),
            ])
        ) as exchange:
            self.assertEqual(module.main([
                "request-from-catalog", "--plan-code", "pay_in_4_upfront", "--command-id", command,
            ]), 0)
            read, create = (call.args[0] for call in exchange.call_args_list)
            self.assertEqual(read.method, "GET")
            self.assertEqual(create.method, "POST")
            self.assertEqual(read.selector, "/api/v1/merchant/financingeligibilities")
            self.assertEqual(create.selector, read.selector)
            self.assertEqual(json.loads(create.data), {
                "plan_code": "pay_in_4_upfront", "command_id": command,
                "financing_plan_version_id": version,
            })

    def test_checker_approval_cannot_be_reversed_by_cli_input(self):
        ops = load(MODULES[6]).OPERATIONS
        self.assertEqual(ops["propose"].actor, "maker")
        self.assertEqual(ops["approve"].actor, "checker")
        self.assertEqual(ops["approve"].defaults, {"approve": True})
        self.assertEqual(ops["reject"].defaults, {"approve": False})


    def test_reviews_use_checker_and_exact_operation_body(self):
        ops = load(MODULES[6]).OPERATIONS
        from lib.merchant_flow import FlowError, FlowSession

        session = FlowSession("http://127.0.0.1:9091", non_interactive=True,
                              confirm_write=True, verbose=False)
        profile, proposal, command = (str(uuid4()) for _ in range(3))
        params = {"merchant_profile_id": profile, "commercial_terms_proposal_id": proposal}
        body = {"reason": "Local independent review", "command_id": command}
        with patch.dict("os.environ", FIXTURE_ENV), (
            patch.object(session._client, "exchange", return_value=(200, "application/json", b'{"data": {}}'))
        ) as exchange:
            session.perform(ops["approve"], params=params, body=body)
            request = exchange.call_args.args[0]
            self.assertEqual(request.method, "POST")
            self.assertEqual(request.selector, (
                f"/api/v1/admin/policy/merchant-commercial-terms/merchants/{profile}/proposals/{proposal}/review"
            ))
            self.assertEqual(request.get_header("X-auth-subject-id"), CHECKER)
            self.assertEqual(json.loads(request.data), {**body, "approve": True})
            with self.assertRaises(FlowError):
                session.perform(ops["approve"], params=params, body={**body, "approve": False})
            self.assertEqual(exchange.call_count, 1)

    def test_channel_request_reuses_explicit_key_on_replay(self):
        ops = load(MODULES[5]).OPERATIONS
        from lib.merchant_flow import FlowSession

        session = FlowSession("http://127.0.0.1:9091", non_interactive=True,
                              confirm_write=True, verbose=False)
        key = str(uuid4())
        with patch.dict("os.environ", FIXTURE_ENV), (
            patch.object(session._client, "exchange", side_effect=[
                (201, "application/json", b'{"data":{"replayed":false}}'),
                (200, "application/json", b'{"data":{"replayed":true}}'),
            ])
        ) as exchange:
            initial = session.perform(ops["request"], body={"channel": "online"}, replay_key=key)
            replay = session.perform(ops["request"], body={"channel": "online"}, replay_key=key)
            self.assertIs(initial["data"]["replayed"], False)
            self.assertIs(replay["data"]["replayed"], True)
            for call in exchange.call_args_list:
                request = call.args[0]
                self.assertEqual(request.get_header("Idempotency-key"), key)
                self.assertEqual(request.get_header("X-auth-subject-id"), MERCHANT)
                self.assertEqual(json.loads(request.data), {"channel": "online"})

    def test_each_cli_starts_without_network_or_credentials(self):
        for name in MODULES:
            with self.subTest(module=name):
                result = subprocess.run(
                    [sys.executable, str(FLOWS / name), "--help"],
                    capture_output=True, text=True, timeout=10,
                )
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertIn("usage:", result.stdout)


if __name__ == "__main__":
    unittest.main()
