"""Offline HTTP shape and confirmation checks for return destinations."""

import unittest
from unittest.mock import Mock

from return_destination_flow import FlowError, upsert_destination

class ReturnDestinationFlowTests(unittest.TestCase):
    def test_optional_enabled_preserves_server_value(self):
        session = Mock()
        session.request.return_value = (200, {"data": {"return_destination_name": "checkout-return"}})
        for value in (None, False, True):
            with self.subTest(value=value):
                session.reset_mock()
                body = {"return_url": "https://example.test/success"}
                if value is not None:
                    body["enabled"] = value
                upsert_destination(
                    session, name="checkout-return", return_url=body["return_url"],
                    terminal_id="12345", api_key="synthetic-key", enabled=value,
                )
                self.assertEqual([call[0] for call in session.mock_calls], ["confirm", "request"])
                session.request.assert_called_once_with(
                    "PUT", "/api/v1/partner/return-destinations/checkout-return", body=body,
                    headers={"X-Terminal-Id": "12345", "X-API-Key": "synthetic-key"},
                    statuses=(200,), sensitive_response=True,
                )

    def test_negative_confirmation_and_bad_name_never_send(self):
        session = Mock()
        session.confirm.side_effect = FlowError("declined")
        for name in ("checkout-return", "https://example.test"):
            with self.assertRaises(FlowError):
                upsert_destination(
                    session, name=name, return_url="https://example.test/success",
                    terminal_id="12345", api_key="synthetic-key",
                )
        session.request.assert_not_called()
