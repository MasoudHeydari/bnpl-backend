"""Offline assertions for the live Merchant API contract."""
import unittest
from unittest.mock import Mock, patch

import payment_link_flow as flow

OUTLET = "11111111-1111-4111-8111-111111111111"
LINK = "22222222-2222-4222-8222-222222222222"

class PaymentLinkTest(unittest.TestCase):
    def setUp(self):
        self.session = Mock()
        self.session.perform.return_value = {"data": {"id": LINK, "payment_link_token": "private-test-token", "replayed": True}}

    def test_create_replay_and_private_token_delivery(self):
        with patch.object(flow, "secure_output") as writer:
            result = flow.execute(self.session, "create", outlet=OUTLET,
                                  replay_key="same-command", token_output="token.txt")
        args, kwargs = self.session.perform.call_args
        self.assertEqual((args[0].method, args[0].path, args[0].actor),
                         ("POST", "/api/v1/merchant/payment-links", "merchant"))
        self.assertEqual(args[0].statuses, (201, 200))
        self.assertTrue(args[0].sensitive_response)
        self.assertEqual(kwargs["body"], {"external_outlet_id": OUTLET})
        self.assertEqual(kwargs["replay_key"], "same-command")
        self.assertEqual(writer.call_args.args[1], b"private-test-token\n")
        self.assertNotIn("payment_link_token", result["data"])
        self.session.remember.assert_called_once_with("payment_link_id", LINK)

    def test_rotation_and_four_read_or_revoke_paths(self):
        flow.execute(self.session, "rotate", link=LINK, grace=0)
        args, kwargs = self.session.perform.call_args
        self.assertEqual(args[0].path, "/api/v1/merchant/payment-links/{link_id}/rotate")
        self.assertEqual(kwargs["params"], {"link_id": LINK})
        self.assertEqual(kwargs["body"], {"grace_period_seconds": 0})
        for action, method, suffix in (
            ("list", "GET", ""), ("get", "GET", "/{link_id}"),
            ("history", "GET", "/{link_id}/history"), ("revoke", "POST", "/{link_id}/revoke"),
        ):
            flow.execute(self.session, action, link=LINK)
            op = self.session.perform.call_args.args[0]
            self.assertEqual((op.method, op.path), (method, flow.ROOT + suffix))
            self.assertFalse(op.idempotent)

    def test_fails_before_request_when_input_invalid(self):
        for kwargs in ({"link": LINK, "grace": -1}, {"link": "bad/path"}):
            with self.assertRaises(flow.FlowError):
                flow.execute(self.session, "rotate", **kwargs)
        self.session.perform.assert_not_called()
