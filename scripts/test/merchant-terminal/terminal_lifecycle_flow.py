#!/usr/bin/env python3
"""Manage terminals through the guarded local BNPL Development suite."""

from __future__ import annotations

import argparse
import os
import re
import sys
import time
import uuid
from pathlib import Path
from typing import Any

SCRIPTS_DIR = Path(__file__).resolve().parents[1]
if str(SCRIPTS_DIR) not in sys.path:
    sys.path.insert(0, str(SCRIPTS_DIR))

from lib import cli_style, interactive  # noqa: E402
from lib.env_config import EnvConfigError, load_suite_env  # noqa: E402
from lib.merchant_flow import (  # noqa: E402
    FlowError, FlowSession, Operation, add_common_options, secure_output, validate_output,
)

from lib.terminal_gateway import GatewayTerminalSession  # noqa: E402

TERMINAL_PATH = "/api/v1/merchant/outlets/{external_outlet_id}/terminal"
OPERATIONS = {
    "get": Operation("GET", TERMINAL_PATH, "merchant"),
    "provision": Operation(
        "POST", TERMINAL_PATH, "merchant", (200, 201),
        required=("channel",), save={"terminal_id": "data.terminal_id"},
        idempotent=True, sensitive_response=True,
    ),
    "rotate": Operation(
        "POST", TERMINAL_PATH + "/credentials/rotate", "merchant", (200, 201),
        save={"terminal_id": "data.terminal_id"}, idempotent=True, sensitive_response=True,
    ),
    "retire": Operation(
        "POST", TERMINAL_PATH + "/credentials/{credential_id}/retire", "merchant",
    ),
}

REQUEST_DELAY_SECONDS = 0.5


def optional_env(name: str, default: str = "") -> str:
    return os.environ.get(name, default).strip()


def required_env(name: str) -> str:
    value = os.environ.get(name, "")
    if not value or value != value.strip():
        raise SystemExit(f"{name} must be provided without surrounding whitespace")

    return value


def outlet_uuid() -> str:
    value = required_env("BNPL_EXTERNAL_OUTLET_ID")
    try:
        outlet = uuid.UUID(value)
    except ValueError:
        raise SystemExit("BNPL_EXTERNAL_OUTLET_ID must be a nonzero UUID") from None

    if outlet.int == 0:
        raise SystemExit("BNPL_EXTERNAL_OUTLET_ID must be a nonzero UUID")

    return str(outlet)


def required_channel() -> str:
    channel = required_env("BNPL_TERMINAL_CHANNEL")
    if channel not in {"online", "pos"}:
        raise SystemExit("BNPL_TERMINAL_CHANNEL must be exactly online or pos")

    return channel


def pause(seconds: float = REQUEST_DELAY_SECONDS) -> None:
    print(cli_style.muted(f"\nwaiting {seconds:g}s before next request..."))
    time.sleep(seconds)


def data_of(response: dict[str, Any]) -> Any:
    if "data" not in response:
        raise SystemExit("response missing data")

    return response["data"]


def partner_headers(terminal_id: str, api_key: str) -> dict[str, str]:
    return {
        "X-Terminal-Id": terminal_id,
        "X-API-Key": api_key,
    }


def probe_partner_auth(
    client: FlowSession,
    terminal_id: str,
    api_key: str,
    *,
    expect_unauthorized: bool,
) -> None:
    """Run the authenticated partner read route without creating a checkout."""
    # The current Partner GET accepts a BNPL checkout session UUID, not a
    # hosted customer token. An unused UUID must hit the not-found business path.
    path = f"/api/v1/partner/checkout-sessions/{uuid.uuid4()}"
    status, payload = client.request(
        "GET",
        path,
        headers=partner_headers(terminal_id, api_key),
        statuses=(401,) if expect_unauthorized else (404,), sensitive_response=True,
    )
    if expect_unauthorized:
        if status != 401:
            raise SystemExit(f"partner auth expected 401 with bad/retired key, got HTTP {status}")

        print(cli_style.ok("partner auth probe: rejected (401)"))
        return

    if status != 404 or payload.get("code") != "RESOURCE_NOT_FOUND":
        raise SystemExit(f"valid terminal key did not reach the BNPL checkout lookup (HTTP {status})")

    print(cli_style.ok("partner auth probe: authenticated; unused checkout UUID returned 404"))


