"""Offline checks for smoke-test evidence handling."""
import json
from types import SimpleNamespace
import unittest

from gateway_alloy_smoke import CheckFailed, Smoke, health_success, log_lines


class GatewayAlloySmokeTests(unittest.TestCase):
    def test_line_framing_keeps_whitespace_text_and_non_object_records(self):
        raw = '  runtime\tمتن  \n\n["array"]\n{"timestamp":"stamp"}\n'
        self.assertEqual(log_lines(raw),
                         ["  runtime\tمتن  ", "", '["array"]', '{"timestamp":"stamp"}'])

    def test_access_comparison_preserves_original_json_and_counts_duplicates(self):
        record = '{"response_code":200,"method":"GET","path":"/healthz"}'
        expanded = record[:-1] + ', "local_extra_field":"example"}'
        self.assertNotEqual(health_success([record]), health_success([expanded]))
        self.assertEqual(health_success(["runtime message", record, record]), {record: 2})

    def test_secret_diagnostics_exclude_marker_values(self):
        smoke = Smoke(SimpleNamespace())
        with self.assertRaises(CheckFailed) as ctx:
            smoke.no_markers(json.dumps({"value": smoke.markers["cookie"]}), "old console")
        self.assertNotIn(smoke.markers["cookie"], str(ctx.exception))
