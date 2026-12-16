"""Contract checks for the direct BNPL fixture actor and destination guard."""

import os
import unittest
from unittest.mock import patch

from lib.auth_fixture import AuthFixtureError, actor_headers
from lib.merchant_flow import FlowError, FlowSession
from lib.test_target import DEFAULT_BASE_URL, TargetError, direct_origin, verify_test_listener


TENANT = "a0000000-0000-4000-8000-000000000001"
CONTEXT = "a0000000-0000-4000-8000-000000000002"
MERCHANT = "a0000000-0000-4000-8000-000000000003"
OUTLET = "a0000000-0000-4000-8000-000000000004"
MAKER = "a0000000-0000-4000-8000-000000000005"
CHECKER = "a0000000-0000-4000-8000-000000000006"
SCOPED = {
    "BNPL_TEST_TENANT_ID": TENANT,
    "BNPL_TEST_CONTEXT_ID": CONTEXT,
    "BNPL_MERCHANT_SUBJECT_ID": MAKER,
    "BNPL_MAKER_SUBJECT_ID": MAKER,
    "BNPL_CHECKER_SUBJECT_ID": CHECKER,
    "BNPL_EXTERNAL_MERCHANT_ID": MERCHANT,
    "BNPL_MERCHANT_OUTLET_SCOPE": "SELECTED_OUTLETS",
    "BNPL_MERCHANT_OUTLET_IDS": '["' + OUTLET + '"]',
}


class DirectFixtureTests(unittest.TestCase):
    def test_scope_and_permissions_not_widened(self):
        with patch.dict(os.environ, SCOPED, clear=True):
            read = actor_headers("merchant", "GET", "/api/v1/merchant/outlets?limit=1")
            write = actor_headers("merchant", "POST", f"/api/v1/merchant/outlets/{OUTLET}/terminal")
            self.assertEqual(read["X-Auth-Permissions"], "bnpl:outlets:read:merchant")
            self.assertEqual(write["X-Auth-Permissions"], "bnpl:merchantterminals:manage:merchant")
            self.assertEqual(write["X-Auth-Outlet-Scope"], "SELECTED_OUTLETS")
            self.assertEqual(write["X-Auth-Outlet-Ids"], SCOPED["BNPL_MERCHANT_OUTLET_IDS"])

    def test_requires_distinct_workflow_actor_and_expected_route(self):
        path = f"/api/v1/admin/policy/merchant-commercial-terms/merchants/{MERCHANT}/proposals/{OUTLET}/review"
        with patch.dict(os.environ, SCOPED, clear=True):
            headers = actor_headers("checker", "POST", path)
            self.assertEqual(headers["X-Auth-Subject-Id"], CHECKER)
            self.assertEqual(headers["X-Auth-Permissions"], "bnpl:merchantcommercialterms:review:any")
            self.assertNotIn("X-Auth-Merchant-Id", headers)
            with self.assertRaises(AuthFixtureError):
                actor_headers("maker", "POST", path)
            os.environ["BNPL_MAKER_SUBJECT_ID"] = CHECKER
            with self.assertRaisesRegex(AuthFixtureError, "must be distinct"):
                actor_headers("checker", "POST", path)

    def test_refuses_unverified_target_before_io(self):
        with patch.dict(os.environ, {}, clear=True):
            session = FlowSession(DEFAULT_BASE_URL)
            with patch.object(session._client, "exchange") as exchange:
                with self.assertRaisesRegex(FlowError, "BNPL_TEST_ISOLATED"):
                    session.request("GET", "/api/v1/merchant", actor="merchant")
                exchange.assert_not_called()
        with patch.dict(os.environ, {"BNPL_TEST_ISOLATED": "1", "BNPL_TEST_PID": "invalid"}, clear=True):
            with self.assertRaisesRegex(TargetError, "BNPL_TEST_PID"):
                verify_test_listener(DEFAULT_BASE_URL)

    def test_rejects_nonlocal_and_ambiguous_origins(self):
        for origin in (
            "https://127.0.0.1:7080", "http://127.0.0.1@localhost:7080", "http://127.0.0.1:99999",
            "http://192.0.2.1:7080", "http://127.0.0.1:7080/api", "http://127.0.0.1:7080?",
        ):
            with self.subTest(origin=origin), self.assertRaises(TargetError):
                direct_origin(origin)
        self.assertEqual(direct_origin("http://localhost:7080/"), DEFAULT_BASE_URL)
