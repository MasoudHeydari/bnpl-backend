"""PID 1: drain on container stop, and propagate an Envoy failure."""

import http.client
import os
from pathlib import Path
import signal
import subprocess
import threading
import time


def drain():
    conn = http.client.HTTPConnection("127.0.0.1", 9901, timeout=1)
    try:
        conn.request("POST", "/drain_listeners?graceful&skip_exit")
        response = conn.getresponse()
        return response.status == 200
    except (OSError, http.client.HTTPException):
        # If Envoy failed before opening admin we can still stop cleanly.
        return False
    finally:
        conn.close()


def main():
    stop = threading.Event()
    marker = Path(os.environ["EDGE_RUN_DIR"]) / "envoy.failed"
    for signum in (signal.SIGTERM, signal.SIGINT, signal.SIGQUIT):
        signal.signal(signum, lambda *_: stop.set())

    supervisor = subprocess.Popen(["/usr/bin/supervisord", "-n", "-c", "/etc/envoy/logging/supervisord.conf"])
    while supervisor.poll() is None:
        if marker.exists():
            supervisor.terminate()
            break
        if not stop.wait(0.1):
            continue
        if drain():
            # Match the configured Envoy drain time while allowing bounded
            # Supervisor stop waits and Alloy flush within the container grace.
            time.sleep(5)
        if supervisor.poll() is None:
            supervisor.terminate()
        break

    result = supervisor.wait()
    return 1 if marker.exists() else result


if __name__ == "__main__":
    raise SystemExit(main())
