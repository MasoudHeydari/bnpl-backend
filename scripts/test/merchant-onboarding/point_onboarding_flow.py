#!/usr/bin/env python3
"""Exercise the outletless onboarding API with real authenticated actors."""
from __future__ import annotations

import argparse
import hashlib
from pathlib import Path
import re
import sys
from uuid import UUID

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from lib import cli_style
from lib.env_config import EnvConfigError, load_suite_env
from lib.merchant_flow import FlowError, FlowSession, Operation, add_common_options, secure_output

DRAFT = "/api/v1/merchant/onboarding-draft"
MERCHANT = "/api/v1/merchant"
OPERATIONS = {
    "open": Operation("POST", DRAFT, "merchant", idempotent=True),
    "new": Operation("POST", DRAFT + "?start_new=true", "merchant", idempotent=True),
    "select": Operation("PUT", DRAFT + "/channel", "merchant", idempotent=True,
                        required=("draft_id", "expected_revision", "sales_channel_id")),
    "seal": Operation("POST", DRAFT + "/seal", "merchant", idempotent=True,
                      required=("draft_id", "expected_revision")),
    "status": Operation("GET", MERCHANT + "/onboarding/status", "merchant", query=("draft_id",)),
    "document": Operation("GET", MERCHANT + "/agreements/{agreement_id}/document", "merchant", document=True),
    "accept-master": Operation("POST", MERCHANT + "/master-agreements/{agreement_id}/accept", "merchant", idempotent=True,
                               required=("accepted", "template_id", "template_version", "document_sha256")),
    "accept-annex": Operation("POST", MERCHANT + "/point-annexes/{agreement_id}/accept", "merchant", idempotent=True,
                              required=("accepted", "template_id", "template_version", "document_sha256")),
    "activate-point": Operation("POST", MERCHANT + "/onboarding/points/{point_id}/activate", "merchant", idempotent=True,
                                required=("expected_revision",)),
    "publish": Operation("POST", MERCHANT + "/payment/links", "merchant", statuses=(201, 200), idempotent=True,
                         required=("point_id", "expected_activation_revision"), sensitive_response=True),
}


def nonzero_uuid(value: str | None, field: str) -> str:
    try:
        parsed = UUID(value)
        if parsed.int:
            return str(parsed)
    except (TypeError, ValueError, AttributeError):
        pass
    raise FlowError(f"{field} must be a nonzero UUID")


def revision(value: int | None, minimum: int = 1) -> int:
    if type(value) is not int or value < minimum:
        raise FlowError(f"revision must be an integer >= {minimum}")
    return value


def reviewed_digest(path: str | None, expected: str | None) -> str:
    if not path or not expected or not re.fullmatch(r"[0-9a-f]{64}", expected):
        raise FlowError("acceptance requires the reviewed PDF and its exact lowercase SHA-256")
    try:
        data = Path(path).read_bytes()
    except OSError:
        raise FlowError("could not read the reviewed PDF") from None
    if not data.startswith(b"%PDF-") or hashlib.sha256(data).hexdigest() != expected:
        raise FlowError("reviewed PDF does not match the offered document SHA-256")
    return expected


def execute(session: FlowSession, action: str, args: argparse.Namespace) -> dict:
    operation = OPERATIONS[action]
    params = body = query = None
    output = None
    if action in ("select", "seal"):
        body = {"draft_id": nonzero_uuid(args.draft_id, "draft_id"), "expected_revision": revision(args.revision)}
        if action == "select":
            channel = args.channel_id
            if not channel or channel != channel.strip() or any(c in channel for c in "\r\n"):
                raise FlowError("provide the authoritative Merchant sales channel ID")
            body["sales_channel_id"] = channel
    elif action == "status" and args.draft_id:
        query = {"draft_id": nonzero_uuid(args.draft_id, "draft_id")}
    elif action in ("document", "accept-master", "accept-annex"):
        params = {"agreement_id": nonzero_uuid(args.agreement_id, "agreement_id")}
        if action == "document":
            output = args.output
        else:
            body = {"accepted": True, "template_id": nonzero_uuid(args.template_id, "template_id"),
                    "template_version": revision(args.template_version),
                    "document_sha256": reviewed_digest(args.reviewed_pdf, args.document_sha256)}
    elif action in ("activate-point", "publish"):
        point = nonzero_uuid(args.point_id, "point_id")
        if action == "activate-point":
            params, body = {"point_id": point}, {"expected_revision": revision(args.revision, 0)}
        else:
            body = {"point_id": point, "expected_activation_revision": revision(args.revision)}
    result = session.perform(operation, params=params, body=body, query=query, output=output,
                             label=action, replay_key=args.replay_key)
    if action == "publish":
        data = result.get("data", {})
        if args.token_output:
            token = data.get("public_token")
            if not isinstance(token, str) or not token or "\n" in token or "\r" in token:
                raise FlowError("API did not return a usable token")
            secure_output(Path(args.token_output), token.encode("utf-8") + b"\n")
        return {"data": {"id": nonzero_uuid(data.get("id"), "link_id"), "version": data.get("version")}}
    return result


def main(argv: list[str] | None = None) -> int:
    try:
        argv = load_suite_env(__file__, argv)
    except EnvConfigError as error:
        print(str(error), file=sys.stderr)
        return 2
    parser = argparse.ArgumentParser(description=__doc__)
    add_common_options(parser)
    parser.add_argument("action", choices=tuple(OPERATIONS))
    for key in ("draft-id", "channel-id", "agreement-id", "template-id", "document-sha256", "reviewed-pdf",
                "point-id", "output", "token-output", "replay-key"):
        parser.add_argument("--" + key)
    parser.add_argument("--revision", type=int)
    parser.add_argument("--template-version", type=int)
    args = parser.parse_args(argv)
    try:
        session = FlowSession.from_args(args)
        result = execute(session, args.action, args)
        if args.action == "document" or args.action == "publish":
            cli_style.print_json(result)
        session.summary()
        return 0
    except (FlowError, EOFError, KeyboardInterrupt) as error:
        print(cli_style.err(str(error) if isinstance(error, FlowError) else "Canceled."), file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
