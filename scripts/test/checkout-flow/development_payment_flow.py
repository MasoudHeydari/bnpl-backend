#!/usr/bin/env python3
"""Publish one outcome to the isolated Fake Provider and optionally read BNPL."""

from __future__ import annotations

from checkout_cli import add_control, connect, finish, parser
from lib.env_config import load_suite_env
from checkout_steps import (HOSTED, SAFE_OUTCOMES, CheckoutError, data, poll,
                            publish_payment, session)
from lib.interactive import select


def main(argv: list[str] | None = None) -> None:
    argv = load_suite_env(__file__, argv)
    p = parser(__doc__)
    add_control(p)
    p.add_argument("--check-hosted-status", action="store_true")
    args = p.parse_args(argv)
    control = connect(args, control=True)
    client = connect(args) if args.check_hosted_status else None
    if args.fake_outcome is None and args.non_interactive:
        raise CheckoutError("missing --fake-outcome")
    outcome = args.fake_outcome or select("Choose a Fake Provider outcome", [(o, o) for o in SAFE_OUTCOMES])
    redirect = control.secret("BNPL_PAYMENT_REDIRECT", "Issued Fake Provider redirect URL")
    key = control.secret("BNPL_DEV_CONTROL_TOKEN", "Development Control token")
    hosted_token = session(client.secret("BNPL_CHECKOUT_TOKEN", "Hosted checkout token")) if client else None
    try:
        control.confirm("Publish only to the isolated Fake Provider; this is not a real payment")
        publish_payment(control, args.fake_control_base, key, redirect, outcome)
        print("Event acknowledged (HTTP 202); this is not confirmation of payment or purchase.")
        if client:
            result = poll(lambda: data(client, "GET", HOSTED + hosted_token + "/confirmation-status"),
                          attempts=args.poll_attempts, delay=args.poll_interval)
            if outcome == "success" and result.get("status") not in {"verify_pending", "completed"}:
                raise CheckoutError("BNPL has not confirmed the expected successful outcome")
            if outcome != "success" and result.get("status") in {"verify_pending", "completed"}:
                raise CheckoutError("BNPL reports success for a non-success provider outcome")
            print("PASS: BNPL reported the expected success or non-success state.")
    finally:
        control.summary()
        if client:
            client.summary()


if __name__ == "__main__":
    finish(main)
