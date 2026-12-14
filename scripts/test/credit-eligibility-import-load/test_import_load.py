"""Offline contract tests for the explicitly authorized local import load."""
import os
import unittest
from unittest.mock import patch
from uuid import UUID

import import_load


class ImportLoadTest(unittest.TestCase):
    @patch.object(import_load.http_load, "load_dotenv")
    @patch.object(import_load, "FlowSession")
    def test_uses_bearer_actor_and_unique_command_for_every_json_array(self, flow, _dotenv):
        local = flow.return_value
        local.request.return_value = (200, {"data": []})
        with patch.dict(os.environ, {
            "BNPL_BASE_URL": "http://127.0.0.1:8080",
            "BNPL_CONFIRM_ISOLATED_IMPORT": "1", "BNPL_ADMIN_JWT": "test-only",
            "BNPL_LOAD_MODE": "fixed", "BNPL_LOAD_CONCURRENCY": "1",
            "BNPL_LOAD_REQUESTS": "2", "BNPL_IMPORT_BATCH_SIZE": "3",
        }, clear=True):
            self.assertEqual(import_load.main(), 0)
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

    @patch.object(import_load.http_load, "load_dotenv")
    @patch.object(import_load, "FlowSession")
    def test_refuses_nonloopback_and_unconfirmed_target(self, flow, _dotenv):
        for base in ("https://bnpl.example", "http://127.0.0.1:8080"):
            with patch.dict(os.environ, {"BNPL_BASE_URL": base, "BNPL_ADMIN_JWT": "test-only"}, clear=True):
                self.assertEqual(import_load.main(), 2)
        flow.assert_not_called()
