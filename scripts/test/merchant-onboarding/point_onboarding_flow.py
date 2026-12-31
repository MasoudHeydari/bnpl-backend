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

DRAFT = "/api/v1/merchant/onboarding/draft"
MERCHANT = "/api/v1/merchant"
ADMIN = "/api/v1/admin/merchant"
APPLICATION = MERCHANT + "/onboarding/applications/{application_id}"
ADMIN_APPLICATIONS = ADMIN + "/onboarding/applications"
OPERATIONS = {
    "open": Operation("POST", DRAFT, "merchant", idempotent=True),
    "new": Operation("POST", DRAFT + "?start_new=true", "merchant", idempotent=True),
    "select": Operation("PUT", DRAFT + "/sales-channel", "merchant", idempotent=True,
                        required=("draft_id", "expected_revision", "sales_channel_id")),
    "seal": Operation("POST", DRAFT + "/seal", "merchant", idempotent=True,
                      required=("draft_id", "expected_revision")),
    "status": Operation("GET", MERCHANT + "/onboarding/status", "merchant", query=("draft_id",)),
    "advance": Operation("POST", APPLICATION + "/advance", "merchant"),
    "plans": Operation("POST", APPLICATION + "/financing-plans", "merchant", idempotent=True,
                       required=("plan_version_ids",)),
    "admin-list": Operation("GET", ADMIN_APPLICATIONS, "admin",
                            query=("external_merchant_id", "stage", "status", "limit", "after_id", "after_created_at", "order")),
    "admin-detail": Operation("GET", ADMIN_APPLICATIONS + "/{application_id}", "admin", query=("external_merchant_id",)),
    "admin-history": Operation("GET", ADMIN_APPLICATIONS + "/{application_id}/reviews", "admin",
                               query=("external_merchant_id", "before_revision", "limit")),
    "admin-review": Operation("POST", ADMIN_APPLICATIONS + "/{application_id}/review", "admin", idempotent=True,
                              required=("external_merchant_id", "expected_review_revision", "action", "reason")),
    "lifecycle": Operation("POST", MERCHANT + "/acceptance-points/{acceptance_point_id}/lifecycle", "merchant", idempotent=True,
                           required=("expected_revision", "status", "reason")),
    "admin-lifecycle": Operation("POST", ADMIN + "/acceptance-points/{acceptance_point_id}/lifecycle", "admin", idempotent=True,
                                 required=("external_merchant_id", "expected_revision", "status", "reason")),
    "document": Operation("GET", MERCHANT + "/agreements/{agreement_id}/document", "merchant", document=True),
    "accept-master": Operation("POST", MERCHANT + "/master-agreements/{agreement_id}/accept", "merchant", idempotent=True,
                               required=("accepted", "template_id", "template_version", "document_sha256")),
    "accept-annex": Operation("POST", MERCHANT + "/acceptance-point-annexes/{agreement_id}/accept", "merchant", idempotent=True,
                              required=("accepted", "template_id", "template_version", "document_sha256")),
    "activate-point": Operation("POST", MERCHANT + "/acceptance-points/{acceptance_point_id}/activate", "merchant", idempotent=True,
                                required=("expected_revision",)),
    "publish": Operation("POST", MERCHANT + "/payment-links", "merchant", statuses=(201, 200), idempotent=True,
                         required=("point_id", "expected_activation_revision", "plan_id", "plan_version_id"), sensitive_response=True),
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


def required_reason(value: str | None) -> str:
    if not value or not value.strip() or len(value) > 500:
        raise FlowError("provide a nonempty reason, at most 500 characters")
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
    elif action in ("advance", "plans"):
        params = {"application_id": nonzero_uuid(args.draft_id, "draft_id")}
        if action == "plans":
            versions = [nonzero_uuid(value, "plan_version_id") for value in (args.plan_version_id or [])]
            if not versions or len(set(versions)) != len(versions):
                raise FlowError("choose one or more distinct offered plan version IDs")
            body = {"plan_version_ids": versions}
    elif action in ("admin-list", "admin-detail", "admin-history", "admin-review"):
        if action != "admin-list":
            params = {"application_id": nonzero_uuid(args.draft_id, "draft_id")}
        if action == "admin-review":
            body = {"external_merchant_id": nonzero_uuid(args.merchant_id, "merchant_id"),
                    "expected_review_revision": revision(args.revision),
                    "action": args.decision, "reason": required_reason(args.reason)}
            if args.decision not in ("approve", "retry", "reject"):
                raise FlowError("review requires --decision approve, retry or reject")
        else:
            query = {}
            if action != "admin-list" or args.merchant_id:
                query["external_merchant_id"] = nonzero_uuid(args.merchant_id, "merchant_id")
            if action == "admin-list":
                for key in ("stage", "status", "after_id", "after_created_at", "order"):
                    if getattr(args, key):
                        query[key] = getattr(args, key)
            if action in ("admin-list", "admin-history") and args.limit is not None:
                if not 1 <= args.limit <= 100:
                    raise FlowError("limit must be between 1 and 100")
                query["limit"] = args.limit
            if action == "admin-history" and args.before_revision is not None:
                query["before_revision"] = revision(args.before_revision)
    elif action in ("lifecycle", "admin-lifecycle"):
        params = {"acceptance_point_id": nonzero_uuid(args.point_id, "point_id")}
        if args.status not in ("suspended", "pending_readiness", "terminated"):
            raise FlowError("lifecycle requires an explicit suspend, pending_readiness or terminate status")
        body = {"expected_revision": revision(args.revision, 0), "status": args.status,
                "reason": required_reason(args.reason)}
        if action == "admin-lifecycle":
            body["external_merchant_id"] = nonzero_uuid(args.merchant_id, "merchant_id")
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
            params, body = {"acceptance_point_id": point}, {"expected_revision": revision(args.revision, 0)}
        else:
            versions = args.plan_version_id or []
            if len(versions) != 1:
                raise FlowError("publication requires exactly one offered plan version")
            body = {"point_id": point, "expected_activation_revision": revision(args.revision),
                    "plan_id": nonzero_uuid(args.plan_id, "plan_id"),
                    "plan_version_id": nonzero_uuid(versions[0], "plan_version_id")}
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
                "point-id", "output", "token-output", "replay-key", "plan-id", "merchant-id",
                "stage", "status", "after-id", "after-created-at", "order", "decision", "reason"):
        parser.add_argument("--" + key)
    parser.add_argument("--plan-version-id", action="append")
    parser.add_argument("--limit", type=int)
    parser.add_argument("--before-revision", type=int)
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
