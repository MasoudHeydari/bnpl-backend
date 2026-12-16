"""Regression tests for fail-closed PID discovery on a restarted process."""

import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from lib import test_target as target


class ListenerDiscoveryTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.proc = Path(tmp.name)
        proc = patch.object(target, "_PROC", self.proc)
        env = patch.dict(os.environ, {"BNPL_TEST_ISOLATED": "1"}, clear=True)
        hints = patch.object(target, "_HINTS", {})
        for item in (proc, env, hints):
            item.start()
            self.addCleanup(item.stop)

    def test_discovers_then_revalidates_hint_and_recovers_after_restart(self):
        (self.proc / "12").mkdir()
        current = {"12"}
        first_socket = {"socket:[18000]"}
        second_socket = {"socket:[18001]"}

        def verify(pid, _):
            if pid not in current:
                raise target.TargetError("stale")

        with (
            patch.object(target, "_listeners", side_effect=[first_socket, second_socket]),
            patch.object(target, "_verify_pid", side_effect=verify) as guard,
        ):
            target.verify_test_listener(target.DEFAULT_BASE_URL)
            (self.proc / "23").mkdir()
            current.clear()
            current.add("23")
            target.verify_test_listener(target.DEFAULT_BASE_URL)

        self.assertEqual(
            [call.args for call in guard.call_args_list],
            [("12", first_socket), ("12", second_socket), ("23", second_socket)],
        )
        self.assertEqual(target._HINTS[target.DEFAULT_BASE_URL], "23")

    def test_ambiguous_or_unverified_discovery_fails_closed(self):
        for pid in ("12", "23"):
            (self.proc / pid).mkdir()

        with patch.object(target, "_listeners", return_value={"socket:[18000]"}):
            with patch.object(target, "_verify_pid"):
                with self.assertRaisesRegex(target.TargetError, "Multiple verified"):
                    target.verify_test_listener(target.DEFAULT_BASE_URL)

            with patch.object(target, "_verify_pid", side_effect=target.TargetError("wrong binary")):
                with self.assertRaisesRegex(target.TargetError, "No verified BNPL"):
                    target.verify_test_listener(target.DEFAULT_BASE_URL)

    def test_explicit_stale_pid_never_falls_back_to_another_process(self):
        with (
            patch.dict(os.environ, {"BNPL_TEST_PID": "12"}),
            patch.object(target, "_listeners", return_value={"socket:[18000]"}),
            patch.object(target, "_verify_pid", side_effect=target.TargetError("wrong binary")),
            patch.object(target, "_identify") as discover,
        ):
            with self.assertRaisesRegex(target.TargetError, "wrong binary"):
                target.verify_test_listener(target.DEFAULT_BASE_URL)

        discover.assert_not_called()
