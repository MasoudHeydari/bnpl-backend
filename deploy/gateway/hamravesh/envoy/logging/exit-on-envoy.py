"""When Envoy dies, stop Supervisor and let the platform restart the image."""

import os
from pathlib import Path
import sys

from supervisor import childutils


def main():
    marker = Path(os.environ["EDGE_RUN_DIR"]) / "envoy.failed"
    while True:
        _, payload = childutils.listener.wait(sys.stdin, sys.stdout)
        tags = payload.partition("\n")[0].split()
        failed = "processname:envoy" in tags
        if failed:
            marker.touch()
        childutils.listener.ok(sys.stdout)
        if failed:
            # PID 1 observes the marker and stops Supervisor.
            return


if __name__ == "__main__":
    main()
