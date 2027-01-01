#!/usr/bin/env python3
"""Manage payment link versions through the authenticated Merchant API."""
from __future__ import annotations

import argparse
from pathlib import Path
import sys
from uuid import UUID

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from lib import cli_style, interactive
from lib.env_config import EnvConfigError, load_suite_env
from lib.merchant_flow import (
    FlowError, FlowSession, Operation, add_common_options, secure_output,
)

ROOT = "/api/v1/merchant/payment-links"
STATE_LINK = "payment_link_id"
OPERATIONS = {
    "list": Operation("GET", ROOT, "merchant"),
    "create": Operation("POST", ROOT, "merchant", statuses=(201, 200),
                        required=("external_outlet_id",), idempotent=True,
                        sensitive_response=True),
    "get": Operation("GET", ROOT + "/{link_id}", "merchant"),
    "rotate": Operation("POST", ROOT + "/{link_id}/rotate", "merchant",
                        statuses=(201, 200), idempotent=True, sensitive_response=True),
    "revoke": Operation("POST", ROOT + "/{link_id}/revoke", "merchant"),
    "history": Operation("GET", ROOT + "/{link_id}/history", "merchant"),
}

def valid_uuid(value: str) -> str:
    try:
        parsed = UUID(value)
        if parsed.int:
            return str(parsed)
    except (TypeError, ValueError, AttributeError):
        pass
    raise FlowError("Supply a nonzero UUID for the selected resource.")

def execute(
    session: FlowSession, action: str, *, outlet: str | None = None,
    link: str | None = None, grace: int | None = None,
    replay_key: str | None = None, token_output: str | None = None,
) -> dict:
    operation = OPERATIONS[action]
    if token_output and action not in ("create", "rotate"):
        raise FlowError("Token output is only supported for create or rotate.")
    if grace is not None and (action != "rotate" or grace < 0):
        raise FlowError("Rotation grace must be a nonnegative number of seconds.")
    if replay_key and action not in ("create", "rotate"):
        raise FlowError("Only create and rotate accept an idempotency key.")
    params = {"link_id": valid_uuid(link)} if "{link_id}" in operation.path else None
    body = None
    if action == "create":
        body = {"external_outlet_id": valid_uuid(outlet)}
    elif action == "rotate" and grace is not None:
        body = {"grace_period_seconds": grace}

    payload = session.perform(operation, params=params, body=body,
                              label=action.title() + " payment link", replay_key=replay_key)
    if action in ("create", "rotate"):
        data = payload.get("data", {})
        issued = valid_uuid(data.get("id"))
        session.remember(STATE_LINK, issued)
        if token_output:
            token = data.get("payment_link_token")
            if not isinstance(token, str) or not token or "\n" in token or "\r" in token:
                raise FlowError("The API did not return a usable payment link token.")
            secure_output(Path(token_output), token.encode("utf-8") + b"\n")
        # The shared state and our return value never contain the public token.
        return {"data": {"id": issued, "version": data.get("version"),
                         "replayed": data.get("replayed", False)}}
    return payload

def main(argv: list[str] | None = None) -> int:
    try:
        argv = load_suite_env(__file__, argv)
    except EnvConfigError as error:
        print(str(error), file=sys.stderr)
        return 2
    parser = argparse.ArgumentParser(description=__doc__)
    add_common_options(parser)
    parser.add_argument("action", nargs="?", choices=tuple(OPERATIONS))
    parser.add_argument("--outlet-id", help="External Merchant Service outlet UUID for create")
    parser.add_argument("--link-id", help="BNPL payment link UUID for a version or chain")
    parser.add_argument("--grace-seconds", type=int)
    parser.add_argument("--replay-key", help="Original idempotency key for create or rotate")
    parser.add_argument("--token-output", help="New private file under scripts/test/.local")
    args = parser.parse_args(argv)
    try:
        session = FlowSession.from_args(args)
        action = args.action
        if not action and not session.non_interactive:
            action = interactive.select("Merchant payment link", [(x.title(), x) for x in OPERATIONS])
        if not action:
            raise FlowError("An action is required in non-interactive mode.")
        outlet = args.outlet_id or session.state.get("external_outlet_id")
        link = args.link_id or session.state.get(STATE_LINK)
        if not session.non_interactive:
            if action == "create" and not outlet:
                outlet = input("External outlet UUID: ").strip()
            if "{link_id}" in OPERATIONS[action].path and not link:
                link = input("Payment link UUID: ").strip()
        result = execute(session, action, outlet=outlet, link=link,
                         grace=args.grace_seconds, replay_key=args.replay_key,
                         token_output=args.token_output)
        if action in ("create", "rotate"):
            print(cli_style.ok(f"Payment link ID: {result['data']['id']}"))
            if not args.token_output:
                print(cli_style.warn("Token not shown or saved; use an explicit --token-output on a same-key replay."))
        session.summary()
        return 0
    except (FlowError, EOFError, KeyboardInterrupt):
        # Avoid printing paths, headers, or server payloads via raw exceptions.
        exc = sys.exc_info()[1]
        print(cli_style.err(str(exc) if isinstance(exc, FlowError) else "Canceled."), file=sys.stderr)
        return 1

if __name__ == "__main__":
    raise SystemExit(main())
