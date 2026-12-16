#!/usr/bin/env python3
"""HTTP load for POST /api/v1/admin/credits/eligibility/import (batch ≤ 1000).

Requires disposable loopback BNPL and the isolated admin test context. Generates unique
national codes per request so collisions do not dominate results.

Modes:
  fixed — N batch posts (default)
  paced — open-loop at BNPL_LOAD_TARGET_RPM (batch posts / minute)

Targets (documentation): sustain 10k rpm / stress 30k rpm of *resolve-class*
traffic elsewhere; this harness measures **batch import** throughput (one HTTP
call = up to 1000 rows). Do not conflate batch-rpm with per-row rpm.
"""

from __future__ import annotations

import argparse
import json
import sys
import threading
import time
import uuid
from pathlib import Path

_SCRIPTS_TEST = Path(__file__).resolve().parents[1]
if str(_SCRIPTS_TEST) not in sys.path:
    sys.path.insert(0, str(_SCRIPTS_TEST))

from lib import cli_style  # noqa: E402
from lib import http_load  # noqa: E402
from lib.test_target import TargetError, verify_test_listener  # noqa: E402
from lib.auth_fixture import AuthFixtureError, actor_headers  # noqa: E402
from lib.env_config import EnvConfigError, load_suite_env  # noqa: E402
from lib.merchant_flow import DEFAULT_BASE_URL, FlowError, FlowSession, local_origin  # noqa: E402


def _batch_body(batch_size: int, group_code: str | None, seq: int) -> list[dict[str, str]]:
    rows = []
    # Keep national codes 10 digits; use a high prefix + seq to avoid collisions.
    base = 9000000000 + (seq * batch_size)
    for i in range(batch_size):
        n = base + i
        row = {
            "national_code": f"{n:010d}"[-10:],
        }
        if group_code is not None:
            row["group_code"] = group_code
        rows.append(row)

    return rows


def main(argv: list[str] | None = None) -> int:
    try:
        argv = load_suite_env(__file__, argv)
        cli = argparse.ArgumentParser(description=__doc__)
        cli.add_argument("--base-url", default=_env("BNPL_BASE_URL", DEFAULT_BASE_URL))
        args = cli.parse_args(argv)
        base = local_origin(args.base_url)
        path = "/api/v1/admin/credits/eligibility/import"
        if not http_load.env_truthy("BNPL_CONFIRM_ISOLATED_IMPORT"):
            raise FlowError("Set BNPL_CONFIRM_ISOLATED_IMPORT=1 only for disposable BNPL and its database.")
        verify_test_listener(base)
        actor_headers("admin", "POST", path)
    except (EnvConfigError, FlowError, TargetError, AuthFixtureError) as err:
        print(cli_style.err(str(err)), file=sys.stderr)
        return 2

    batch_size = max(1, min(1000, http_load.env_int("BNPL_IMPORT_BATCH_SIZE", 1000)))
    group_code = _env("BNPL_IMPORT_GROUP_CODE", "").strip() or None
    concurrency = max(1, http_load.env_int("BNPL_LOAD_CONCURRENCY", 4))
    timeout = http_load.env_float("BNPL_LOAD_TIMEOUT_SEC", 60.0)
    mode = _env("BNPL_LOAD_MODE", "fixed").strip().lower() or "fixed"
    expect_ok = _env("BNPL_LOAD_EXPECT_OK", "1").strip().lower() in {"1", "true", "yes", "on"}
    counter = 0
    counter_lock = threading.Lock()
    workers = threading.local()
    expected_statuses = (200, 400, 401, 403, 404, 409, 413, 415, 422, 429, 500, 503)

    def do_one() -> http_load.RequestResult:
        nonlocal counter
        with counter_lock:
            counter += 1
            sequence = counter
        started = time.perf_counter()
        try:
            if not hasattr(workers, "session"):
                workers.session = FlowSession(base, non_interactive=True, verbose=False, timeout=timeout)
            code, _ = workers.session.request(
                "POST", path, actor="admin",
                headers={"Idempotency-Key": str(uuid.uuid4())},
                body=_batch_body(batch_size, group_code, sequence),
                statuses=expected_statuses, sensitive_response=True,
            )
        except FlowError:
            return http_load.RequestResult(0, time.perf_counter() - started, "no usable response")
        return http_load.RequestResult(code, time.perf_counter() - started)

    if mode == "paced":
        target_rpm = http_load.env_float("BNPL_LOAD_TARGET_RPM", 60.0)
        duration_s = http_load.env_float("BNPL_LOAD_DURATION_SEC", 10.0)
        print(
            cli_style.step(
                f"import paced: batch={batch_size} target_rpm={target_rpm:.0f} "
                f"duration={duration_s:.1f}s concurrency={concurrency}"
            )
        )
        summary = http_load.run_paced_rpm(
            do_one,
            target_rpm=target_rpm,
            duration_s=duration_s,
            concurrency=concurrency,
        )
    else:
        total = max(1, http_load.env_int("BNPL_LOAD_REQUESTS", 5))
        print(
            cli_style.step(
                f"import fixed: {total} batches×{batch_size}, concurrency={concurrency}"
            )
        )
        summary = http_load.run_fixed_total(do_one, total=total, concurrency=concurrency)

    result = summary.as_dict()
    result["batch_size"] = batch_size
    result["approx_rows_per_minute"] = round(summary.approx_rpm * batch_size, 2)
    payload = {
        "harness": "credit-eligibility-import",
        "mode": mode,
        "path": "/api/v1/admin/credits/eligibility/import",
        "result": result,
    }
    print(cli_style.ok(json.dumps(result, sort_keys=True)))

    out = _env("BNPL_LOAD_OUTPUT", "").strip()
    if out:
        path = Path(out)
        if not path.is_absolute():
            path = Path(__file__).resolve().parent / out
        http_load.write_json_result(path, payload)
        print(cli_style.muted(f"wrote {path}"))

    if summary.transport_errors:
        return 1

    if expect_ok and summary.statuses.get(200, 0) != summary.completed:
        print(cli_style.err("not all responses were 200"), file=sys.stderr)
        return 1

    return 0


def _env(name: str, default: str = "") -> str:
    import os

    return os.environ.get(name, default)


if __name__ == "__main__":
    raise SystemExit(main())
