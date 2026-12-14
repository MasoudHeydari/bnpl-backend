#!/usr/bin/env python3
"""Exercise an isolated Merchant Workspace through its trusted local gateway.

Inputs are read only from the process environment. The caller supplies an
authorized Merchant JWT, an external outlet UUID and an explicit terminal
channel. The script never creates Identity or Workspace headers.
"""

from __future__ import annotations

import argparse
import ipaddress
import os
import re
import socket
import ssl
import sys
import time
import urllib.request
import uuid
from pathlib import Path
from typing import Any
from urllib.parse import urlsplit

SCRIPTS_DIR = Path(__file__).resolve().parents[1]
if str(SCRIPTS_DIR) not in sys.path:
    sys.path.insert(0, str(SCRIPTS_DIR))

from lib import cli_style, interactive  # noqa: E402
from lib.api_client import APIClient  # noqa: E402
from lib.merchant_flow import (  # noqa: E402
    FlowError, FlowSession, Operation, add_common_options, secure_output,
)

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
LOCAL_GATEWAY_NAMES = {"localhost", "api.bnpl.test"}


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


def verified_local_gateway_url() -> str:
    url = required_env("BNPL_API_BASE")
    try:
        origin = urlsplit(url)
        hostname = origin.hostname
        port = origin.port
    except ValueError:
        raise SystemExit("BNPL_API_BASE must be a valid local gateway origin") from None

    if (
        origin.scheme != "https"
        or not hostname
        or origin.username is not None
        or origin.password is not None
        or origin.path not in {"", "/"}
        or origin.query
        or origin.fragment
        or "?" in url
        or "#" in url
        or any(ord(char) < 33 for char in url)
    ):
        raise SystemExit("BNPL_API_BASE must be a verified HTTPS loopback gateway origin")

    if hostname in LOCAL_GATEWAY_NAMES:
        try:
            addresses = socket.getaddrinfo(hostname, port or 443, type=socket.SOCK_STREAM)
        except OSError:
            raise SystemExit("local gateway hostname must resolve to loopback") from None

        if addresses and all(ipaddress.ip_address(addr[4][0]).is_loopback for addr in addresses):
            return url

    else:
        try:
            if ipaddress.ip_address(hostname).is_loopback:
                return url
        except ValueError:
            pass

    raise SystemExit("BNPL_API_BASE must resolve only to loopback")


class RejectRedirects(urllib.request.HTTPRedirectHandler):
    """Do not forward bearer tokens or terminal keys to another URL."""

    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def build_gateway_client(base_url: str) -> APIClient:
    ca_file = optional_env("BNPL_CA_CERT")
    try:
        context = ssl.create_default_context(cafile=ca_file or None)
    except (OSError, ssl.SSLError):
        raise SystemExit("could not load the supplied gateway CA bundle") from None

    opener = urllib.request.build_opener(
        urllib.request.ProxyHandler({}),
        RejectRedirects(),
        urllib.request.HTTPSHandler(context=context),
    )
    return APIClient(base_url, context, verbose=False, opener=opener)


def pause(seconds: float = REQUEST_DELAY_SECONDS) -> None:
    print(cli_style.muted(f"\nwaiting {seconds:g}s before next request..."))
    time.sleep(seconds)


def data_of(response: dict[str, Any]) -> Any:
    if "data" not in response:
        raise SystemExit("response missing data")

    return response["data"]


def panel_headers() -> dict[str, str]:
    jwt = required_env("BNPL_MERCHANT_JWT")
    if re.fullmatch(r"[A-Za-z0-9_-]+(?:\.[A-Za-z0-9_-]+){2}", jwt) is None:
        raise SystemExit("BNPL_MERCHANT_JWT must be a compact signed token, without the Bearer prefix")

    return {"Authorization": f"Bearer {jwt}"}


def partner_headers(terminal_id: str, api_key: str) -> dict[str, str]:
    return {
        "X-Terminal-Id": terminal_id,
        "X-API-Key": api_key,
    }


def probe_partner_auth(
    client: APIClient,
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
        accept_any_status=True,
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


def run_lifecycle(*, non_interactive: bool = False, confirmed: bool = False) -> None:
    outlet = outlet_uuid()
    channel = required_channel()
    auth = panel_headers()
    base_url = verified_local_gateway_url()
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

    client = build_gateway_client(base_url)

    print(cli_style.step("1) GET authorized outlet terminal"))
    _, get_resp = client.request(
        "GET",
        terminal_path,
        headers=auth,
        expect_statuses={200},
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
            headers={**auth, "Idempotency-Key": issuance_idem},
            expect_statuses={200, 201},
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
            headers={**auth, "Idempotency-Key": issuance_idem},
            expect_statuses={200, 201},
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
        headers={**auth, "Idempotency-Key": issuance_idem},
        expect_statuses={200, 201},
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
        headers={**auth, "Idempotency-Key": rotate_grace_idem},
        expect_statuses={200, 201},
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
        headers=auth,
        expect_statuses={200},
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
        headers=auth,
        expect_statuses={200},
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
        headers=auth,
        expect_statuses={200},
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


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Manage a terminal through a verified local gateway")
    parser.add_argument("action", nargs="?", choices=(*OPERATIONS, "lifecycle", "probe"))
    add_common_options(parser)
    parser.add_argument("--external-outlet-id", default=os.getenv("BNPL_EXTERNAL_OUTLET_ID"))
    parser.add_argument("--channel", choices=("online", "pos"), default=os.getenv("BNPL_TERMINAL_CHANNEL"))
    parser.add_argument("--credential-id")
    parser.add_argument("--terminal-id")
    parser.add_argument("--grace-seconds", type=int)
    parser.add_argument("--idempotency-key")
    parser.add_argument("--credential-output", type=Path)
    args = parser.parse_args(argv)
    try:
        if not args.action:
            if args.non_interactive:
                raise FlowError("Choose a terminal action; see --help")
            args.action = interactive.select("Terminal action", [(item, item) for item in (*OPERATIONS, "lifecycle", "probe")])
        if args.action == "lifecycle":
            # Compatibility with the existing stricter local smoke runner.
            # Its environment variables still describe the authorized gateway.
            run_lifecycle(non_interactive=args.non_interactive, confirmed=args.confirm_write)
            return 0
        session = FlowSession.from_args(args)
        if args.action == "probe":
            terminal_id = require_str({"terminal_id": args.terminal_id}, "terminal_id")
            key = session.secret("BNPL_TERMINAL_API_KEY", "Terminal API key")
            _, payload = session.request(
                "GET", f"/api/v1/partner/checkout-sessions/{uuid.uuid4()}",
                headers=partner_headers(terminal_id, key), statuses=(404,),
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
            if args.credential_output and args.credential_output.exists():
                raise FlowError("Credential output must not already exist")
            payload = session.perform(
                OPERATIONS[args.action], params=params, body=body, label=f"Terminal: {args.action}",
                replay_key=args.idempotency_key,
            )
            if args.credential_output:
                key = require_str(data_of(payload), "api_key")
                secure_output(args.credential_output, (key + "\n").encode())
                print("New terminal API key saved to the explicitly requested private output file.")
        session.summary()
    except (FlowError, OSError, ValueError, EOFError, KeyboardInterrupt) as exc:
        if isinstance(exc, FlowError):
            print(str(exc), file=sys.stderr)
        else:
            print("Invalid terminal input or private output failed.", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
