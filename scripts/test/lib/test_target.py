"""Fail-closed target checks for the direct BNPL test transport (Linux only)."""

from __future__ import annotations

import os
from functools import lru_cache
from pathlib import Path
import re
import subprocess
from urllib.parse import urlsplit


DEFAULT_BASE_URL = "http://127.0.0.1:7080"


class TargetError(ValueError):
    """The target cannot be confirmed as an isolated BNPL listener."""


def direct_origin(value: str) -> str:
    if not value or re.fullmatch(r"http://(?:127\.0\.0\.1|localhost)(?::[0-9]{1,5})?/?", value) is None:
        raise TargetError("BNPL_BASE_URL must be direct HTTP on 127.0.0.1, with no path or credentials")
    try:
        port = urlsplit(value).port
    except ValueError:
        raise TargetError("BNPL_BASE_URL contains an invalid port") from None
    if port == 0:
        raise TargetError("BNPL_BASE_URL must use a nonzero port")
    return f"http://127.0.0.1:{port or 80}"


@lru_cache(maxsize=8)
def _check_build(exe: str, device: int, inode: int, ctime_ns: int) -> None:
    result = subprocess.run(
        ["go", "version", "-m", exe], capture_output=True, text=True, timeout=5, check=False,
    )
    lines = result.stdout.splitlines()
    tags = next((line.split("-tags=", 1)[1] for line in lines if line.startswith("\tbuild\t-tags=")), "")
    if result.returncode or "\tpath\tgithub.com/parstis/bnpl-backend/cmd/bnpl" not in lines or (
        "development" not in re.split(r"[, ]+", tags.strip('"'))
        or "production" in re.split(r"[, ]+", tags.strip('"'))
    ):
        raise TargetError("BNPL_TEST_PID is not a BNPL Development build")


def verify_test_listener(origin: str) -> None:
    """Verify a local listener before sending even anonymous/negative test traffic."""
    if os.getenv("BNPL_TEST_ISOLATED") != "1":
        raise TargetError("Set BNPL_TEST_ISOLATED=1 only for a dedicated BNPL test instance and disposable database")
    pid = os.getenv("BNPL_TEST_PID", "")
    if re.fullmatch(r"[1-9][0-9]{0,9}", pid) is None:
        raise TargetError("BNPL_TEST_PID is required: the PID of your local BNPL test process")
    origin = direct_origin(origin)
    port = urlsplit(origin).port
    proc = Path("/proc") / pid
    exe = proc / "exe"
    try:
        if proc.stat().st_uid != os.getuid():
            raise TargetError("BNPL_TEST_PID must be owned by the current Linux user")
        env = (proc / "environ").read_bytes().split(b"\0")
        runtime = [part.split(b"=", 1)[1] for part in env if part.startswith(b"APP_ENVIRONMENT=")]
        if runtime != [b"test"]:
            raise TargetError("The BNPL test process must explicitly start with APP_ENVIRONMENT=test")
        identity = exe.stat()
        _check_build(str(exe), identity.st_dev, identity.st_ino, identity.st_ctime_ns)
        address = f"0100007F:{port:04X}"
        listeners = {
            fields[9] for row in (proc / "net/tcp").read_text(encoding="ascii").splitlines()[1:]
            if len(fields := row.split()) > 9 and fields[1] == address and fields[3] == "0A"
        }
        pending = {f"socket:[{inode}]" for inode in listeners}
        if pending:
            for fd in (proc / "fd").iterdir():
                try:
                    pending.discard(os.readlink(fd))
                except FileNotFoundError:
                    # An unrelated response socket can close while enumerating.
                    continue
                if not pending:
                    return

        raise TargetError("The verified BNPL test process is not the exclusive loopback listener for BNPL_BASE_URL")
    except (OSError, subprocess.SubprocessError) as err:
        raise TargetError("Cannot verify the isolated BNPL process and listener; check PID, Linux /proc access, and Go") from err
