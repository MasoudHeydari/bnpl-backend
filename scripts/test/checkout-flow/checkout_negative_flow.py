#!/usr/bin/env python3
"""Verify one expected business denial against a disposable local checkout."""

from __future__ import annotations

import os
import re
from uuid import uuid4

from checkout_cli import add_control, add_order, connect, credit_kind, finish, parser, terminal
from lib.env_config import load_suite_env
from checkout_steps import (HOSTED, KINDS, PARTNER, CheckoutError, approved, call, choose,
                            data, gen, poll, publish_payment, session)
from hosted_confirm_flow import prepare

SCENARIOS = ("invalid-credential", "wrong-otp", "denied-plan", "insufficient-credit",
             "over-merchant-cap", "failure", "cancel-payment", "expire-payment",
             "cancel-order", "expired-session", "idempotent-replay", "early-verify",
             "stale-generation")

def main(argv: list[str] | None = None) -> None:
    argv = load_suite_env(__file__, argv)
    p = parser(__doc__)
    add_order(p)
    add_control(p)
    p.add_argument("scenario", choices=SCENARIOS)
    p.add_argument("--expect-reason", default=os.getenv("BNPL_EXPECT_DENIAL_REASON"),
                   help="require the exact denial reason if exposed by this API")
    args = p.parse_args(argv)
    client = connect(args)
    name = args.scenario
    no_terminal = name in {"wrong-otp", "stale-generation", "expired-session", "failure", "cancel-payment", "expire-payment"}
    headers = {} if no_terminal else terminal(client)
    try:
        if name == "idempotent-replay":
            original, payload = prepare(args, client, headers)
            replay = data(client, "POST", PARTNER, payload, headers, (200,))
            if session(original.get("checkout_session_token")) != session(replay.get("checkout_session_token")):
                raise CheckoutError("replay changed the checkout session")
        elif name in {"denied-plan", "insufficient-credit", "over-merchant-cap"}:
            kind = credit_kind(args)
            created, _ = prepare(args, client, headers)
            token = session(created.get("checkout_session_token"))
            response = choose(client, HOSTED + token, kind, gen(created))
            offer = response.get("offer") or {}
            reason = offer.get("reason") or {}
            if offer.get("outcome") != "denied" or response.get("contract"):
                raise CheckoutError("the checkout selection was not denied")
            projection = data(client, "GET", HOSTED + token)
            option = next((item for item in (projection.get("credit_options") or [])
                           if item.get("credit_kind") == kind), {})
            reason_code = reason.get("code") or (option.get("reason") or {}).get("code")
            if args.expect_reason and reason_code != args.expect_reason:
                raise CheckoutError("checkout was denied but the requested reason was not confirmed by the public API")
            if not reason_code:
                print("WARN: public Hosted API did not disclose the denial reason; only the denial was verified.")
            client.confirm("Cancel this denied disposable local order")
            canceled = data(client, "POST", PARTNER + "/" + token + "/cancel", headers=headers)
            if canceled.get("status") != "canceled":
                raise CheckoutError("denied disposable order did not cancel")
        else:
            token = session(client.secret("BNPL_CHECKOUT_TOKEN", "Existing disposable checkout token"))
            hosted = HOSTED + token
            partner = PARTNER + "/" + token
            if name == "invalid-credential":
                invalid = {**headers, "X-API-Key": "invalid-test-credential"}
                call(client, "GET", partner, headers=invalid, statuses=(401,))
            elif name == "early-verify":
                current = data(client, "GET", partner, headers=headers)
                order = current.get("merchant_order_id")
                if not isinstance(order, str) or current.get("status") not in {"open", "processing", "confirming"}:
                    raise CheckoutError("early Verify needs an existing order before financial eligibility")
                client.confirm("Test one pre-financial Verify on the disposable order")
                call(client, "POST", partner + "/verify", {"merchant_order_id": order}, headers, (409,))
            elif name == "cancel-order":
                client.confirm("Cancel the existing disposable local checkout")
                canceled = data(client, "POST", partner + "/cancel", headers=headers)
                if canceled.get("status") != "canceled":
                    raise CheckoutError("BNPL did not report the expected canceled state")
            elif name == "expired-session":
                expired = data(client, "GET", hosted + "/confirmation-status")
                if expired.get("status") != "expired" and expired.get("confirmation_status") != "expired":
                    raise CheckoutError("the existing checkout has not expired")
            elif name == "stale-generation":
                current = data(client, "GET", hosted)
                generation = gen(current)
                selected = current.get("selected_credit_kind")
                if generation < 2 or selected not in KINDS or current.get("status") != "open":
                    raise CheckoutError("use an open disposable checkout where a kind has already been selected")
                alternate = next(kind for kind in KINDS if kind != selected)
                client.confirm("Check that stale generation cannot update the selected financing kind")
                call(client, "PUT", hosted + "/selection",
                     {"credit_kind": alternate, "expected_evaluation_generation": generation - 1}, statuses=(409,))
                after = data(client, "GET", hosted)
                if gen(after) != generation or after.get("selected_credit_kind") != selected:
                    raise CheckoutError("stale mutation changed the selection")
            elif name == "wrong-otp":
                current = data(client, "GET", hosted)
                approved(current)
                generation = gen(current)
                good = client.secret("BNPL_CHECKOUT_OTP", "Correct outstanding OTP; never logged")
                if not re.fullmatch(r"[0-9]{6}", good):
                    raise CheckoutError("a current six-digit OTP is required for a deliberate single negative comparison")
                wrong = str((int(good[0]) + 1) % 10) + good[1:]
                client.confirm("Send one intentionally wrong OTP for this disposable checkout")
                call(client, "POST", hosted + "/confirm", {"otp_code": wrong, "expected_evaluation_generation": generation},
                     {"Idempotency-Key": str(uuid4())}, statuses=(400,))
                after = data(client, "GET", hosted + "/confirmation-status")
                if after.get("status") != "open" or after.get("confirmation_status") != "not_started":
                    raise CheckoutError("wrong OTP did not leave the checkout unconfirmed")
            else:
                control = connect(args, control=True)
                redirect = control.secret("BNPL_PAYMENT_REDIRECT", "Issued Fake Provider redirect")
                key = control.secret("BNPL_DEV_CONTROL_TOKEN", "Development Control token")
                outcome = {"failure": "failure", "cancel-payment": "cancel", "expire-payment": "expire"}[name]
                before = data(client, "GET", hosted + "/confirmation-status")
                if before.get("confirmation_status") not in {"payment_action_required", "payment_processing"}:
                    raise CheckoutError("existing checkout must be waiting on a payment")
                control.confirm("Publish one explicitly selected non-success Fake Provider outcome")
                try:
                    publish_payment(control, args.fake_control_base, key, redirect, outcome)
                    after = poll(lambda: data(client, "GET", hosted + "/confirmation-status"),
                                 attempts=args.poll_attempts, delay=args.poll_interval)
                finally:
                    control.summary()
                if after.get("status") in {"verify_pending", "completed"}:
                    raise CheckoutError("BNPL treated the non-success outcome as purchase success")
        print("PASS: observed expected " + name + " behavior.")
    finally:
        client.summary()

if __name__ == "__main__":
    finish(main)
