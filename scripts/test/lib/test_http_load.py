"""Offline regression for counting rejected target checks without latency."""
from functools import partial
import unittest
from unittest.mock import patch

from lib.http_load import RequestResult, run_fixed_total, run_paced_rpm


class HTTPLoadTests(unittest.TestCase):
    def test_rejection_with_no_exchange_is_not_a_latency_sample(self):
        for run in (
            partial(run_fixed_total, total=2),
            partial(run_paced_rpm, target_rpm=60, duration_s=2),
        ):
            results = iter((RequestResult(0, None, "target refused"), RequestResult(200, 0.125)))
            with patch("lib.http_load.time.sleep"):
                summary = run(lambda: next(results), concurrency=1)

            self.assertEqual(summary.latencies_s, [0.125])
            self.assertEqual(summary.completed, 1)
            self.assertEqual(summary.transport_errors, 1)
            self.assertEqual(summary.as_dict()["latency_ms"]["p50"], 125.0)
