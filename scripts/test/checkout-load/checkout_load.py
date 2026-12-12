#!/usr/bin/env python3
"""Minimal HTTP load for Hosted checkout evaluate/confirm-adjacent GETs.

Full evaluate/confirm under load needs a live Partner terminal + Hosted session
token and usually OTP / FC — that is not reproducible from this harness alone.

What this script can do against a live BNPL:

1. `GET /api/v1/checkout-sessions/{token}` (Hosted GET / “evaluate surface”)
2. Optional `GET .../confirmation-status` when `BNPL_CHECKOUT_CONFIRM_STATUS=1`

Confirm POST is **opt-in** (`BNPL_CHECKOUT_CONFIRM=1`) and still requires a
valid session generation + OTP for online/POS; payment-link confirm needs a
customer JWT. Default is read-only so accidental paid traffic is avoided.
"""

from __future__ import annotations

import json
import ssl
import sys
import time
from pathlib import Path

_SCRIPTS_TEST = Path(__file__).resolve().parents[1]
if str(_SCRIPTS_TEST) not in sys.path:
    sys.path.insert(0, str(_SCRIPTS_TEST))

from lib import cli_style  # noqa: E402
from lib import http_load  # noqa: E402


def main() -> int:
    http_load.load_dotenv()

    base = _env("BNPL_BASE_URL").rstrip("/")
    token = _env("BNPL_CHECKOUT_TOKEN").strip()
    if not base or not token:
        print(
            cli_style.err("BNPL_BASE_URL and BNPL_CHECKOUT_TOKEN are required"),
            file=sys.stderr,
        )
        return 2

    concurrency = max(1, http_load.env_int("BNPL_LOAD_CONCURRENCY", 8))
    timeout = http_load.env_float("BNPL_LOAD_TIMEOUT_SEC", 30.0)
    mode = _env("BNPL_LOAD_MODE", "fixed").strip().lower() or "fixed"
    status_path = http_load.env_truthy("BNPL_CHECKOUT_CONFIRM_STATUS")
    confirm = http_load.env_truthy("BNPL_CHECKOUT_CONFIRM")
    ssl_context = ssl.create_default_context()

    headers = {
        "Accept": "application/json",
        "X-Request-Id": f"co-load-{time.time_ns()}",
    }
    # Optional customer JWT for payment-link nested routes / confirm.
    jwt = _env("BNPL_CUSTOMER_BEARER").strip()
    if jwt:
        headers["Authorization"] = f"Bearer {jwt}"

    path = f"/api/v1/checkout-sessions/{token}"
    if status_path:
        path = f"{path}/confirmation-status"

    url = f"{base}{path}"

    def do_one() -> http_load.RequestResult:
        if confirm:
            # Intentionally minimal; callers must supply a body via env JSON.
            body_raw = _env("BNPL_CHECKOUT_CONFIRM_BODY", "{}").encode("utf-8")
            confirm_url = f"{base}/api/v1/checkout-sessions/{token}/confirm"
            h = dict(headers)
            h["Content-Type"] = "application/json"
            return http_load.http_request(
                "POST",
                confirm_url,
                headers=h,
                body=body_raw,
                ssl_context=ssl_context,
                timeout=timeout,
            )

        return http_load.http_request(
            "GET",
            url,
            headers=headers,
            ssl_context=ssl_context,
            timeout=timeout,
        )

    action = "confirm" if confirm else ("confirmation-status" if status_path else "hosted-get")
    if mode == "paced":
        target_rpm = http_load.env_float("BNPL_LOAD_TARGET_RPM", 1000.0)
        duration_s = http_load.env_float("BNPL_LOAD_DURATION_SEC", 3.0)
        print(
            cli_style.step(
                f"checkout {action} paced: target_rpm={target_rpm:.0f} "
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
        total = max(1, http_load.env_int("BNPL_LOAD_REQUESTS", 50))
        print(cli_style.step(f"checkout {action} fixed: {total} reqs, concurrency={concurrency}"))
        summary = http_load.run_fixed_total(do_one, total=total, concurrency=concurrency)

    payload = {
        "harness": "checkout-load",
        "action": action,
        "mode": mode,
        "result": summary.as_dict(),
        "note": (
            "Full evaluate/confirm under 10k/30k rpm needs Partner+Hosted+OTP/FC; "
            "default mode is Hosted GET only."
        ),
    }
    print(cli_style.ok(json.dumps(payload["result"], sort_keys=True)))

    out = _env("BNPL_LOAD_OUTPUT", "").strip()
    if out:
        path_out = Path(out)
        if not path_out.is_absolute():
            path_out = Path(__file__).resolve().parent / out
        http_load.write_json_result(path_out, payload)
        print(cli_style.muted(f"wrote {path_out}"))

    if summary.transport_errors:
        return 1

    return 0


def _env(name: str, default: str = "") -> str:
    import os

    return os.environ.get(name, default)


if __name__ == "__main__":
    raise SystemExit(main())
