"""Refuse external integration settings that are not confined to one local test database."""

import ipaddress
import os
import re
import sys
from urllib.parse import parse_qsl, unquote, urlsplit


def loopback(host):
    address = ipaddress.ip_address(host)
    if not address.is_loopback:
        raise ValueError
    return address


def main():
    try:
        # Keep PostgreSQL's external mode on a named disposable database,
        # not the normal BNPL datastore, with one explicitly selected port.
        host = loopback(os.environ["POSTGRES_HOST"])
        port = int(os.environ["POSTGRES_PORT"])
        database = os.environ["POSTGRES_DB"]
        if not 1 <= port <= 65535 or not re.fullmatch(r"[a-zA-Z0-9_]{1,63}", database):
            raise ValueError
        if database.lower() in {"bnpl", "postgres", "template0", "template1"}:
            raise ValueError
    except (KeyError, ValueError):
        print("integration test setup: select a named disposable PostgreSQL database on loopback", file=sys.stderr)
        return 2

    for key in ("COLLECTIONS_TEST_DATABASE_URL", "DATABASE_SECURITY_TEST_URL", "COLLECTIONS_RUNTIME_TEST_URL"):
        try:
            dsn = urlsplit(os.environ[key])
            options = {name.lower() for name, _ in parse_qsl(dsn.query, keep_blank_values=True)}
            if (
                dsn.scheme not in {"postgres", "postgresql"} or dsn.fragment
                or loopback(dsn.hostname or "") != host or (dsn.port or 5432) != port
                or unquote(dsn.path) != "/" + database
                or options & {"host", "hostaddr", "port", "dbname", "database", "service", "servicefile"}
            ):
                raise ValueError
        except (KeyError, ValueError):
            print(f"integration test setup: {key} must target the same disposable loopback database without connection overrides", file=sys.stderr)
            return 2
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
