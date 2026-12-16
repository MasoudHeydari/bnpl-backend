"""Inputs and secret handoff shared only by the independent checkout scripts."""

from __future__ import annotations

import argparse
import os
import sys
from collections.abc import Callable
import tempfile
from pathlib import Path
from urllib.parse import urlsplit

SCRIPTS_DIR = Path(__file__).resolve().parents[1]
if str(SCRIPTS_DIR) not in sys.path:
    sys.path.insert(0, str(SCRIPTS_DIR))

from lib import cli_style  # noqa: E402
from lib.env_config import EnvConfigError  # noqa: E402
from lib.interactive import select  # noqa: E402
from lib.merchant_flow import DEFAULT_BASE_URL, FlowError, FlowSession  # noqa: E402
from checkout_steps import CheckoutError, KINDS, SAFE_OUTCOMES  # noqa: E402


def parser(description: str) -> argparse.ArgumentParser:
    p = argparse.ArgumentParser(description=description)
    p.add_argument("--base-url", default=os.getenv("BNPL_BASE_URL", DEFAULT_BASE_URL))
    p.epilog = "Use --env-file PATH to select a private BNPL suite environment file."
    p.add_argument("--non-interactive", action="store_true")
    p.add_argument("--confirm-write", action="store_true", help="explicitly permit local writes without prompts")
    p.add_argument("--poll-attempts", type=int, default=30)
    p.add_argument("--poll-interval", type=float, default=1.0)
    p.add_argument("--state-file", default=os.getenv("BNPL_FLOW_STATE_FILE"),
                   help="optional origin-bound state for non-sensitive IDs; no tokens stored")
    p.add_argument("--save-checkout-token", action="store_true",
                   help="write the new token to a separate temporary mode-0600 credential file")
    p.add_argument("--save-payment-url", action="store_true",
                   help="explicitly write the payment URL to a temporary mode-0600 file; never print it")
    p.add_argument("--kind", choices=KINDS, default=os.getenv("BNPL_CREDIT_KIND") or None)
    return p


def add_order(p: argparse.ArgumentParser) -> None:
    p.add_argument("--outlet-id", default=os.getenv("BNPL_EXTERNAL_OUTLET_ID"))
    p.add_argument("--order-id", default=os.getenv("BNPL_MERCHANT_ORDER_ID"))
    p.add_argument("--idempotency-key", default=os.getenv("BNPL_CHECKOUT_IDEMPOTENCY_KEY"))
    p.add_argument("--amount-minor", type=int, default=os.getenv("BNPL_AMOUNT_MINOR") or None)
    p.add_argument("--currency", default=os.getenv("BNPL_CURRENCY", "IRR"))
    p.add_argument("--destination", default=os.getenv("BNPL_RETURN_DESTINATION"))
    p.add_argument("--prefer-kind", choices=KINDS, help="merchant advisory preference, not customer selection")


def add_control(p: argparse.ArgumentParser) -> None:
    p.add_argument("--fake-control-base", default=os.getenv("BNPL_FAKE_CONTROL_BASE"))
    p.add_argument("--fake-otp-template", default=os.getenv("BNPL_FAKE_OTP_TEMPLATE"))
    p.add_argument("--fake-outcome", choices=SAFE_OUTCOMES, default=os.getenv("BNPL_FAKE_OUTCOME") or None)


def connect(args: argparse.Namespace, *, control: bool = False) -> FlowSession:
    address = args.fake_control_base if control else args.base_url
    if not address:
        raise CheckoutError("explicit " + ("--fake-control-base" if control else "--base-url") + " required")
    if control:
        try:
            host = urlsplit(address).hostname
        except ValueError:
            raise CheckoutError("invalid Development Control origin") from None
        if host not in {"localhost", "127.0.0.1", "::1"}:
            raise CheckoutError("Development Control requires a literal loopback origin or localhost")
    return FlowSession(address, non_interactive=args.non_interactive,
                       confirm_write=args.confirm_write, state_file=None if control else args.state_file)


def field(value: str | None, label: str, args: argparse.Namespace) -> str:
    if value:
        return value
    if args.non_interactive or not sys.stdin.isatty():
        raise CheckoutError("missing required " + label)
    result = input(f"{label}: ").strip()
    if not result:
        raise CheckoutError("missing required " + label)
    return result


def amount(args: argparse.Namespace) -> int:
    value = args.amount_minor
    if value is None:
        text = field(None, "amount in minor units", args)
        try:
            value = int(text)
        except ValueError:
            raise CheckoutError("amount must be a positive integer") from None
    if value <= 0:
        raise CheckoutError("amount must be positive")
    return value


def credit_kind(args: argparse.Namespace) -> str:
    if args.kind is not None:
        if args.kind not in KINDS:
            raise CheckoutError("unknown credit kind")
        return args.kind
    if args.non_interactive or not sys.stdin.isatty():
        raise CheckoutError("missing --kind (or BNPL_CREDIT_KIND)")
    return select("Choose the customer's credit kind", [(item, item) for item in KINDS])


def terminal(client: FlowSession) -> dict[str, str]:
    terminal_id = os.getenv("BNPL_TERMINAL_ID") or client.state.get("terminal_id")
    return {"X-Terminal-Id": terminal_id or client.secret("BNPL_TERMINAL_ID", "Terminal ID"),
            "X-API-Key": client.secret("BNPL_API_KEY", "Issued terminal API key")}


def handoff(args: argparse.Namespace, redirect: str) -> None:
    try:
        parsed = urlsplit(redirect)
    except ValueError:
        raise CheckoutError("server returned an invalid payment redirect") from None
    if parsed.scheme not in {"http", "https"} or not parsed.netloc or parsed.username or parsed.password:
        raise CheckoutError("server returned an invalid payment redirect")
    if not args.save_payment_url:
        print(cli_style.warn("Payment required; use --save-payment-url to receive the sensitive URL privately."))
        return
    private_handoff("payment-url", redirect)


def private_handoff(kind: str, value: str) -> None:
    if any(ord(ch) < 32 or ord(ch) == 127 for ch in value):
        raise CheckoutError("invalid credential to write")
    try:
        fd, path = tempfile.mkstemp(prefix=f"bnpl-{kind}-", suffix=".txt", dir="/tmp", text=True)
        with os.fdopen(fd, "w", encoding="utf-8") as output:
            output.write(value + "\n")
    except OSError:
        if "path" in locals():
            Path(path).unlink(missing_ok=True)
        raise CheckoutError("could not write private credential file") from None
    print(cli_style.warn(f"Sensitive {kind} saved in {path}; use privately, then delete the file."))


def finish(main: Callable[[], None]) -> None:
    try:
        main()
    except (CheckoutError, FlowError, EnvConfigError) as exc:
        print(cli_style.err(str(exc)), file=sys.stderr)
        raise SystemExit(1) from None
    except (KeyboardInterrupt, EOFError):
        raise SystemExit("Checkout flow stopped; use the same idempotency key to inspect or replay.") from None
