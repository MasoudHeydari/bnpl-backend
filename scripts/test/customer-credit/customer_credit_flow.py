#!/usr/bin/env python3
"""Prepare each customer's credit product using only the registered APIs."""
from __future__ import annotations

import argparse
from pathlib import Path
import re
import sys
from uuid import UUID

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from lib import cli_style, interactive
from lib.merchant_flow import FlowError, FlowSession, Operation, add_common_options

ADMIN = "/api/v1/admin/credits"
CUSTOMER = "/api/v1/customer-credit"
KINDS = ("pay_in_installments", "pay_next_month")
OPERATIONS = {
    "groups": Operation("GET", ADMIN + "/groups", "admin"),
    "put-group": Operation("PUT", ADMIN + "/groups/{group_code}", "admin",
                           required=("name", "enabled"), idempotent=True),
    "eligibility": Operation("GET", ADMIN + "/eligibility/{eligibility_id}", "admin",
                             sensitive_response=True),
    "register-eligibility": Operation("PUT", ADMIN + "/eligibility", "admin",
                                      required=("national_code", "mobile_e164"),
                                      idempotent=True, sensitive_response=True),
    "rules": Operation("GET", ADMIN + "/allocation/rules", "admin"),
    "defaults": Operation("GET", ADMIN + "/allocation/defaults", "admin"),
    "allocate": Operation("PUT", ADMIN + "/allocation/rules", "admin",
                          required=("scope", "credit_kind", "currency", "strategy",
                                    "fixed_amount_minor"), idempotent=True),
    "initiate": Operation("POST", CUSTOMER + "/initiate?credit_kind={credit_kind}",
                          "customer", statuses=(200, 201, 202)),
    "status": Operation("GET", CUSTOMER + "?credit_kind={credit_kind}", "customer"),
}


def valid_uuid(value: str | None) -> str:
    try:
        result = UUID(value)
        if result.int:
            return str(result)
    except (TypeError, ValueError, AttributeError):
        pass
    raise FlowError("An eligibility UUID is required; register eligibility first.")


def group_code(value: str | None) -> str:
    if not value or not re.fullmatch(r"[a-z][a-z0-9_]{0,63}", value):
        raise FlowError("Provide a valid credit group code.")
    return value


def execute(
    session: FlowSession, action: str, *, kind: str | None = None,
    eligibility_id: str | None = None, scope: str = "individual",
    limit_minor: int | None = None, group: str | None = None,
    group_name: str | None = None, enabled: bool | None = None,
    national_code: str | None = None, mobile: str | None = None,
    replay_key: str | None = None,
) -> dict:
    op = OPERATIONS[action]
    params, body = None, None
    if replay_key and not op.idempotent:
        raise FlowError("This endpoint has no Idempotency-Key contract.")
    if action in ("initiate", "status", "allocate") and kind not in KINDS:
        raise FlowError("Select exactly one supported credit kind.")
    if action in ("initiate", "status"):
        params = {"credit_kind": kind}
    elif action == "eligibility":
        params = {"eligibility_id": valid_uuid(eligibility_id)}
    elif action == "put-group":
        if not group_name or enabled is None:
            raise FlowError("Group name and an explicit enabled/disabled choice are required.")
        params = {"group_code": group_code(group)}
        body = {"name": group_name, "enabled": enabled}
    elif action == "register-eligibility":
        if not national_code or not re.fullmatch(r"[0-9]{10}", national_code):
            raise FlowError("A ten-digit national code is required.")
        if not mobile or not re.fullmatch(r"\+[1-9][0-9]{7,14}", mobile):
            raise FlowError("An E.164 mobile number is required.")
        body = {"national_code": national_code, "mobile_e164": mobile}
        if group is not None:
            body["group_code"] = group_code(group)
    elif action == "allocate":
        if limit_minor is None or not 0 < limit_minor < 2**64:
            raise FlowError("Supply a positive IRR limit in minor units.")
        body = {"scope": scope, "credit_kind": kind, "currency": "IRR",
                "strategy": "fixed_limit", "fixed_amount_minor": limit_minor}
        if scope == "individual":
            body["eligibility_id"] = valid_uuid(eligibility_id)
        elif scope == "group":
            body["group_code"] = group_code(group)
        else:
            raise FlowError("Scope must be individual or group.")
    result = session.perform(op, params=params, body=body,
                             label=action.replace("-", " ").capitalize(), replay_key=replay_key)
    if action == "register-eligibility":
        entries = result.get("data")
        if not isinstance(entries, list) or len(entries) != 1 or not isinstance(entries[0], dict):
            raise FlowError("Expected one eligibility entry in a successful response.")
        entry_id = valid_uuid(entries[0].get("id"))
        session.remember("credit_eligibility_id", entry_id)
        return {"data": {"id": entry_id}}
    if action == "eligibility":
        # Do not expose mobile aliases or national codes outside the API layer.
        return {"data": {"id": valid_uuid(eligibility_id)}}
    return result


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    add_common_options(parser)
    parser.add_argument("action", nargs="?", choices=tuple(OPERATIONS))
    parser.add_argument("--kind", choices=KINDS)
    parser.add_argument("--eligibility-id")
    parser.add_argument("--scope", choices=("individual", "group"), default="individual")
    parser.add_argument("--limit-minor", type=int)
    parser.add_argument("--group")
    parser.add_argument("--group-name")
    status = parser.add_mutually_exclusive_group()
    status.add_argument("--enable", dest="enabled", action="store_true")
    status.add_argument("--disable", dest="enabled", action="store_false")
    parser.set_defaults(enabled=None)
    parser.add_argument("--replay-key", help="Reuse the UUID from the original admin mutation")
    args = parser.parse_args(argv)
    try:
        session = FlowSession.from_args(args)
        action = args.action
        if not action and not session.non_interactive:
            action = interactive.select("Customer credit", [(x, x) for x in OPERATIONS])
        if not action:
            raise FlowError("An action is required in non-interactive mode.")
        kind = args.kind
        if not kind and action in ("allocate", "initiate", "status") and not session.non_interactive:
            kind = interactive.select("Credit product", [(x, x) for x in KINDS])
        national, mobile = None, None
        if action == "register-eligibility":
            national = session.secret("BNPL_TEST_NATIONAL_CODE", "Test national code")
            mobile = session.secret("BNPL_TEST_MOBILE_E164", "Test mobile (E.164)")
        result = execute(
            session, action, kind=kind,
            eligibility_id=args.eligibility_id or session.state.get("credit_eligibility_id"),
            scope=args.scope, limit_minor=args.limit_minor, group=args.group,
            group_name=args.group_name, enabled=args.enabled, national_code=national,
            mobile=mobile, replay_key=args.replay_key,
        )
        if action == "register-eligibility":
            print(cli_style.ok(f"Eligibility ID: {result['data']['id']}"))
        if action == "initiate":
            outcome = result.get("data", {}).get("result")
            if outcome == "pending":
                print(cli_style.warn("The request is pending; no limit has been awarded."))
            elif outcome in {"denied", "canceled"}:
                print(cli_style.warn("This initiation did not award credit."))
            print(cli_style.warn("Run status for this product and check spendable credit before checkout."))
        session.summary()
        return 0
    except (FlowError, KeyboardInterrupt, EOFError):
        exc = sys.exc_info()[1]
        print(cli_style.err(str(exc) if isinstance(exc, FlowError) else "Canceled."), file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
