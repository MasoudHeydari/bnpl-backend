#!/usr/bin/env python3
"""Exact-version Merchant financing eligibility."""

import argparse
from pathlib import Path
import sys

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from lib import cli_style, interactive
from lib.env_config import EnvConfigError, load_suite_env
from lib.merchant_flow import FlowError, FlowSession, Operation, add_common_options, run_cli

_MERCHANT = "/api/v1/merchant/financing-eligibilities"
_PLAN = "/api/v1/admin/merchant/financing-eligibilities/{merchant_profile_id}/financing-plans/{financing_plan_id}"
_VERSION = "financing_plan_version_id"
_SAVE = {"financing_plan_id": "data.eligibility.financing_plan_id",
         _VERSION: "data.eligibility.financing_plan_version_id"}

OPERATIONS = {
    "catalog": Operation("GET", _MERCHANT, "merchant"),
    "request": Operation("POST", _MERCHANT, "merchant", (200, 201), ("command_id", "financing_plan_code", _VERSION), save=_SAVE),
    **{
        action: Operation("POST", _PLAN + "/" + action, "checker", required=("command_id", _VERSION), save=_SAVE)
        for action in ("approve", "reject", "suspend", "revoke")
    },
}

def select_plan(payload, code, *, requestable=False):
    """Resolve the exact published plan/version from the real catalog response."""
    expected = [entry for entry in payload["data"] if entry["plan"]["code"] == code]
    if len(expected) != 1:
        raise ValueError("Plan code is absent or ambiguous in the current catalog")
    entry = expected[0]
    if requestable and entry["rule"]["requestable"] is not True:
        raise ValueError("Plan is not merchant-requestable; use the authorized admin decision")
    return {"financing_plan_id": entry["plan"]["id"], _VERSION: entry[_VERSION]}

def request_from_catalog(argv):
    parser = argparse.ArgumentParser(description="Request a financing plan from the actual merchant catalog")
    add_common_options(parser)
    parser.add_argument("--plan-code", help="Published merchant-requestable plan code")
    parser.add_argument("--command-id", required=True, help="Stable command UUID; reuse it unchanged on retry")
    args = parser.parse_args(argv)
    session = None
    try:
        session = FlowSession.from_args(args)
        if not args.plan_code and session.non_interactive:
            raise FlowError("provide --plan-code in non-interactive mode")
        payload = session.perform(OPERATIONS["catalog"], label="Inspect current financing options")
        code = args.plan_code
        if code is None:
            options = [
                (f'{entry["plan"]["name"]} [{entry["plan"]["code"]}]', entry["plan"]["code"])
                for entry in payload["data"] if entry["rule"]["requestable"] is True
            ]
            if not options:
                raise FlowError("the merchant has no requestable plans")
            code = interactive.select("Choose the plan to request", options)
        version = select_plan(payload, code, requestable=True)[_VERSION]
        session.perform(
            OPERATIONS["request"], label="Request selected financing plan",
            body={"command_id": args.command_id, "financing_plan_code": code, _VERSION: version},
        )
        return 0
    except (FlowError, ValueError, KeyError, TypeError, EOFError, KeyboardInterrupt) as error:
        message = str(error) if isinstance(error, (FlowError, ValueError)) else "could not use the current catalog"
        print(cli_style.err(message or "stopped"), file=sys.stderr)
        return 1
    finally:
        if session is not None:
            session.summary()

def main(argv=None):
    try:
        args = load_suite_env(__file__, argv)
    except EnvConfigError as error:
        print(str(error), file=sys.stderr)
        return 2
    if args and args[0] == "request-from-catalog":
        return request_from_catalog(args[1:])
    return run_cli("Exact-version Merchant financing eligibility; also supports request-from-catalog --help",
                   OPERATIONS, args, env_loaded=True)

if __name__ == "__main__":
    raise SystemExit(main())
