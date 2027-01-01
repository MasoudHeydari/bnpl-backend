"""Regression tests for literal per-suite test configuration."""

import argparse
import ast
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

from lib.env_config import EnvConfigError, load_suite_env

class EnvConfigTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.directory = Path(self.temp.name)
        self.suite = self.directory / "suite"
        self.suite.mkdir()
        self.entry = self.suite / "command.py"
        self.env = self.suite / ".env"

    def test_all_runnable_suites_supply_valid_env_examples(self):
        suites = Path(__file__).resolve().parents[1]
        examples = sorted(suites.rglob(".env.example"))
        self.assertTrue(examples)
        for directory in {path.parent for path in suites.rglob("run*.sh")}:
            self.assertTrue((directory / ".env.example").is_file(), str(directory.relative_to(suites)))

        for example in examples:
            with self.subTest(suite=str(example.parent.relative_to(suites))), patch.dict(os.environ, {}, clear=True):
                load_suite_env(example, ["--env-file", str(example)])
                self.assertNotEqual(os.environ.get("INTEGRATION_CONFIRM_DISPOSABLE"), "1")
                for key, value in os.environ.items():
                    if key.endswith(("_TOKEN", "_API_KEY", "_PASSWORD", "_OTP")):
                        self.assertFalse(value != "", f"{key} must remain blank in the tracked example")

    def test_runtime_env_keys_are_declared_in_suite_examples(self):
        suites = Path(__file__).resolve().parents[1]
        key = r"(?:BNPL|INTEGRATION|COLLECTIONS|DATABASE_SECURITY|POLICY_LOAD|POSTGRES)_[A-Z0-9_]+"
        # Direct BNPL suites must not carry Envoy/Gateway targeting knobs.
        envoy_keys = {
            "BNPL_TERMINAL_GATEWAY_URL", "BNPL_TERMINAL_GATEWAY_CA_CERT", "BNPL_MERCHANT_ACCESS_TOKEN",
        }
        for example in sorted(suites.glob("*/.env.example")):
            with self.subTest(suite=example.parent.name), patch.dict(os.environ, {}, clear=True):
                load_suite_env(example, ["--env-file", str(example)])
                required = set()
                for script in example.parent.iterdir():
                    if script.name.startswith("test_") or script.suffix not in {".py", ".sh"}:
                        continue
                    source = script.read_text(encoding="utf-8")
                    if script.suffix == ".sh":
                        required.update(re.findall(r"\$\{?(" + key + r")", source))
                    else:
                        required.update(
                            node.value for node in ast.walk(ast.parse(source))
                            if isinstance(node, ast.Constant) and isinstance(node.value, str)
                            and re.fullmatch(key, node.value)
                        )
                if "BNPL_BASE_URL" in os.environ:
                    self.assertEqual(os.environ.get("BNPL_BASE_URL"), "http://127.0.0.1:7080")
                self.assertFalse(
                    {"BNPL_NO_COLOR", "BNPL_FORCE_COLOR"} & os.environ.keys(),
                    "CLI colors are always on; do not declare color toggles",
                )
                self.assertFalse(envoy_keys & os.environ.keys(), "direct BNPL suites must not target Envoy")
                self.assertEqual(required - os.environ.keys(), set())

    def test_import_reads_suite_only_and_keeps_process_then_cli_precedence(self):
        self.env.write_text(
            'export BNPL_BASE_URL=https://example.invalid\n'
            'BNPL_CURRENCY="IRR" # valid sample\n'
            'BNPL_EMPTY= # unset sample\n'
            "BNPL_CHECKOUT_CONFIRM_BODY={'amount': 10}\n",
            encoding="utf-8",
        )
        with patch.dict(os.environ, {"BNPL_BASE_URL": "http://127.0.0.1:7080"}, clear=True):
            argv = load_suite_env(self.entry, ["--base-url", "http://127.0.0.1:7090"])
            parser = argparse.ArgumentParser()
            parser.add_argument("--base-url", default=os.environ.get("BNPL_BASE_URL"))
            self.assertEqual(os.environ.get("BNPL_BASE_URL"), "http://127.0.0.1:7080")
            self.assertEqual(parser.parse_args(argv).base_url, "http://127.0.0.1:7090")
            self.assertEqual(os.environ.get("BNPL_CURRENCY"), "IRR")
            self.assertEqual(os.environ.get("BNPL_EMPTY"), "")
            self.assertEqual(os.environ.get("BNPL_CHECKOUT_CONFIRM_BODY"), "{'amount': 10}")

    def test_file_override_and_process_empty_value_are_preserved(self):
        selected = self.directory / "custom.env"
        selected.write_text("BNPL_OPTION=file\nBNPL_IGNORED=default\n", encoding="utf-8")
        self.env.write_text("BNPL_OPTION=ignored\n", encoding="utf-8")
        with patch.dict(os.environ, {"BNPL_IGNORED": ""}, clear=True):
            self.assertEqual(load_suite_env(self.entry, [f"--env-file={selected}", "operation"]), ["operation"])
            self.assertEqual(os.environ.get("BNPL_OPTION"), "file")
            self.assertEqual(os.environ.get("BNPL_IGNORED"), "")

    def test_does_not_evaluate_shell_or_inherit_secret_from_repo_root(self):
        self.env.write_text("BNPL_SAMPLE=$(echo from_shell)\nBNPL_TEST=$HOME\n", encoding="utf-8")
        with patch.dict(os.environ, {}, clear=True):
            load_suite_env(self.entry, [])
            self.assertEqual(os.environ.get("BNPL_SAMPLE"), "$(echo from_shell)")
            self.assertEqual(os.environ.get("BNPL_TEST"), "$HOME")
        unchanged = self.env.read_text(encoding="utf-8")
        self.assertIn("$(echo from_shell)", unchanged)

    def test_errors_are_redacted_and_configuration_is_atomic(self):
        for invalid in (
            "PATH=PrivateValue",
            'BNPL_SECRET="PrivateValue',
            "BNPL_OK=PrivateValue",
        ):
            with self.subTest(case=invalid.partition("=")[0]):
                self.env.write_text("BNPL_OK=valid\n" + invalid, encoding="utf-8")
                with patch.dict(os.environ, {}, clear=True):
                    with self.assertRaises(EnvConfigError) as error:
                        load_suite_env(self.entry, [])
                    self.assertNotIn("PrivateValue", str(error.exception))
                    self.assertNotIn("BNPL_OK", os.environ)

    def test_missing_or_duplicate_explicit_path_rejected(self):
        for args in (
            ["--env-file"],
            ["--env-file", "--other"],
            ["--env-file", "does-not-exist"],
            ["--env-file", "one", "--env-file=two"],
        ):
            with self.subTest(args=args), self.assertRaises(EnvConfigError):
                load_suite_env(self.entry, args)
        self.assertEqual(load_suite_env(self.entry, ["remaining"]), ["remaining"])

    def test_shell_bridge_honors_caller_relative_file_and_passes_through_args(self):
        helper = Path(__file__).with_name("env_config.py").resolve()
        (self.directory / "override.env").write_text("BNPL_PROOF=sample\n", encoding="utf-8")
        result = subprocess.run(
            [
                sys.executable, "-B", str(helper), str(self.entry), sys.executable,
                "-c", "import os, sys; print(os.environ.get('BNPL_PROOF')); print(sys.argv[1:])",
                "--env-file", "override.env", "passthrough",
            ],
            cwd=self.directory, env={}, capture_output=True, text=True, timeout=5,
            check=True,
        )
        self.assertEqual(result.stdout, "sample\n['passthrough']\n")
        self.assertEqual(result.stderr, "")

if __name__ == "__main__":
    unittest.main()
