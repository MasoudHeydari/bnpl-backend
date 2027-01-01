#!/usr/bin/env python3
"""Minimal HTTP load for Hosted checkout evaluate/confirm-adjacent GETs.

Full evaluate/confirm under load needs a live Partner terminal + Hosted session
token and usually OTP / FC — that is not reproducible from this harness alone.

What this script can do against a live BNPL:

1. `GET /api/v1/checkout-sessions/{checkout_session_token}` (Hosted GET / “evaluate surface”)
2. Optional `GET .../confirmation-status` when `BNPL_CHECKOUT_CONFIRM_STATUS=1`

Confirm POST is **opt-in** (`BNPL_CHECKOUT_CONFIRM=1`) and still requires a
valid session generation + OTP for online/POS; payment-link confirm needs a
the customer test context. Default is read-only so accidental paid traffic is avoided.
"""

from __future__ import annotations

import argparse
import json
import re
import sys
import threading
from pathlib import Path
from uuid import uuid4

_SCRIPTS_TEST = Path(__file__).resolve().parents[1]
if str(_SCRIPTS_TEST) not in sys.path:
    sys.path.insert(0, str(_SCRIPTS_TEST))

from lib import cli_style  # noqa: E402
from lib import http_load  # noqa: E402
from lib.auth_fixture import AuthFixtureError, actor_headers  # noqa: E402
from lib.env_config import EnvConfigError, load_suite_env  # noqa: E402
from lib.merchant_flow import DEFAULT_BASE_URL, FlowError, FlowSession, local_origin  # noqa: E402
from lib.test_target import TargetError  # noqa: E402

def main(argv: list[str] | None = None) -> int:
    try:
        argv = load_suite_env(__file__, argv)
        cli = argparse.ArgumentParser(description=__doc__)
        cli.add_argument("--base-url", default=_env("BNPL_BASE_URL", DEFAULT_BASE_URL))
        args = cli.parse_args(argv)
        base = local_origin(args.base_url)
        token = _env("BNPL_CHECKOUT_TOKEN").strip()
        if re.fullmatch(r"cs_[0-9a-f]{64}", token) is None:
            raise FlowError("BNPL_CHECKOUT_TOKEN must be an issued checkout session token")

        concurrency = max(1, http_load.env_int("BNPL_LOAD_CONCURRENCY", 8))
        timeout = http_load.env_float("BNPL_LOAD_TIMEOUT_SEC", 30.0)
        mode = _env("BNPL_LOAD_MODE", "fixed").strip().lower() or "fixed"
        status_path = http_load.env_truthy("BNPL_CHECKOUT_CONFIRM_STATUS")
        confirm = http_load.env_truthy("BNPL_CHECKOUT_CONFIRM")
        channel = _env("BNPL_CHECKOUT_CHANNEL", "hosted")
        if channel not in {"hosted", "payment_link"}:
            raise FlowError("BNPL_CHECKOUT_CHANNEL must be hosted or payment_link")
        if status_path and channel == "payment_link":
            raise FlowError("the Payment Link continuation has no confirmation-status route")
        body = json.loads(_env("BNPL_CHECKOUT_CONFIRM_BODY", "{}")) if confirm else None
        if confirm and not isinstance(body, dict):
            raise FlowError("BNPL_CHECKOUT_CONFIRM_BODY must be a JSON object")
        client_options = dict(non_interactive=True, verbose=False, timeout=timeout)
        prefix = (
            "/api/v1/payment-links/checkout-sessions" if channel == "payment_link"
            else "/api/v1/checkout-sessions"
        )
        path = f"{prefix}/{token}"
        if confirm:
            path += "/confirm"
        elif status_path:
            path += "/confirmation-status"
        method = "POST" if confirm else "GET"
        actor = "customer" if channel == "payment_link" else None
        if actor is not None:
            actor_headers(actor, method, path)
        FlowSession(base, **client_options)
    except (EnvConfigError, FlowError, ValueError) as err:
        print(cli_style.err(str(err) if isinstance(err, (EnvConfigError, FlowError, TargetError, AuthFixtureError)) else "invalid checkout load settings"), file=sys.stderr)
        return 2

    # One opt-in command per load run, not a financial instruction per worker.
    confirm_headers = {"Idempotency-Key": str(uuid4())} if confirm else None
    workers = threading.local()
    statuses = tuple(range(200, 300)) + tuple(range(400, 600))

    def do_one() -> http_load.RequestResult:
        try:
            if not hasattr(workers, "session"):
                workers.session = FlowSession(base, **client_options)
            code, _ = workers.session.request(
                method, path, body=body, headers=confirm_headers, actor=actor, statuses=statuses, sensitive_response=True,
            )
        except FlowError:
            return http_load.RequestResult(0, None, "no usable response")
        return http_load.RequestResult(code, workers.session.last_exchange_seconds)

    action = "confirm" if confirm else ("confirmation-status" if status_path else ("payment-link-get" if actor else "hosted-get"))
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
    print(cli_style.ok("load complete"))
    print(json.dumps(payload["result"], sort_keys=True))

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