def require_str(data: dict[str, Any], key: str) -> str:
    value = data.get(key)
    if not isinstance(value, str) or not value.strip():
        raise SystemExit(f"response data missing string field {key!r}")

    if key == "api_key" and re.fullmatch(r"bnpl_[A-Za-z0-9_-]+", value) is None:
        raise SystemExit("response contains an invalid API key format")

    if key == "terminal_id" and re.fullmatch(r"[1-9][0-9]*", value) is None:
        raise SystemExit("response contains an invalid terminal ID format")

    if key == "credential_id":
        try:
            identifier = uuid.UUID(value)
        except ValueError:
            raise SystemExit("response contains an invalid credential ID format") from None

        if identifier.int == 0:
            raise SystemExit("response contains an invalid credential ID format")

        return str(identifier)

    return value.strip()


def require_terminal_write(action: str, non_interactive: bool, confirmed: bool) -> None:
    if confirmed:
        return
    if non_interactive or not sys.stdin.isatty():
        raise SystemExit("Terminal mutations require explicit --confirm-write")
    if input(f"{action}? Type yes to continue: ").strip() != "yes":
        raise SystemExit("Terminal change cancelled")


def run_lifecycle(
    client: FlowSession, *, non_interactive: bool = False, confirmed: bool = False,
    outlet: str | None = None, channel: str | None = None,
) -> None:
    outlet = external_uuid(outlet, "External outlet ID") if outlet is not None else outlet_uuid()
    channel = required_channel() if channel is None else channel
    if channel not in {"online", "pos"}:
        raise FlowError("Terminal channel must be online or pos")
    terminal_path = f"/api/v1/merchant/outlets/{outlet}/terminal"
    try:
        grace_seconds = int(optional_env("BNPL_ROTATE_GRACE_SECONDS", "3600"))
    except ValueError:
        raise SystemExit("BNPL_ROTATE_GRACE_SECONDS must be a positive integer") from None

    if grace_seconds < 1:
        raise SystemExit("BNPL_ROTATE_GRACE_SECONDS must be >= 1 for the grace/retire path")

    stamp = uuid.uuid4().hex
    provision_idem = optional_env("BNPL_PROVISION_IDEMPOTENCY_KEY", f"smoke-provision-{stamp}")
    rotate_zero_idem = optional_env("BNPL_ROTATE_ZERO_IDEMPOTENCY_KEY", f"smoke-rotate-zero-{stamp}")
    rotate_grace_idem = optional_env("BNPL_ROTATE_GRACE_IDEMPOTENCY_KEY", f"smoke-rotate-grace-{stamp}")

    print(cli_style.step("1) GET authorized outlet terminal"))
    _, get_resp = client.request(
        "GET",
        terminal_path,
        actor="merchant", sensitive_response=True,
        statuses=(200,),
    )
    terminals = data_of(get_resp)
    if not isinstance(terminals, list):
        raise SystemExit("GET terminal expected data to be a list")

    terminal_id = ""
    api_key = ""
    previous_api_key = ""
    issuance_path = ""
    issuance_idem = ""
    issuance_body: dict[str, Any] | None = None

    pause()
    if len(terminals) == 0:
        print(cli_style.step("2) Provision the outlet terminal"))
        require_terminal_write("Provision a terminal and issue a key", non_interactive, confirmed)
        issuance_path = terminal_path
        issuance_idem = provision_idem
        issuance_body = {"channel": channel}
        issue_status, provision_resp = client.request(
            "POST",
            issuance_path,
            body=issuance_body,
            actor="merchant", sensitive_response=True,
            headers={"Idempotency-Key": issuance_idem},
            statuses=(200, 201),
        )
        provision_data = data_of(provision_resp)
        if not isinstance(provision_data, dict):
            raise SystemExit("provision response data must be an object")

        terminal_id = require_str(provision_data, "terminal_id")
        api_key = require_str(provision_data, "api_key")
        if provision_data.get("replayed") is True:
            print(cli_style.warn("provision returned replayed=true on first call"))
    else:
        first = terminals[0]
        if not isinstance(first, dict):
            raise SystemExit("GET terminal item must be an object")

        terminal_id = require_str(first, "terminal_id")
        print(
            cli_style.step(
                f"2) Terminal already exists ({terminal_id}); "
                "Rotate with grace_period_seconds=0 to obtain a known api_key"
            )
        )
        require_terminal_write("Rotate the existing terminal key immediately", non_interactive, confirmed)
        issuance_path = f"{terminal_path}/credentials/rotate"
        issuance_idem = rotate_zero_idem
        issuance_body = {"grace_period_seconds": 0}
        issue_status, rotate_resp = client.request(
            "POST",
            issuance_path,
            body=issuance_body,
            actor="merchant", sensitive_response=True,
            headers={"Idempotency-Key": issuance_idem},
            statuses=(200, 201),
        )
        rotate_data = data_of(rotate_resp)
        if not isinstance(rotate_data, dict):
            raise SystemExit("rotate response data must be an object")

        terminal_id = require_str(rotate_data, "terminal_id")
        api_key = require_str(rotate_data, "api_key")
        if rotate_data.get("retiring") is not None:
            raise SystemExit("grace=0 rotate must not return retiring")

    print(cli_style.ok(f"issued terminal_id={terminal_id} (HTTP {issue_status})"))

    pause()
    print(cli_style.step("3) Idempotent replay of issuance (same Idempotency-Key)"))
    _, replay_resp = client.request(
        "POST",
        issuance_path,
        body=issuance_body,
        actor="merchant", sensitive_response=True,
        headers={"Idempotency-Key": issuance_idem},
        statuses=(200, 201),
    )
    replay_data = data_of(replay_resp)
    if not isinstance(replay_data, dict):
        raise SystemExit("replay response data must be an object")

    if replay_data.get("replayed") is not True:
        raise SystemExit("expected replayed=true on idempotent issuance replay")

    if require_str(replay_data, "api_key") != api_key:
        raise SystemExit("replayed api_key does not match original issuance")

    if require_str(replay_data, "terminal_id") != terminal_id:
        raise SystemExit("replayed terminal_id does not match")

    print(cli_style.ok("idempotent replay OK"))

    pause()
    print(cli_style.step("4) Partner authenticate with wrong key → expect 401"))
    probe_partner_auth(
        client,
        terminal_id,
        "bnpl_definitely_wrong_key_for_smoke",
        expect_unauthorized=True,
    )

    pause()
    print(cli_style.step(f"5) Rotate with grace_period_seconds={grace_seconds}"))
    require_terminal_write("Rotate the current key with a grace period", non_interactive, confirmed)
    previous_api_key = api_key
    grace_status, grace_resp = client.request(
        "POST",
        f"{terminal_path}/credentials/rotate",
        body={"grace_period_seconds": grace_seconds},
        actor="merchant", sensitive_response=True,
        headers={"Idempotency-Key": rotate_grace_idem},
        statuses=(200, 201),
    )
    grace_data = data_of(grace_resp)
    if not isinstance(grace_data, dict):
        raise SystemExit("grace rotate response data must be an object")

    api_key = require_str(grace_data, "api_key")
    retiring = grace_data.get("retiring")
    if not isinstance(retiring, dict):
        raise SystemExit("grace rotate must return retiring object")

    retiring_credential_id = require_str(retiring, "credential_id")
    print(cli_style.ok(f"active key issued (HTTP {grace_status})"))

    pause()
    print(cli_style.step("6) GET after grace rotate — expect active + retiring"))
    _, get_after_rotate = client.request(
        "GET",
        terminal_path,
        actor="merchant", sensitive_response=True,
        statuses=(200,),
    )
    after_list = data_of(get_after_rotate)
    if not isinstance(after_list, list) or len(after_list) != 1:
        raise SystemExit("expected exactly one terminal after rotate")

    after = after_list[0]
    if not isinstance(after, dict):
        raise SystemExit("GET item must be an object")

    if after.get("retiring") is None:
        raise SystemExit("GET after grace rotate missing retiring")

    if require_str(after["retiring"], "credential_id") != retiring_credential_id:
        raise SystemExit("GET retiring.credential_id mismatch")

    pause()
    print(cli_style.step("6a) Partner auth with previous (retiring) key → accepted during grace"))
    probe_partner_auth(
        client,
        terminal_id,
        previous_api_key,
        expect_unauthorized=False,
    )

    pause()
    print(cli_style.step("6b) Partner auth with new active key → accepted"))
    probe_partner_auth(client, terminal_id, api_key, expect_unauthorized=False)

    pause()
    print(cli_style.step("7) Retire the retiring credential"))
    require_terminal_write("Retire the previous terminal key before its grace ends", non_interactive, confirmed)
    _, retire_resp = client.request(
        "POST",
        f"{terminal_path}/credentials/{retiring_credential_id}/retire",
        body={},
        actor="merchant", sensitive_response=True,
        statuses=(200,),
    )
    retire_data = data_of(retire_resp)
    if not isinstance(retire_data, dict):
        raise SystemExit("retire response data must be an object")

    if require_str(retire_data, "credential_id") != retiring_credential_id:
        raise SystemExit("retire credential_id mismatch")

    if not retire_data.get("retired_at"):
        raise SystemExit("retire response missing retired_at")

    pause()
    print(cli_style.step("8a) Partner auth with retired key → expect 401"))
    probe_partner_auth(
        client,
        terminal_id,
        previous_api_key,
        expect_unauthorized=True,
    )

    pause()
    print(cli_style.step("8b) Partner auth with active key → still accepted"))
    probe_partner_auth(client, terminal_id, api_key, expect_unauthorized=False)

    pause()
    print(cli_style.step("9) GET after retire — retiring must be gone"))
    _, get_final = client.request(
        "GET",
        terminal_path,
        actor="merchant", sensitive_response=True,
        statuses=(200,),
    )
    final_list = data_of(get_final)
    if not isinstance(final_list, list) or len(final_list) != 1:
        raise SystemExit("expected exactly one terminal after retire")

    final = final_list[0]
    if not isinstance(final, dict):
        raise SystemExit("GET final item must be an object")

    if final.get("retiring") is not None:
        raise SystemExit("GET after retire still has retiring")

    if final.get("active_credential") is None:
        raise SystemExit("GET after retire missing active_credential")

    print(cli_style.ok("merchant terminal lifecycle smoke OK"))


