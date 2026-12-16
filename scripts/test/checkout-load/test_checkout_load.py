"""Offline routes and secret handling for checkout load."""
import contextlib
import io
import json
import os
import unittest
from unittest.mock import patch

import checkout_load


class CheckoutLoadTest(unittest.TestCase):
    def test_only_payment_link_continuation_has_customer_actor(self):
        token = "cs_" + "a" * 64
        for channel, prefix, actor in (
            ("hosted", "/api/v1/checkout-sessions/", None),
            ("payment_link", "/api/v1/payment/links/checkout/sessions/", "customer"),
        ):
            with (
                self.subTest(channel=channel),
                patch.object(checkout_load, "load_suite_env", return_value=[]),
                patch.object(checkout_load, "verify_test_listener"),
                patch.object(checkout_load, "actor_headers") as build_actor,
                patch.object(checkout_load, "FlowSession") as session,
                patch.dict(os.environ, {
                    "BNPL_CHECKOUT_TOKEN": token,
                    "BNPL_LOAD_REQUESTS": "1",
                    "BNPL_CHECKOUT_CHANNEL": channel,
                }, clear=True),
                contextlib.redirect_stdout(io.StringIO()) as output,
            ):
                session.return_value.request.return_value = (200, {"data": {}})
                session.return_value.last_exchange_seconds = 0.125
                self.assertEqual(checkout_load.main([]), 0)
                call = session.return_value.request.call_args
                self.assertEqual(call.args, ("GET", prefix + token))
                self.assertEqual(call.kwargs["actor"], actor)
                if actor is None:
                    build_actor.assert_not_called()
                else:
                    build_actor.assert_called_once_with(actor, "GET", prefix + token)
                self.assertNotIn(token, output.getvalue())
                metrics = json.loads("{" + output.getvalue().split("{", 1)[1])
                self.assertEqual(metrics["latency_ms"]["p50"], 125.0)
