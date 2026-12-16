#!/usr/bin/env python3
"""Buy from a Payment Link using the isolated local customer actor (no mobile claim, terminal or SMS OTP)."""

from __future__ import annotations

import os

from checkout_cli import (add_control, amount, connect, credit_kind,
                          field, finish, handoff, parser, private_handoff)
from lib.env_config import load_suite_env
from checkout_steps import (LINKS, CheckoutError, approved, choose, confirm, data,
                            gen, poll, publish_payment, segment, session)


def main(argv: list[str] | None = None) -> None:
    argv = load_suite_env(__file__, argv)
    p = parser(__doc__)
    add_control(p)
    p.add_argument("--amount-minor", type=int, default=os.getenv("BNPL_AMOUNT_MINOR") or None)
    p.add_argument("--currency", default=os.getenv("BNPL_CURRENCY", "IRR"))
    p.add_argument("--idempotency-key", default=os.getenv("BNPL_CHECKOUT_IDEMPOTENCY_KEY"))
    p.add_argument("--resume", action="store_true", help="use the existing customer-owned checkout session token")
    args = p.parse_args(argv)
    client = connect(args)
    control = connect(args, control=True) if args.fake_control_base else None
    if args.fake_otp_template:
        raise CheckoutError("Payment Link uses the local customer actor without Hosted OTP")
    if args.fake_outcome and control is None:
        raise CheckoutError("Fake outcome requires --fake-control-base")
    if client.non_interactive and not args.resume:
        credit_kind(args)
    try:
        if args.resume:
            token = session(client.secret("BNPL_CHECKOUT_TOKEN", "Payment Link checkout session token"))
        else:
            token = segment(client.secret("BNPL_PAYMENT_LINK_TOKEN", "Merchant-issued payment link token"))
            public_path = LINKS + "/" + token
            data(client, "GET", public_path)
            key = field(args.idempotency_key, "stable Payment Link checkout idempotency key", args)
            body = {"requested_amount_minor": amount(args), "currency": args.currency}
            client.confirm("Start a new Payment Link purchase or replay the same request")
            opened = data(client, "POST", public_path + "/checkout/sessions", body,
                          {"Idempotency-Key": key}, (200, 201), actor="customer")
            if opened.get("purchase_channel") != "payment_link":
                raise CheckoutError("response does not identify a Payment Link purchase")
            token = session(opened.get("checkout_session_token"))
            if args.save_checkout_token:
                private_handoff("checkout-token", token)
        path = LINKS + "/checkout/sessions/" + token
        current = data(client, "GET", path, actor="customer")
        if current.get("status") == "open":
            if current.get("new_commitment_allowed") is False:
                raise CheckoutError("this link does not allow a new purchase")
            kind = credit_kind(args)
            client.confirm("Select an available credit kind on the authenticated Payment Link checkout")
            selection = choose(client, path, kind, gen(current), actor="customer")
            approved(selection)
            client.confirm("Confirm the selected Payment Link offer")
            confirmed = confirm(client, path, gen(selection), actor="customer")
            if confirmed.get("reconfirm_required"):
                raise CheckoutError("offer changed; inspect it and explicitly continue with --resume")
            if confirmed.get("payment_required"):
                redirect = confirmed.get("redirect_url")
                if not isinstance(redirect, str) or not redirect:
                    raise CheckoutError("payment required but response lacks a redirect URL")
                if args.fake_outcome:
                    key = control.secret("BNPL_DEV_CONTROL_TOKEN", "Development Control token")
                    control.confirm("Publish the Fake Provider outcome for this payment session")
                    publish_payment(control, args.fake_control_base, key, redirect, args.fake_outcome)
                else:
                    handoff(args, redirect)
                    if not args.save_payment_url:
                        return
        settled = poll(lambda: data(client, "GET", path, actor="customer"),
                       attempts=args.poll_attempts, delay=args.poll_interval)
        if settled.get("status") != "completed":
            raise CheckoutError("BNPL has not reported automatic Payment Link completion")
        print("PASS: BNPL reports automatic Payment Link completion.")
    finally:
        client.summary()
        if control is not None:
            control.summary()


if __name__ == "__main__":
    finish(main)
