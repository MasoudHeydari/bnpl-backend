"""First boot publishes tail targets without overwriting existing logs."""

import importlib.util
from pathlib import Path
import tempfile
import unittest


spec = importlib.util.spec_from_file_location(
    "prepare_log_files", Path(__file__).with_name("prepare-log-files.py"),
)
prepare_log_files = importlib.util.module_from_spec(spec)
spec.loader.exec_module(prepare_log_files)


class PrepareLogFilesTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        for folder in ("envoy", "alloy-data", "logrotate"):
            (self.root / folder).mkdir()

    def test_creates_inputs_before_alloy_and_preserves_history_on_restart(self):
        prepare_log_files.prepare(self.root)
        access = self.root / "envoy/access.jsonl"
        runtime = self.root / "envoy/runtime.jsonl"
        self.assertEqual(access.stat().st_size, 0)
        self.assertEqual(runtime.stat().st_size, 0)
        access.write_text('{"method":"GET"}\n', encoding="utf-8")
        inode = access.stat().st_ino
        prepare_log_files.prepare(self.root)
        self.assertEqual(access.stat().st_ino, inode)
        self.assertEqual(access.read_text(encoding="utf-8"), '{"method":"GET"}\n')

    def test_rejects_symlink_without_modifying_destination(self):
        target = self.root / "untouched"
        target.write_text("test", encoding="utf-8")
        (self.root / "envoy/access.jsonl").symlink_to(target)
        with self.assertRaises(OSError):
            prepare_log_files.prepare(self.root)
        self.assertEqual(target.read_text(encoding="utf-8"), "test")
