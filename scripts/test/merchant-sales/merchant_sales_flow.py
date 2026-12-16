#!/usr/bin/env python3
"""View completed BNPL sales with the gateway-resolved outlet scope."""

from __future__ import annotations

import argparse
import sys
from datetime import datetime
from pathlib import Path
from urllib.parse import urlencode
from uuid import UUID

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from lib.env_config import EnvConfigError, load_suite_env
from lib.merchant_flow import FlowError, FlowSession, Operation, add_common_options

OPERATIONS = {"list": Operation("GET", "/api/v1/merchant/sales", "merchant")}


def sales_path(
    *,
    pagination: str = "keyset",
    limit: int = 20,
    channel: str | None = None,
    page: int | None = None,
    after_id: str | None = None,
    after_created_at: str | None = None,
) -> str:
    """Build the exact mounted query; never follow an arbitrary next URL."""
    if not 1 <= limit <= 100:
        raise ValueError("limit must be 1 through 100")
    if pagination not in {"keyset", "page"}:
        raise ValueError("pagination must be keyset or page")
    if channel is not None and channel not in {"online", "pos", "payment_link"}:
        raise ValueError("invalid purchase channel")
    query = {"pagination": pagination, "limit": str(limit)}
    if channel:
        query["purchase_channel"] = channel
    if pagination == "page":
        if after_id is not None or after_created_at is not None:
            raise ValueError("page pagination does not use keyset cursors")
        if page is not None and page < 1:
            raise ValueError("page must be positive")
        query["page"] = str(page or 1)
    else:
        if page is not None:
            raise ValueError("page is valid only for page pagination")
        if bool(after_id) != bool(after_created_at):
            raise ValueError("provide both after-id and after-created-at")
        if after_id and after_created_at:
            try:
                identifier = UUID(after_id)
                timestamp = datetime.fromisoformat(after_created_at.replace("Z", "+00:00"))
            except ValueError:
                raise ValueError("provide a nonzero UUID and an RFC3339 timestamp") from None
            if not identifier.int or timestamp.tzinfo is None or "T" not in after_created_at:
                raise ValueError("provide a nonzero UUID and an RFC3339 timestamp")
            query.update(after_id=str(identifier), after_created_at=after_created_at)
    return f"{OPERATIONS['list'].path}?{urlencode(query)}"


def list_sales(session: FlowSession, **filters) -> dict:
    _, payload = session.request("GET", sales_path(**filters), actor="merchant")
    if not isinstance(payload.get("data"), list):
        raise FlowError("Sales response data must be an array")
    return payload


def main(argv=None) -> int:
    try:
        argv = load_suite_env(__file__, argv)
    except EnvConfigError as error:
        print(str(error), file=sys.stderr)
        return 2
    parser = argparse.ArgumentParser(description=__doc__)
    add_common_options(parser)
    parser.add_argument("--pagination", choices=("keyset", "page"), default="keyset")
    parser.add_argument("--limit", type=int, default=20)
    parser.add_argument("--channel", choices=("online", "pos", "payment_link"))
    parser.add_argument("--page", type=int)
    parser.add_argument("--after-id")
    parser.add_argument("--after-created-at")
    args = parser.parse_args(argv)
    try:
        session = FlowSession.from_args(args)
        list_sales(
            session, pagination=args.pagination, limit=args.limit, channel=args.channel,
            page=args.page, after_id=args.after_id, after_created_at=args.after_created_at,
        )
        session.summary()
    except (FlowError, ValueError) as exc:
        print(str(exc), file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
