"""Offline contract coverage for public Payment Link load."""
import contextlib
import io
import json
import os
import unittest
from unittest.mock import patch

import resolve_load


class ResolveLoadTest(unittest.TestCase):
    def test_configured_url_override_and_no_token_output(self):
        token = "mpl_" + "X" * 43
        with (
            patch.object(resolve_load, "load_suite_env", return_value=["--base-url", "http://127.0.0.1:7088"]),
            patch.object(resolve_load, "verify_test_listener") as verify,
            patch.object(resolve_load, "FlowSession") as session,
            patch.dict(os.environ, {
                "BNPL_BASE_URL": "http://127.0.0.1:7080",
                "BNPL_PAYMENT_LINK_TOKEN": token,
                "BNPL_LOAD_REQUESTS": "1",
            }, clear=True),
            contextlib.redirect_stdout(io.StringIO()) as output,
        ):
            session.return_value.request.return_value = (200, {"data": {}})
            session.return_value.last_exchange_seconds = 0.125
            self.assertEqual(resolve_load.main([]), 0)
            verify.assert_called_once_with("http://127.0.0.1:7088")
            call = session.return_value.request.call_args
            self.assertEqual(call.args, ("GET", "/api/v1/payment/links/" + token))
            self.assertNotIn("actor", call.kwargs)
            self.assertNotIn(token, output.getvalue())
            metrics = json.loads("{" + output.getvalue().split("{", 1)[1])
            self.assertEqual(metrics["latency_ms"]["p50"], 125.0)
