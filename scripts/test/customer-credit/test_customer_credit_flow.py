"""Offline assertions for the separate admin and customer contracts."""
import unittest
from unittest.mock import Mock

import customer_credit_flow as flow

ELIGIBILITY = "22222222-2222-4222-8222-222222222222"


class CustomerCreditTest(unittest.TestCase):
    def setUp(self):
        self.session = Mock()

    def test_upsert_preserves_replay_and_filters_identity_data(self):
        self.session.perform.return_value = {"data": [{"id": ELIGIBILITY, "national_code": "0123456789"}]}
        result = flow.execute(self.session, "register-eligibility",
                              national_code="0123456789", mobile="+989123456789", replay_key=ELIGIBILITY)
        args, kwargs = self.session.perform.call_args
        self.assertEqual((args[0].actor, args[0].method, args[0].path),
                         ("admin", "PUT", "/api/v1/admin/credits/eligibility"))
        self.assertTrue(args[0].idempotent and args[0].sensitive_response)
        self.assertEqual(kwargs["replay_key"], ELIGIBILITY)
        self.assertEqual(kwargs["body"], {"national_code": "0123456789", "mobile_e164": "+989123456789"})
        self.assertEqual(result, {"data": {"id": ELIGIBILITY}})
        self.session.remember.assert_called_once_with("credit_eligibility_id", ELIGIBILITY)

    def test_two_distinct_limits_and_bodyless_customer_initiation(self):
        for kind, limit in zip(flow.KINDS, (90_000_000, 25_000_000), strict=True):
            flow.execute(self.session, "allocate", kind=kind, eligibility_id=ELIGIBILITY, limit_minor=limit)
            args, kwargs = self.session.perform.call_args
            self.assertEqual((args[0].actor, args[0].path), ("admin", "/api/v1/admin/credits/allocation/rules"))
            self.assertEqual(kwargs["body"], {
                "scope": "individual", "currency": "IRR", "strategy": "fixed_limit",
                "eligibility_id": ELIGIBILITY, "credit_kind": kind, "fixed_amount_minor": limit,
            })
            flow.execute(self.session, "initiate", kind=kind)
            args, kwargs = self.session.perform.call_args
            self.assertEqual((args[0].actor, args[0].method, args[0].path),
                             ("customer", "POST", "/api/v1/customer-credit/initiate?credit_kind={credit_kind}"))
            self.assertEqual(args[0].statuses, (200, 201, 202))
            self.assertFalse(args[0].idempotent)
            self.assertIsNone(kwargs["body"])
            self.assertEqual(kwargs["params"], {"credit_kind": kind})
            flow.execute(self.session, "status", kind=kind)
            self.assertEqual(self.session.perform.call_args.args[0].method, "GET")
            self.assertEqual(self.session.perform.call_args.kwargs["params"], {"credit_kind": kind})

    def test_incomplete_or_incompatible_inputs_fail_before_http(self):
        for action, kwargs in (
            ("allocate", {"kind": "unsupported", "limit_minor": 100}),
            ("allocate", {"kind": flow.KINDS[0], "limit_minor": 0}),
            ("register-eligibility", {"mobile": "not-a-number"}),
            ("initiate", {"kind": flow.KINDS[0], "replay_key": ELIGIBILITY}),
        ):
            with self.assertRaises(flow.FlowError):
                flow.execute(self.session, action, **kwargs)
        self.session.perform.assert_not_called()
