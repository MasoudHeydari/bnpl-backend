#!/usr/bin/env python3
"""Register or update a named merchant browser-return destination."""

from __future__ import annotations

import argparse
import os
import re
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from lib.env_config import EnvConfigError, load_suite_env
from lib.merchant_flow import FlowError, FlowSession, add_common_options

BASE_PATH = "/api/v1/partner/return-destinations"


def upsert_destination(
    session: FlowSession, *, name: str, return_url: str,
    terminal_id: str, api_key: str, enabled: bool | None = None,
) -> dict:
    if not re.fullmatch(r"[a-z0-9]+(?:-[a-z0-9]+)*", name) or len(name) > 64:
        raise FlowError("Destination name must be lowercase kebab-case (max 64)")
    if not re.fullmatch(r"[1-9][0-9]*", terminal_id):
        raise FlowError("A positive public terminal ID is required")
    if not return_url or return_url != return_url.strip():
        raise FlowError("Return URL must be provided without surrounding whitespace")
    body = {"return_url": return_url}
    if enabled is not None:
        body["enabled"] = enabled
    session.confirm("Update the merchant's named return destination")
    _, payload = session.request(
        "PUT", f"{BASE_PATH}/{name}", body=body,
        headers={"X-Terminal-Id": terminal_id, "X-API-Key": api_key},
        statuses=(200,), sensitive_response=True,
    )
    if not isinstance(payload.get("data"), dict):
        raise FlowError("Return destination response data must be an object")
    return payload


def main(argv: list[str] | None = None) -> int:
    try:
        argv = load_suite_env(__file__, argv)
    except EnvConfigError as exc:
        print(str(exc), file=sys.stderr)
        return 1
    parser = argparse.ArgumentParser(description=__doc__)
    add_common_options(parser)
    parser.add_argument("--name")
    parser.add_argument("--return-url", default=os.getenv("BNPL_RETURN_URL"))
    parser.add_argument("--terminal-id", default=os.getenv("BNPL_TERMINAL_ID"))
    group = parser.add_mutually_exclusive_group()
    group.add_argument("--enable", action="store_true")
    group.add_argument("--disable", action="store_true")
    args = parser.parse_args(argv)
    try:
        session = FlowSession.from_args(args)
        if args.non_interactive and (not args.name or not args.return_url):
            raise FlowError("--name and --return-url are required in non-interactive mode")
        name = args.name or input("Destination name: ").strip()
        url = args.return_url or session.secret("BNPL_RETURN_URL", "Browser return URL")
        terminal = args.terminal_id or session.state.get("terminal_id")
        if not terminal and not args.non_interactive:
            terminal = input("Public terminal ID: ").strip()
        if not terminal:
            raise FlowError("Provide --terminal-id, BNPL_TERMINAL_ID, or local state terminal_id")
        key = session.secret("BNPL_TERMINAL_API_KEY", "Terminal API key")
        enabled = True if args.enable else False if args.disable else None
        upsert_destination(session, name=name, return_url=url, terminal_id=str(terminal), api_key=key, enabled=enabled)
        session.summary()
    except (FlowError, EOFError, KeyboardInterrupt) as exc:
        print(str(exc) or "Stopped without completing the flow", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
