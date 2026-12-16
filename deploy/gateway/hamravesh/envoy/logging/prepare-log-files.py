"""Create the exact Alloy tail targets before it opens them; never truncate."""

import os
from pathlib import Path
import stat


def prepare(root: Path) -> None:
    for folder in ("envoy", "alloy-data", "logrotate"):
        if not (root / folder).is_dir() or not os.access(root / folder, os.W_OK):
            raise OSError("the dedicated log disk is not writable")

    for name in ("access.jsonl", "runtime.jsonl"):
        fd = os.open(
            root / "envoy" / name,
            os.O_WRONLY | os.O_CREAT | os.O_APPEND | os.O_NOFOLLOW | os.O_NONBLOCK,
            0o640,
        )
        try:
            if not stat.S_ISREG(os.fstat(fd).st_mode):
                raise OSError("the dedicated log target is not a regular file")
        finally:
            os.close(fd)


if __name__ == "__main__":
    try:
        prepare(Path("/var/log/services"))
    except OSError:
        # The entrypoint intentionally degrades to console-only logging.
        raise SystemExit(1) from None
