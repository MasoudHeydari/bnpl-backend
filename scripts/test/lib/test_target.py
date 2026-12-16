"""Fail-closed target checks for the direct BNPL test transport (Linux only)."""

from __future__ import annotations

import os
from functools import lru_cache
from pathlib import Path
import re
import subprocess
from threading import Lock
from urllib.parse import urlsplit


DEFAULT_BASE_URL = "http://127.0.0.1:7080"
_PROC = Path("/proc")
_PID = re.compile(r"[1-9][0-9]{0,9}")
_HINTS: dict[str, str] = {}
_HINT_LOCK = Lock()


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


def _listeners(origin: str) -> set[str]:
    port = urlsplit(origin).port
    address = f"0100007F:{port:04X}"
    rows = (_PROC / "self/net/tcp").read_text(encoding="ascii").splitlines()[1:]
    return {
        f"socket:[{fields[9]}]"
        for row in rows
        if len(fields := row.split()) > 9 and fields[1] == address and fields[3] == "0A"
    }


def _process_start(proc: Path) -> str:
    # Field 22 of /proc/PID/stat is starttime; comm may contain spaces and ).
    suffix = (proc / "stat").read_bytes().rsplit(b")", 1)[-1].split()
    if len(suffix) < 20 or not suffix[19].isdigit():
        raise TargetError("The BNPL test process identity could not be read")
    return suffix[19].decode("ascii")


def _verify_pid(pid: str, listeners: set[str]) -> None:
    proc = _PROC / pid
    exe = proc / "exe"
    if proc.stat().st_uid != os.getuid():
        raise TargetError("The BNPL test process must be owned by the current Linux user")
    if os.readlink(proc / "ns/net") != os.readlink(_PROC / "self/ns/net"):
        raise TargetError("The BNPL test process must share the client's network namespace")

    start = _process_start(proc)
    pending = listeners.copy()
    for fd in (proc / "fd").iterdir():
        try:
            pending.discard(os.readlink(fd))
        except FileNotFoundError:
            # An unrelated response socket can close while enumerating.
            continue
        if not pending:
            break

    if pending:
        raise TargetError("The BNPL test process is not the exclusive loopback listener for BNPL_BASE_URL")

    identity = exe.stat()
    _check_build(str(exe), identity.st_dev, identity.st_ino, identity.st_ctime_ns)
    env = (proc / "environ").read_bytes().split(b"\0")
    runtime = [part.split(b"=", 1)[1] for part in env if part.startswith(b"APP_ENVIRONMENT=")]
    if runtime != [b"test"]:
        raise TargetError("The BNPL test process must explicitly start with APP_ENVIRONMENT=test")
    if start != _process_start(proc):
        raise TargetError("The BNPL test process changed during verification")


def _identify(origin: str, listeners: set[str]) -> str:
    # A cached PID only avoids browsing /proc. It never authorizes a request.
    with _HINT_LOCK:
        hint = _HINTS.get(origin)
    if hint is not None:
        try:
            _verify_pid(hint, listeners)
            return hint
        except (OSError, TargetError):
            pass

    verified = []
    for proc in _PROC.iterdir():
        if proc.name == hint or _PID.fullmatch(proc.name) is None:
            continue
        try:
            _verify_pid(proc.name, listeners)
        except (OSError, TargetError):
            # Foreign, stale and non-BNPL processes are not eligible.
            continue
        verified.append(proc.name)
        if len(verified) > 1:
            raise TargetError("Multiple verified BNPL test processes share this listener; set BNPL_TEST_PID explicitly")

    if not verified:
        raise TargetError("No verified BNPL test process owns BNPL_BASE_URL; start an isolated test instance")

    pid = verified[0]
    with _HINT_LOCK:
        if len(_HINTS) >= 8:
            _HINTS.clear()
        _HINTS[origin] = pid
    return pid


def verify_test_listener(origin: str) -> None:
    """Verify a local listener for every request, even anonymous/negative cases."""
    if os.getenv("BNPL_TEST_ISOLATED") != "1":
        raise TargetError("Set BNPL_TEST_ISOLATED=1 only for a dedicated BNPL test instance and disposable database")
    pid = os.getenv("BNPL_TEST_PID", "")
    if pid and _PID.fullmatch(pid) is None:
        raise TargetError("BNPL_TEST_PID must be a positive PID when explicitly set")
    origin = direct_origin(origin)
    try:
        listeners = _listeners(origin)
        if not listeners:
            raise TargetError("No loopback listener is present at BNPL_BASE_URL")
        if pid:
            _verify_pid(pid, listeners)
        else:
            _identify(origin, listeners)
    except (OSError, subprocess.SubprocessError) as err:
        raise TargetError("Cannot verify the isolated BNPL process and listener; check Linux /proc access and Go") from err
