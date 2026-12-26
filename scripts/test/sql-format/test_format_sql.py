"""Offline regression tests for the SQL formatter's write boundaries."""

import importlib.util
import hashlib
import json
import subprocess
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

MODULE = Path(__file__).resolve().parents[2] / "verification" / "format_sql.py"
SPEC = importlib.util.spec_from_file_location("format_sql", MODULE)
format_sql = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(format_sql)


class FormatSQLTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)

    def test_tracked_symlink_is_resolved_once(self):
        source = self.root / "source.sql"
        source.write_text("SELECT 1;\n")
        (self.root / "alias.sql").symlink_to(source)
        (self.root / "untracked.sql").write_text("SELECT 2;\n")
        with patch.object(
            format_sql.subprocess, "check_output",
            return_value=b"source.sql\0alias.sql\0",
        ):
            self.assertEqual([source], format_sql.sql_paths(self.root))
        self.assertEqual(
            [self.root / "untracked.sql"],
            format_sql.sql_paths(self.root, "untracked.sql"),
        )

    def test_parsed_tokens_ignore_layout_and_keyword_case_only(self):
        old = [
            {"keyword": "select"}, {"whitespace": " "},
            {"quoted_literal": "'Keep Case'"},
            {"newline": "\n"}, {"dollar_quoted_literal": "$$KEEP$$"},
        ]
        revised = [
            {"keyword": "SELECT"}, {"newline": "\n"},
            {"quoted_literal": "'Keep Case'"},
            {"whitespace": "    "}, {"dollar_quoted_literal": "$$KEEP$$"},
        ]
        self.assertEqual(
            list(format_sql.parsed_tokens(old)), list(format_sql.parsed_tokens(revised))
        )
        revised[2]["quoted_literal"] = "'keep case'"
        self.assertNotEqual(
            list(format_sql.parsed_tokens(old)), list(format_sql.parsed_tokens(revised))
        )

    def test_skipped_parse_is_rejected(self):
        path = self.root / "source.sql"
        with patch.object(format_sql, "sqlfluff_run", return_value=b"[]"):
            with self.assertRaisesRegex(RuntimeError, "did not parse"):
                format_sql.signature(self.root, "sqlfluff", b"SELECT 1;", path)

    def test_only_unfixable_long_lines_are_accepted(self):
        path = self.root / "source.sql"
        fix = subprocess.CompletedProcess([], 1, b"SELECT 'long literal';\n", b"Unfixable violations detected.")
        for code, fixes, accepted in [("LT05", [], True), ("LT05", [{}], False), ("PRS", [], False)]:
            with self.subTest(code=code, fixes=fixes):
                lint = subprocess.CompletedProcess([], 1, json.dumps([{"violations": [{"code": code, "fixes": fixes}]}]).encode(), b"")
                with patch.object(format_sql.subprocess, "run", side_effect=[fix, lint]):
                    if accepted:
                        self.assertEqual(fix.stdout, format_sql.sqlfluff_run(self.root, "sqlfluff", "fix", b"select 1;", path))
                    else:
                        with self.assertRaisesRegex(RuntimeError, "SQLFluff fix failed"):
                            format_sql.sqlfluff_run(self.root, "sqlfluff", "fix", b"select 1;", path)

    def test_check_does_not_write(self):
        path = self.root / "source.sql"
        path.write_bytes(b"select 1;")
        with patch.object(format_sql, "format_candidate", return_value=b"SELECT 1;\n"):
            self.assertEqual(1, format_sql.format_files(self.root, "sqlfluff", [path], True))
        self.assertEqual(b"select 1;", path.read_bytes())

    def test_later_parse_failure_keeps_every_original(self):
        first = self.root / "first.sql"
        second = self.root / "second.sql"
        first.write_bytes(b"select 1;")
        second.write_bytes(b"not SQL")
        with patch.object(
            format_sql, "format_candidate",
            side_effect=[b"SELECT 1;\n", RuntimeError("parse failed")],
        ):
            with self.assertRaisesRegex(RuntimeError, "parse failed"):
                format_sql.format_files(self.root, "sqlfluff", [first, second], False)
        self.assertEqual(b"select 1;", first.read_bytes())
        self.assertEqual(b"not SQL", second.read_bytes())

    def test_baseline_digest_sync_requires_reviewed_old_digest(self):
        original, revised = b"select 1;", b"SELECT 1;\n"
        old = hashlib.sha256(original).hexdigest()
        new = hashlib.sha256(revised).hexdigest()
        for relative, constants in format_sql.SCHEMA_DIGESTS.items():
            path = self.root / relative
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("\n".join(f'const {constant} = "sha256:{old}"' for constant in constants))
        changes = list(format_sql.schema_digest_changes(self.root, original, revised))
        self.assertEqual(3, len(changes))
        for path, prior, candidate in changes:
            self.assertEqual(prior, path.read_bytes())
            self.assertNotIn(old.encode(), candidate)
            self.assertIn(new.encode(), candidate)

        (self.root / next(iter(format_sql.SCHEMA_DIGESTS))).write_text("unexpected")
        with self.assertRaisesRegex(RuntimeError, "does not match"):
            list(format_sql.schema_digest_changes(self.root, original, revised))

    def test_actual_write_preserves_file_mode(self):
        path = self.root / "source.sql"
        path.write_bytes(b"select 1;")
        path.chmod(0o640)
        with patch.object(format_sql, "format_candidate", return_value=b"SELECT 1;\n"):
            self.assertEqual(0, format_sql.format_files(self.root, "sqlfluff", [path], False))
        self.assertEqual(b"SELECT 1;\n", path.read_bytes())
        self.assertEqual(0o640, path.stat().st_mode & 0o777)


if __name__ == "__main__":
    unittest.main()
