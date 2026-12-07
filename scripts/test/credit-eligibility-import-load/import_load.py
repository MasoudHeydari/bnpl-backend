#!/usr/bin/env python3
"""HTTP load for POST /api/v1/admin/credits/eligibility/import (batch ≤ 1000).

Requires a live BNPL base URL and admin gateway auth headers. Generates unique
national_code / mobile pairs per request so collisions do not dominate results.

Modes:
  fixed — N batch posts (default)
  paced — open-loop at BNPL_LOAD_TARGET_RPM (batch posts / minute)

Targets (documentation): sustain 10k rpm / stress 30k rpm of *resolve-class*
traffic elsewhere; this harness measures **batch import** throughput (one HTTP
call = up to 1000 rows). Do not conflate batch-rpm with per-row rpm.
"""

from __future__ import annotations

import json
import ssl
import sys
import time
import uuid
from pathlib import Path

_SCRIPTS_TEST = Path(__file__).resolve().parents[1]
if str(_SCRIPTS_TEST) not in sys.path:
    sys.path.insert(0, str(_SCRIPTS_TEST))

from lib import cli_style  # noqa: E402
from lib import http_load  # noqa: E402


def _batch_body(batch_size: int, group_code: str | None, seq: int) -> bytes:
    rows = []
    # Keep national codes 10 digits; use a high prefix + seq to avoid collisions.
    base = 9000000000 + (seq * batch_size)
    for i in range(batch_size):
        n = base + i
        row = {
            "national_code": f"{n:010d}"[-10:],
            "mobile_e164": f"+9891{(n % 100000000):08d}",
        }
        if group_code is not None:
            row["group_code"] = group_code
        rows.append(row)

    return json.dumps(rows).encode("utf-8")


def main() -> int:
    http_load.load_dotenv()

    base = _env("BNPL_BASE_URL").rstrip("/")
    if not base:
        print(cli_style.err("BNPL_BASE_URL is required"), file=sys.stderr)
        return 2

    subject = _env("BNPL_AUTH_SUBJECT_ID")
    tenant = _env("BNPL_AUTH_TENANT_ID")
    context = _env("BNPL_AUTH_CONTEXT_ID")
    perms = _env(
        "BNPL_AUTH_PERMISSIONS",
        "bnpl:credit:allocations:manage:any",
    )
    if not subject or not tenant or not context:
        print(
            cli_style.err(
                "BNPL_AUTH_SUBJECT_ID, BNPL_AUTH_TENANT_ID, BNPL_AUTH_CONTEXT_ID are required"
            ),
            file=sys.stderr,
        )
        return 2

    batch_size = max(1, min(1000, http_load.env_int("BNPL_IMPORT_BATCH_SIZE", 1000)))
    group_code = _env("BNPL_IMPORT_GROUP_CODE", "").strip() or None
    concurrency = max(1, http_load.env_int("BNPL_LOAD_CONCURRENCY", 4))
    timeout = http_load.env_float("BNPL_LOAD_TIMEOUT_SEC", 60.0)
    mode = _env("BNPL_LOAD_MODE", "fixed").strip().lower() or "fixed"
    expect_ok = http_load.env_truthy("BNPL_LOAD_EXPECT_OK")
    url = f"{base}/api/v1/admin/credits/eligibility/import"
    ssl_context = ssl.create_default_context()
    counter = {"n": 0}

    def do_one() -> http_load.RequestResult:
        counter["n"] += 1
        body = _batch_body(batch_size, group_code, counter["n"])
        return http_load.http_request(
            "POST",
            url,
            headers={
                "Accept": "application/json",
                "Content-Type": "application/json",
                "X-Request-Id": f"elig-import-{uuid.uuid4()}",
                "x-auth-subject-id": subject,
                "x-auth-tenant-id": tenant,
                "x-auth-context-id": context,
                "x-auth-permissions": perms,
            },
            body=body,
            ssl_context=ssl_context,
            timeout=timeout,
        )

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
