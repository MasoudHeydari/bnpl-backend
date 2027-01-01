"""Validate the external integration runner without connecting to a database."""

import os
from pathlib import Path
import subprocess
import tempfile
import unittest


SCRIPT = Path(__file__).with_name("run-integration-tests.sh").resolve()
BASE = {
    "INTEGRATION_POSTGRES_MODE": "external",
    "INTEGRATION_CONFIRM_DISPOSABLE": "1",
    "POSTGRES_HOST": "127.0.0.1",
    "POSTGRES_PORT": "15432",
    "POSTGRES_DB": "bnpl_disposable",
    "POSTGRES_USER": "synthetic",
    "POSTGRES_PASSWORD": "never-display-this",
    "COLLECTIONS_TEST_DATABASE_URL": "postgres://admin@127.0.0.1:15432/bnpl_disposable",
    "DATABASE_SECURITY_TEST_URL": "postgres://admin@127.0.0.1:15432/bnpl_disposable",
    "COLLECTIONS_RUNTIME_TEST_URL": "postgres://runtime@127.0.0.1:15432/bnpl_disposable",
}


class ExternalHarnessTest(unittest.TestCase):
    def run_harness(self, settings, process=None):
        with tempfile.TemporaryDirectory() as directory:
            (Path(directory) / "fixture.env").write_text(
                "".join(f"{key}={value}\n" for key, value in settings.items()),
                encoding="utf-8",
            )
            return subprocess.run(
                ["bash", str(SCRIPT), "--env-file", "fixture.env", "--",
                 "printf", "command reached: %s\n", "--env-file=passed-through"],
                cwd=directory, env={"PATH": os.environ["PATH"], **(process or {})},
                text=True, capture_output=True, timeout=5,
            )

    def test_explicit_caller_relative_file_and_child_argv_preserved(self):
        result = self.run_harness(BASE)
        self.assertEqual(result.returncode, 0)
        self.assertIn("command reached: --env-file=passed-through", result.stdout)

    def test_process_can_revoke_file_confirmation(self):
        result = self.run_harness(BASE, {"INTEGRATION_CONFIRM_DISPOSABLE": "0"})
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("INTEGRATION_CONFIRM_DISPOSABLE", result.stderr)
        self.assertNotIn("command reached", result.stdout)

    def test_remote_or_mismatched_target_never_executes_command(self):
        for changes in (
            {"COLLECTIONS_TEST_DATABASE_URL": "postgres://user:never-display-this@203.0.113.1:15432/bnpl_disposable"},
            {"COLLECTIONS_TEST_DATABASE_URL": BASE["COLLECTIONS_TEST_DATABASE_URL"] + "?host=203.0.113.1"},
            {"COLLECTIONS_TEST_DATABASE_URL": BASE["COLLECTIONS_TEST_DATABASE_URL"].replace(":15432/", ":25432/")},
            {"POSTGRES_DB": "bnpl"},
        ):
            with self.subTest(key=next(iter(changes))):
                result = self.run_harness({**BASE, **changes})
                self.assertNotEqual(result.returncode, 0)
                self.assertNotIn("command reached", result.stdout)
                self.assertNotIn("never-display-this", result.stderr)


if __name__ == "__main__":
    unittest.main()