def external_uuid(value: Any, label: str) -> str:
    try:
        identifier = uuid.UUID(value) if isinstance(value, str) else uuid.UUID(int=0)
    except ValueError:
        raise FlowError(f"{label} must be a nonzero UUID") from None
    if not identifier.int:
        raise FlowError(f"{label} must be a nonzero UUID")
    return str(identifier)


def terminal_session(args: argparse.Namespace, *, verbose: bool) -> FlowSession:
    if getattr(args, "gateway_url", None):
        return GatewayTerminalSession(
            args.gateway_url, ca_cert=args.gateway_ca_cert,
            non_interactive=args.non_interactive, confirm_write=args.confirm_write,
            state_file=args.state_file, verbose=verbose, timeout=args.timeout,
        )
    return FlowSession(
        args.base_url, non_interactive=args.non_interactive, confirm_write=args.confirm_write,
        state_file=args.state_file, verbose=verbose, timeout=args.timeout,
    )


def issue_terminal(args: argparse.Namespace) -> None:
    """Issue a single server-generated credential and show it after Partner auth."""
    if args.state_file or args.credential_output:
        raise FlowError("issue prints the verified key to the terminal only; no state or credential file")
    merchant_value = args.external_merchant_id
    outlet_value = args.external_outlet_id
    if not args.non_interactive and sys.stdin.isatty():
        merchant_value = merchant_value or input("External merchant UUID: ").strip()
        outlet_value = outlet_value or input("External outlet UUID: ").strip()
    merchant = external_uuid(merchant_value, "External merchant ID")
    outlet = external_uuid(outlet_value, "External outlet ID")
    channel = "online" if args.channel is None else args.channel
    if channel not in {"online", "pos"}:
        raise FlowError("Terminal channel must be online or pos")
    if args.grace_seconds is not None and args.grace_seconds < 0:
        raise FlowError("Grace must be nonnegative")
    if args.idempotency_key is not None and not re.fullmatch(r"[A-Za-z0-9._:-]{1,128}", args.idempotency_key):
        raise FlowError("Invalid idempotency key")
    session = terminal_session(args, verbose=False)
    path = TERMINAL_PATH.format(external_outlet_id=outlet)

    def checked_data(payload: dict[str, Any]) -> dict[str, Any]:
        data = payload.get("data")
        if not isinstance(data, dict):
            raise FlowError("Expected a Merchant response object")
        if external_uuid(data.get("external_merchant_id"), "Merchant in response") != merchant:
            raise FlowError("Authorized workspace or response does not match the requested merchant")
        return data

    try:
        _, profile_payload = session.request("GET", "/api/v1/merchant", actor="merchant", sensitive_response=True)
    except FlowError as exc:
        raise FlowError(f"Merchant profile lookup failed: {exc}") from None
    if checked_data(profile_payload).get("status") != "active":
        raise FlowError("The BNPL Merchant profile is not active")

    try:
        _, payload = session.request("GET", path, actor="merchant", sensitive_response=True)
    except FlowError as exc:
        raise FlowError(f"Terminal lookup failed: {exc}") from None
    terminals = payload.get("data")
    if not isinstance(terminals, list) or len(terminals) > 1:
        raise FlowError("Expected an empty or single-item terminal list")

    terminal_id = None
    if terminals:
        current = checked_data({"data": terminals[0]})
        terminal_id = require_str(current, "terminal_id")
        if current.get("status") != "active":
            raise FlowError("The existing terminal is not active")
        operation = "rotate"
        request_path = path + "/credentials/rotate"
        body = {} if args.grace_seconds is None else {"grace_period_seconds": args.grace_seconds}
        grace = "server default grace" if args.grace_seconds is None else f"grace={args.grace_seconds}s"
        session.confirm(f"Rotate the key for terminal {terminal_id}, outlet {outlet} ({grace})?")
    else:
        operation = "provision"
        request_path = path
        body = {"channel": channel}
        session.confirm(f"Provision the {channel} terminal for outlet {outlet}?")

    replay_key = args.idempotency_key or str(uuid.uuid4())
    if args.idempotency_key is None:
        # Non-secret command identifier for exact replay if the response is lost.
        print(f"{operation} Idempotency-Key: {replay_key}", file=sys.stderr)
    try:
        _, issued = session.request(
            "POST", request_path, body=body, statuses=(200, 201),
            actor="merchant", sensitive_response=True,
            headers={"Idempotency-Key": replay_key},
        )
    except FlowError:
        hint = (
            "check the active BNPL outlet, approved channel, and live Merchant Reference provider"
            if operation == "provision" else "check terminal manage permission and any retiring key"
        )
        raise FlowError(
            f"{operation} failed: {hint}. For a lost response use the same explicit operation, "
            "body and Idempotency-Key; this command does not switch operations after a failed POST"
        ) from None

    credential = checked_data(issued)
    issued_terminal = require_str(credential, "terminal_id")
    if terminal_id is not None and terminal_id != issued_terminal:
        raise FlowError("Rotate response returned an unexpected terminal ID")
    key = require_str(credential, "api_key")

    # An authenticated lookup of an unused ID reaches BNPL and returns its
    # structured 404. A generic route miss or authentication error does not pass.
    _, probe = session.request(
        "GET", f"/api/v1/partner/checkout-sessions/{uuid.uuid4()}",
        headers=partner_headers(issued_terminal, key), statuses=(404,), sensitive_response=True,
    )
    if probe.get("code") != "RESOURCE_NOT_FOUND":
        raise FlowError("The issued key did not reach the authenticated Partner checkout lookup")
    print(f"Merchant ID: {merchant}\nOutlet ID:   {outlet}\nTerminal ID: {issued_terminal}\nAPI Key:     {key}")


