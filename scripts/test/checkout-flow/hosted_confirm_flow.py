#!/usr/bin/env python3
"""Exercise Partner create, Hosted customer confirmation and Merchant Verify."""

from __future__ import annotations

from checkout_cli import (add_control, add_order, amount, connect, credit_kind,
                          field, finish, handoff, parser, private_handoff, terminal)
from lib.env_config import load_suite_env
from checkout_steps import (HOSTED, PARTNER, CheckoutError, approved, choose, confirm,
                            create, data, gen, issue_otp, poll, publish_payment,
                            read_dev_otp, session)

def prepare(args, client, headers):
    order = field(args.order_id, "unique merchant order ID", args)
    idempotency = field(args.idempotency_key, "stable checkout idempotency key", args)
    buyer_phone = client.secret("BNPL_CUSTOMER_PHONE", "Merchant-asserted customer phone")
    body = {"external_outlet_id": field(args.outlet_id or client.state.get("external_outlet_id"), "Merchant Service external outlet ID", args),
            "merchant_order_id": order, "idempotency_key": idempotency,
            "customer_phone_number": buyer_phone, "return_destination_name": field(args.destination, "registered return destination", args),
            "requested_amount_minor": amount(args), "currency": args.currency}
    client.confirm("Create or replay an order on the local Merchant terminal")
    result = create(client, headers, body)
    return result, body

def main(argv: list[str] | None = None) -> None:
    argv = load_suite_env(__file__, argv)
    p = parser(__doc__)
    add_order(p)
    add_control(p)
    p.add_argument("--prepare-only", action="store_true", help="stop after creating/replaying a session and selecting credit; no OTP requested")
    p.add_argument("--issue-otp-only", action="store_true", help="stop after issuing OTP; resume with the manually obtained code")
    p.add_argument("--otp-already-issued", action="store_true", help="confirm the current selected offer without issuing again; requires --resume")
    p.add_argument("--resume", action="store_true", help="read existing session from BNPL_CHECKOUT_TOKEN (or hidden prompt)")
    args = p.parse_args(argv)
    client = connect(args)
    control = connect(args, control=True) if args.fake_control_base else None
    if (args.fake_otp_template or args.fake_outcome) and not control:
        raise CheckoutError("Fake OTP or payment outcome requires --fake-control-base")
    control_key = (control.secret("BNPL_DEV_CONTROL_TOKEN", "Development Control token")
                   if args.fake_otp_template or args.fake_outcome else None)
    if args.otp_already_issued and (not args.resume or args.prepare_only or args.issue_otp_only or args.prefer_kind):
        raise CheckoutError("--otp-already-issued requires --resume and cannot change or reissue the offer")
    if args.issue_otp_only and args.prepare_only:
        raise CheckoutError("choose either --prepare-only or --issue-otp-only")
    manual_code = None
    if client.non_interactive and not args.fake_otp_template and not (args.prepare_only or args.issue_otp_only):
        if args.otp_already_issued:
            manual_code = client.secret("BNPL_CHECKOUT_OTP", "Outstanding checkout OTP")
        elif not args.resume:
            raise CheckoutError("non-interactive manual OTP requires --issue-otp-only, followed by --resume --otp-already-issued")
    # For a new checkout, resolve mandatory customer selection before any writes.
    kind = credit_kind(args) if not args.resume else None
    headers = terminal(client)
    try:
        if args.resume:
            token = session(client.secret("BNPL_CHECKOUT_TOKEN", "Checkout session token"))
            merchant_path = PARTNER + "/" + token
            status = data(client, "GET", merchant_path, headers=headers)
            if status.get("status") in {"completed", "verify_pending", "canceled", "expired", "unavailable"}:
                complete(client, headers, token, status)
                return
            if status.get("status") != "open":
                complete(client, headers, token, poll(lambda: data(client, "GET", merchant_path, headers=headers),
                                                       attempts=args.poll_attempts, delay=args.poll_interval))
                return
            phone = client.secret("BNPL_CUSTOMER_PHONE", "Customer phone") if args.fake_otp_template else None
        else:
            initial, body = prepare(args, client, headers)
            token = session(initial.get("checkout_session_token"))
            if args.save_checkout_token:
                private_handoff("checkout-token", token)
            phone = body["customer_phone_number"]
            if initial.get("status") != "open":
                raise CheckoutError("idempotent replay returned an existing checkout; use --resume")
        if client.non_interactive and not (manual_code or args.fake_otp_template or args.prepare_only or args.issue_otp_only):
            raise CheckoutError("open checkout needs --issue-otp-only or --otp-already-issued for manual non-interactive OTP")
        merchant_path = PARTNER + "/" + token
        hosted_path = HOSTED + token
        if args.prefer_kind:
            client.confirm("Set the terminal's advisory credit-kind preference")
            data(client, "PUT", merchant_path + "/credit-kind", {"credit_kind": args.prefer_kind}, headers)
        current = data(client, "GET", hosted_path)
        if args.otp_already_issued:
            approved(current)
            generation = gen(current)
        else:
            kind = kind or credit_kind(args)
            client.confirm("Select the customer's credit kind")
            selection = choose(client, hosted_path, kind, gen(current))
            approved(selection)
            generation = gen(selection)
            if args.prepare_only:
                print("PASS: Approved offer prepared; no OTP or payment was created.")
                return
            client.confirm("Issue an OTP for the approved offer")
            issue_otp(client, hosted_path, generation)
            if args.issue_otp_only:
                print("PASS: BNPL reports an available OTP; no confirmation sent.")
                return
        otp = (read_dev_otp(control, control_key, phone, args.fake_otp_template)
               if args.fake_otp_template else manual_code or client.secret("BNPL_CHECKOUT_OTP", "Single-use checkout OTP"))
        client.confirm("Confirm the selected offer with the customer's OTP")
        confirmed = confirm(client, hosted_path, generation, otp=otp)
        if confirmed.get("reconfirm_required"):
            raise CheckoutError("offer changed; inspect it and explicitly continue with --resume")
        if confirmed.get("payment_required"):
            redirect = confirmed.get("redirect_url")
            if not isinstance(redirect, str) or not redirect:
                raise CheckoutError("payment required but response lacks a redirect URL")
            if args.fake_outcome:
                control.confirm("Publish the chosen Fake Provider outcome; publication is not settlement")
                publish_payment(control, args.fake_control_base, control_key, redirect, args.fake_outcome)
            else:
                handoff(args, redirect)
                if not args.save_payment_url:
                    return
        elif args.fake_outcome:
            print("No initial payment is required; no provider event was created.")
        poll(lambda: data(client, "GET", hosted_path + "/confirmation-status"),
             attempts=args.poll_attempts, delay=args.poll_interval)
        complete(client, headers, token, data(client, "GET", merchant_path, headers=headers))
    finally:
        client.summary()
        if control is not None:
            control.summary()

def complete(client, headers, token, status) -> None:
    current = status.get("status")
    if current == "verify_pending":
        order = status.get("merchant_order_id")
        if not isinstance(order, str) or not order:
            raise CheckoutError("partner status missing merchant order")
        client.confirm("Merchant Verify for this financially recognized local checkout")
        from checkout_steps import verify
        verify(client, headers, token, order)
        print("PASS: Merchant Verify completed.")
    elif current == "completed":
        print("PASS: BNPL reports checkout completed.")
    else:
        raise CheckoutError("BNPL has not reported a financially recognized checkout; no Verify sent")

if __name__ == "__main__":
    finish(main)
