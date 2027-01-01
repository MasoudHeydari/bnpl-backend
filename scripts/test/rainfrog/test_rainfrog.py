"""Rainfrog tooling tests; no database connections or external downloads."""

import importlib.util
import os
from pathlib import Path
import tarfile
import tempfile
import unittest
from unittest.mock import patch
from urllib.parse import unquote, urlsplit, parse_qs


SCRIPT = Path(__file__).resolve().parents[2] / "verification/rainfrog.py"
SPEC = importlib.util.spec_from_file_location("bnpl_rainfrog", SCRIPT)
rainfrog = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(rainfrog)


def settings():
    return {
        "POSTGRES_HOST": "127.0.0.1",
        "POSTGRES_PORT": "5432",
        "POSTGRES_DB": "demo/db",
        "POSTGRES_SSL_MODE": "require",
        "POSTGRES_NORMAL_PGPASS": "127.0.0.1:5432:demo/db:bnpl:fake:p@ss/#%$",
        "POSTGRES_PASSWORD": "bootstrap-password-not-for-the-runtime-role",
    }


class ConnectionTests(unittest.TestCase):
    def test_exact_runtime_role_and_url_escaping(self):
        url = urlsplit(rainfrog.connection_url(settings()))
        self.assertEqual(url.hostname, "127.0.0.1")
        self.assertEqual(url.port, 5432)
        self.assertEqual(url.username, "bnpl")
        self.assertEqual(unquote(url.password), "fake:p@ss/#%$")
        self.assertEqual(unquote(url.path[1:]), "demo/db")
        self.assertEqual(parse_qs(url.query), {"sslmode": ["require"]})

    def test_rejects_mismatched_host_database_port_and_role(self):
        for entry in (
            "other:5432:demo/db:bnpl:secret",
            "127.0.0.1:9999:demo/db:bnpl:secret",
            "127.0.0.1:5432:other:bnpl:secret",
            "127.0.0.1:5432:demo/db:admin:secret",
            "127.0.0.1:5432:demo/db:bnpl:",
        ):
            with self.subTest(entry=entry):
                values = settings()
                values["POSTGRES_NORMAL_PGPASS"] = entry
                with self.assertRaisesRegex(ValueError, "does not match") as error:
                    rainfrog.connection_url(values)
                self.assertNotIn("secret", str(error.exception))

    def test_rejects_missing_settings(self):
        for key in ("POSTGRES_HOST", "POSTGRES_PORT", "POSTGRES_DB", "POSTGRES_SSL_MODE", "POSTGRES_NORMAL_PGPASS"):
            with self.subTest(key=key):
                values = settings()
                del values[key]
                with self.assertRaisesRegex(ValueError, key):
                    rainfrog.connection_url(values)

    def test_ipv6_host(self):
        values = settings()
        values["POSTGRES_HOST"] = "::1"
        values["POSTGRES_NORMAL_PGPASS"] = "::1:5432:demo/db:bnpl:secret"
        self.assertEqual(urlsplit(rainfrog.connection_url(values)).hostname, "::1")

    def test_no_secret_in_arguments_and_inherited_url_replaced(self):
        binary = Path("/fake/rainfrog")
        values = settings() | {"DATABASE_URL": "postgres://unrelated.example/db"}
        with (
            patch.dict(os.environ, values, clear=True),
            patch.object(rainfrog, "matching_version", return_value=True),
            patch.object(os, "execve") as execute,
        ):
            rainfrog.connect(binary)
        path, args, environment = execute.call_args.args
        self.assertEqual(path, binary)
        self.assertEqual(args, [str(binary)])
        self.assertEqual(environment["DATABASE_URL"], rainfrog.connection_url(values))
        self.assertNotIn("unrelated.example", environment["DATABASE_URL"])


class ArchiveTests(unittest.TestCase):
    def test_extracts_only_binary(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            payload = root / "payload"
            payload.write_text("fake executable", encoding="utf-8")
            archive = root / "archive.tar.gz"
            with tarfile.open(archive, "w:gz") as contents:
                contents.add(payload, arcname="rainfrog-v0.4.7/rainfrog")
                contents.add(payload, arcname="../unwanted")
            destination = root / "extracted" / "rainfrog"
            destination.parent.mkdir()
            rainfrog.unpack_binary(archive, destination)
            self.assertEqual(destination.read_text(encoding="utf-8"), "fake executable")
            self.assertTrue(os.access(destination, os.X_OK))
            self.assertFalse((root / "unwanted").exists())


if __name__ == "__main__":
    unittest.main()
