"""Read suite-local test settings without interpreting them as shell code."""

from __future__ import annotations

import os
from pathlib import Path
import re
import shlex
import sys
from collections.abc import Sequence

_KEY = re.compile(r"[A-Z][A-Z0-9_]*")
_PREFIXES = ("BNPL_", "COLLECTIONS_", "DATABASE_SECURITY_", "INTEGRATION_", "POLICY_LOAD_", "POSTGRES_")


class EnvConfigError(ValueError):
    """Sanitized settings error; never contains a file value."""


def _allowed(key: str) -> bool:
    return bool(_KEY.fullmatch(key)) and key.startswith(_PREFIXES)


def _read(path: Path, *, optional: bool) -> dict[str, str]:
    try:
        # A small size limit avoids accidentally reading an unrelated large file.
        with path.open(encoding="utf-8") as source:
            content = source.read(65_537)
    except FileNotFoundError:
        if optional:
            return {}
        raise EnvConfigError("the explicitly selected --env-file does not exist") from None
    except (OSError, UnicodeError):
        raise EnvConfigError("unable to read the test environment file as UTF-8") from None
    if len(content) > 65_536:
        raise EnvConfigError("test environment file exceeds 64 KiB")

    values: dict[str, str] = {}
    for number, line in enumerate(content.split("\n"), 1):
        line = line.strip()
        if not line or line.startswith("#"):
            continue
        if line.startswith("export "):
            line = line.removeprefix("export ").lstrip()
        key, sep, raw = line.partition("=")
        key = key.strip()
        if not sep or not _allowed(key) or key in values:
            raise EnvConfigError(f"invalid or duplicate test environment assignment on line {number}")
        raw = raw.strip()
        if raw.startswith(("'", '"')):
            try:
                quoted = shlex.split(raw, comments=True, posix=True)
            except ValueError:
                raise EnvConfigError(f"invalid quoted test environment value on line {number}") from None
            if len(quoted) != 1:
                raise EnvConfigError(f"expected a single quoted test environment value on line {number}")
            value = quoted[0]
        else:
            value = "" if raw.startswith("#") else re.split(r"\s+#", raw, maxsplit=1)[0].strip()
        if any(ord(char) < 32 or ord(char) == 127 for char in value):
            raise EnvConfigError(f"invalid control character in test environment value on line {number}")
        values[key] = value
    return values


def load_suite_env(entry_file: str | os.PathLike[str], argv: Sequence[str] | None = None) -> list[str]:
    """Load .env alongside an entry point and return its remaining CLI arguments.

    Load an explicit --env-file relative to the caller's working directory.
    Existing process values, including explicit empty values, take precedence.
    Call before building CLI defaults so the operation's CLI flags win.
    """
    args = list(sys.argv[1:] if argv is None else argv)
    remaining: list[str] = []
    selected: str | None = None
    i = 0
    while i < len(args):
        arg = args[i]
        i += 1
        if arg == "--":
            remaining += [arg, *args[i:]]
            break
        if arg == "--env-file":
            if i == len(args) or args[i].startswith("--"):
                raise EnvConfigError("--env-file requires a path")
            value = args[i]
            i += 1
        elif arg.startswith("--env-file="):
            value = arg.partition("=")[2]
        else:
            remaining.append(arg)
            continue
        if not value or selected is not None:
            raise EnvConfigError("--env-file requires one non-empty path and may appear only once")
        selected = value

    # A help request does not need a configured environment.
    if "-h" in remaining or "--help" in remaining:
        return remaining
    try:
        path = Path(selected).expanduser() if selected is not None else Path(entry_file).resolve().with_name(".env")
    except (OSError, RuntimeError):
        raise EnvConfigError("invalid test environment file path") from None
    for key, value in _read(path, optional=selected is None).items():
        os.environ.setdefault(key, value)
    return remaining


def _main() -> int:
    if len(sys.argv) < 3:
        print("Usage: env_config.py ENTRY COMMAND [ARGS...]", file=sys.stderr)
        return 2
    entry, command, *args = sys.argv[1:]
    try:
        args = load_suite_env(entry, args)
        os.execvp(command, [command, *args])
    except EnvConfigError as error:
        print(error, file=sys.stderr)
    except OSError:
        print("unable to start the configured test command", file=sys.stderr)
    return 2


if __name__ == "__main__":
    raise SystemExit(_main())
