"""Offline contract tests for the explicitly authorized local import load."""
import os
import unittest
from unittest.mock import patch
from uuid import UUID

import import_load


class ImportLoadTest(unittest.TestCase):
    @patch.object(import_load, "load_suite_env", return_value=[])
    @patch.object(import_load, "verify_test_listener")
    @patch.object(import_load, "actor_headers")
    @patch.object(import_load, "FlowSession")
    def test_uses_scoped_test_actor_and_unique_command_for_every_json_array(
        self, flow, actor_headers, verify_listener, _dotenv,
    ):
        local = flow.return_value
        local.request.return_value = (200, {"data": []})
        local.last_exchange_seconds = 0.125
        with patch.dict(os.environ, {
            "BNPL_BASE_URL": "http://127.0.0.1:8080",
            "BNPL_CONFIRM_ISOLATED_IMPORT": "1",
            "BNPL_LOAD_MODE": "fixed", "BNPL_LOAD_CONCURRENCY": "1",
            "BNPL_LOAD_REQUESTS": "2", "BNPL_IMPORT_BATCH_SIZE": "3",
        }, clear=True):
            self.assertEqual(import_load.main(), 0)
        verify_listener.assert_called_once_with("http://127.0.0.1:8080")
        actor_headers.assert_called_once_with("admin", "POST", "/api/v1/admin/credits/eligibility/import")
        self.assertEqual(local.request.call_count, 2)
        first, second = local.request.call_args_list
        for cmd in (first, second):
            self.assertEqual(cmd.args, ("POST", "/api/v1/admin/credits/eligibility/import"))
            self.assertEqual(cmd.kwargs["actor"], "admin")
            self.assertEqual(len(cmd.kwargs["body"]), 3)
            self.assertEqual(set(cmd.kwargs["headers"]), {"Idempotency-Key"})
            self.assertEqual(UUID(cmd.kwargs["headers"]["Idempotency-Key"]).version, 4)
            self.assertTrue(cmd.kwargs["sensitive_response"])
        self.assertNotEqual(first.kwargs["body"], second.kwargs["body"])
        self.assertNotEqual(first.kwargs["headers"], second.kwargs["headers"])

    @patch.object(import_load, "load_suite_env", return_value=[])
    @patch.object(import_load, "FlowSession")
    def test_refuses_nonloopback_and_unconfirmed_target(self, flow, _dotenv):
        for base in ("https://bnpl.example", "http://127.0.0.1:8080"):
            with patch.dict(os.environ, {"BNPL_BASE_URL": base}, clear=True):
                self.assertEqual(import_load.main(), 2)
        flow.assert_not_called()
