"""Offline checks for smoke-test evidence handling."""
import json
from types import SimpleNamespace
import unittest

from gateway_alloy_smoke import CheckFailed, Smoke, health_console_identity, health_success, parse_records


class GatewayAlloySmokeTests(unittest.TestCase):
    def test_strict_file_and_loki_json_reject_non_objects_or_unstructured_text(self):
        for line in ('["array"]', "runtime raw line"):
            with self.subTest(line=line), self.assertRaises(CheckFailed):
                parse_records(line)
        self.assertEqual(parse_records('runtime raw line\n{"timestamp":"stamp"}', skip_other=True),
                         [{"timestamp": "stamp"}])

    def test_health_console_uses_common_fields_but_counts_duplicates(self):
        record = {"timestamp": "stamp", "response_code": 200, "method": "GET", "path": "/healthz"}
        console = record | {"response_code": "200", "local_extra_field": "example"}
        other = record | {"path": "/unknown"}
        self.assertEqual(health_console_identity([console, other]), health_console_identity([record]))
        self.assertNotEqual(health_console_identity([console, console]), health_console_identity([record]))
        self.assertEqual(sum(health_success([record, other]).values()), 1)

    def test_secret_diagnostics_exclude_marker_values(self):
        smoke = Smoke(SimpleNamespace())
        with self.assertRaises(CheckFailed) as ctx:
            smoke.no_markers(json.dumps({"value": smoke.markers["cookie"]}), "old console")
        self.assertNotIn(smoke.markers["cookie"], str(ctx.exception))