def main(argv: list[str] | None = None) -> int:
    try:
        argv = load_suite_env(__file__, argv)
    except EnvConfigError as exc:
        print(str(exc), file=sys.stderr)
        return 1
    parser = argparse.ArgumentParser(description="Manage a terminal through an authenticated Gateway or an isolated local BNPL test instance")
    parser.add_argument("action", nargs="?", choices=("issue", *OPERATIONS, "lifecycle", "probe"))
    add_common_options(parser)
    parser.add_argument("--gateway-url", default=os.getenv("BNPL_TERMINAL_GATEWAY_URL"),
                        help="HTTPS Gateway origin; uses a real Merchant JWT, not test identity headers")
    parser.add_argument("--gateway-ca-cert", default=os.getenv("BNPL_TERMINAL_GATEWAY_CA_CERT"),
                        help="Optional private CA PEM for the Gateway; TLS verification remains mandatory")
    parser.add_argument("--external-merchant-id", default=os.getenv("BNPL_EXTERNAL_MERCHANT_ID"))
    parser.add_argument("--external-outlet-id", default=os.getenv("BNPL_EXTERNAL_OUTLET_ID"))
    parser.add_argument("--channel", choices=("online", "pos"), default=os.getenv("BNPL_TERMINAL_CHANNEL"))
    parser.add_argument("--credential-id", default=os.getenv("BNPL_TERMINAL_CREDENTIAL_ID"))
    parser.add_argument("--terminal-id", default=os.getenv("BNPL_TERMINAL_ID"))
    parser.add_argument("--grace-seconds", type=int)
    parser.add_argument("--idempotency-key")
    parser.add_argument("--credential-output", type=Path)
    args = parser.parse_args(argv)
    try:
        if not args.action:
            if args.non_interactive:
                raise FlowError("Choose a terminal action; see --help")
            args.action = interactive.select("Terminal action", [(item, item) for item in ("issue", *OPERATIONS, "lifecycle", "probe")])
        if args.action == "issue":
            issue_terminal(args)
            return 0
        if args.action == "lifecycle":
            if args.gateway_url:
                raise FlowError("The multi-rotation lifecycle scenario requires an isolated test instance; use issue for a single operation")
            session = FlowSession.from_args(args)
            run_lifecycle(
                session, non_interactive=session.non_interactive, confirmed=args.confirm_write,
                outlet=args.external_outlet_id, channel=args.channel,
            )
            session.summary()
            return 0
        session = (
            terminal_session(args, verbose=not args.quiet)
            if args.gateway_url else FlowSession.from_args(args)
        )
        if args.action == "probe":
            terminal_id = require_str({"terminal_id": args.terminal_id or session.state.get("terminal_id")}, "terminal_id")
            key = session.secret("BNPL_TERMINAL_API_KEY", "Terminal API key")
            _, payload = session.request(
                "GET", f"/api/v1/partner/checkout-sessions/{uuid.uuid4()}",
                headers=partner_headers(terminal_id, key), statuses=(404,), sensitive_response=True,
            )
            if payload.get("code") != "RESOURCE_NOT_FOUND":
                raise FlowError("A valid credential must reach the unknown checkout lookup")
        else:
            outlet = args.external_outlet_id or session.state.get("external_outlet_id")
            if not outlet and not args.non_interactive:
                outlet = input("External outlet UUID: ").strip()
            identifier = uuid.UUID(outlet or "")
            if not identifier.int:
                raise ValueError("nonzero outlet UUID required")
            params = {"external_outlet_id": str(identifier)}
            body = None
            if args.action == "provision":
                if not args.channel and not args.non_interactive:
                    args.channel = interactive.select("Approved terminal channel", [("online", "online"), ("pos", "pos")])
                if args.channel not in {"online", "pos"}:
                    raise FlowError("Provision requires --channel online or pos")
                body = {"channel": args.channel}
            if args.action == "rotate":
                if args.grace_seconds is not None and args.grace_seconds < 0:
                    raise FlowError("Grace must be nonnegative")
                body = {} if args.grace_seconds is None else {"grace_period_seconds": args.grace_seconds}
            if args.action == "retire":
                params["credential_id"] = require_str({"credential_id": args.credential_id}, "credential_id")
                body = {}
            if args.credential_output and args.action not in {"provision", "rotate"}:
                raise FlowError("Credential output is available only on provision or rotate")
            if args.credential_output:
                validate_output(args.credential_output)
            payload = session.perform(
                OPERATIONS[args.action], params=params, body=body, label=f"Terminal: {args.action}",
                replay_key=args.idempotency_key,
            )
            if args.credential_output:
                key = require_str(data_of(payload), "api_key")
                secure_output(args.credential_output, (key + "\n").encode())
                print("New terminal API key saved to the explicitly requested private output file.")
        session.summary()
    except (FlowError, OSError, ValueError, EOFError, KeyboardInterrupt, SystemExit) as exc:
        if isinstance(exc, (FlowError, SystemExit)):
            print(str(exc), file=sys.stderr)
        else:
            print("Invalid terminal input or private output failed.", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
