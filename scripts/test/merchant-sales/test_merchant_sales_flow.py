"""Offline contract checks for sales filters and both cursor styles."""

import unittest
from unittest.mock import Mock

from merchant_sales_flow import list_sales, sales_path


class MerchantSalesFlowTests(unittest.TestCase):
    def test_page_is_scoped_and_empty_array_is_success(self):
        session = Mock()
        session.request.return_value = (200, {"data": [], "meta": {"pagination": {"page": 2}}})
        payload = list_sales(session, pagination="page", page=2, limit=5, channel="payment_link")
        self.assertEqual(payload["data"], [])
        session.request.assert_called_once_with(
            "GET", "/api/v1/merchant/sales?pagination=page&limit=5&purchase_channel=payment_link&page=2",
            actor="merchant",
        )

    def test_keyset_requires_both_cursor_values_and_preserves_rfc3339(self):
        identifier = "12c75ecf-0f74-4c72-9b0b-3d3534416504"
        with self.assertRaisesRegex(ValueError, "both"):
            sales_path(after_id=identifier)
        url = sales_path(after_id=identifier, after_created_at="2026-11-24T10:15:25.123456789+03:30")
        self.assertIn(f"after_id={identifier}", url)
        self.assertIn("after_created_at=2026-11-24T10%3A15%3A25.123456789%2B03%3A30", url)

    def test_rejects_mixed_pagination(self):
        with self.assertRaisesRegex(ValueError, "only for page"):
            sales_path(page=1)
        with self.assertRaisesRegex(ValueError, "does not use keyset"):
            sales_path(pagination="page", after_created_at="2026-11-24T10:15:25Z")
