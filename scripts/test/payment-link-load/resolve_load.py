#!/usr/bin/env python3
"""HTTP load against public payment-link resolve (GET /api/v1/payment/links/{token}).

Modes:
  fixed  — fire BNPL_LOAD_REQUESTS with concurrency (default)
  paced  — open-loop arrivals at BNPL_LOAD_TARGET_RPM for BNPL_LOAD_DURATION_SEC

This can approach 10k/30k rpm only when a live BNPL base URL + token exist and
the host/network can sustain the rate. Document honest results; never invent
throughput numbers.
"""

from __future__ import annotations

import argparse
import json
import re
import sys
import threading
import time
from pathlib import Path

_SCRIPTS_TEST = Path(__file__).resolve().parents[1]
if str(_SCRIPTS_TEST) not in sys.path:
    sys.path.insert(0, str(_SCRIPTS_TEST))

from lib import cli_style  # noqa: E402
from lib import http_load  # noqa: E402
from lib.test_target import TargetError, verify_test_listener  # noqa: E402
from lib.env_config import EnvConfigError, load_suite_env  # noqa: E402
from lib.merchant_flow import DEFAULT_BASE_URL, FlowError, FlowSession, local_origin  # noqa: E402


def main(argv: list[str] | None = None) -> int:
    try:
        argv = load_suite_env(__file__, argv)
        cli = argparse.ArgumentParser(description=__doc__)
        cli.add_argument("--base-url", default=os_environ("BNPL_BASE_URL", DEFAULT_BASE_URL))
        args = cli.parse_args(argv)
        base = local_origin(args.base_url)
        token = os_environ("BNPL_PAYMENT_LINK_TOKEN").strip()
        if re.fullmatch(r"mpl_[A-Za-z0-9_-]+", token) is None:
            raise FlowError("BNPL_PAYMENT_LINK_TOKEN must be an issued Payment Link token")
        concurrency = max(1, http_load.env_int("BNPL_LOAD_CONCURRENCY", 8))
        timeout = http_load.env_float("BNPL_LOAD_TIMEOUT_SEC", 30.0)
        mode = os_environ("BNPL_LOAD_MODE", "fixed").strip().lower() or "fixed"
        expect_ok = http_load.env_truthy("BNPL_LOAD_EXPECT_OK")
        client_options = dict(non_interactive=True, verbose=False, timeout=timeout)
        verify_test_listener(base)
        FlowSession(base, **client_options)
    except (EnvConfigError, FlowError, ValueError) as err:
        print(cli_style.err(str(err) if isinstance(err, (EnvConfigError, FlowError, TargetError)) else "invalid resolve load settings"), file=sys.stderr)
        return 2

    path = f"/api/v1/payment/links/{token}"
    workers = threading.local()
    statuses = tuple(range(200, 300)) + tuple(range(400, 600))

    def do_one() -> http_load.RequestResult:
        started = time.perf_counter()
        try:
            if not hasattr(workers, "session"):
                workers.session = FlowSession(base, **client_options)
            code, _ = workers.session.request(
                "GET", path, statuses=statuses, sensitive_response=True,
            )
        except FlowError:
            return http_load.RequestResult(0, time.perf_counter() - started, "no usable response")
        return http_load.RequestResult(code, time.perf_counter() - started)

    if mode == "paced":
        target_rpm = http_load.env_float("BNPL_LOAD_TARGET_RPM", 10000.0)
        duration_s = http_load.env_float("BNPL_LOAD_DURATION_SEC", 3.0)
        print(
            cli_style.step(
                f"resolve paced: target_rpm={target_rpm:.0f} duration={duration_s:.1f}s "
                f"concurrency={concurrency}"
            )
        )
        summary = http_load.run_paced_rpm(
            do_one,
            target_rpm=target_rpm,
            duration_s=duration_s,
            concurrency=concurrency,
        )
    else:
        total = max(1, http_load.env_int("BNPL_LOAD_REQUESTS", 200))
        print(cli_style.step(f"resolve fixed: {total} reqs, concurrency={concurrency}"))
        summary = http_load.run_fixed_total(do_one, total=total, concurrency=concurrency)

    payload = {
        "harness": "payment-link-resolve",
        "mode": mode,
        "url_path": "/api/v1/payment/links/{token}",
        "result": summary.as_dict(),
    }
    print(cli_style.ok(json.dumps(payload["result"], sort_keys=True)))

    out = os_environ("BNPL_LOAD_OUTPUT", "").strip()
    if out:
        path = Path(out)
        if not path.is_absolute():
            path = Path(__file__).resolve().parent / out
        http_load.write_json_result(path, payload)
        print(cli_style.muted(f"wrote {path}"))

    if summary.transport_errors:
        return 1

    if expect_ok and summary.statuses.get(200, 0) != summary.completed:
        print(
            cli_style.err("BNPL_LOAD_EXPECT_OK set but not all responses were 200"),
            file=sys.stderr,
        )
        return 1

    allowed = {200, 404}
    unexpected = {code for code in summary.statuses if code not in allowed}
    if unexpected:
        print(cli_style.err(f"unexpected statuses: {sorted(unexpected)}"), file=sys.stderr)
        return 1

    return 0


def os_environ(name: str, default: str = "") -> str:
    import os

    return os.environ.get(name, default)


if __name__ == "__main__":
    raise SystemExit(main())
