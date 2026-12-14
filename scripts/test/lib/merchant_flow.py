"""Shared, loopback-only transport and CLI for the manual BNPL flows."""

from __future__ import annotations

import argparse
from dataclasses import dataclass
import getpass
import hashlib
import http.client
import ipaddress
import json
import math
import os
from pathlib import Path
import re
import ssl
import socket
import stat
import string
import sys
import tempfile
import time
from typing import Any
from urllib.parse import quote, unquote, urlencode, urlsplit
import urllib.request
import uuid

from . import cli_style, interactive
from .api_client import APIClient


class FlowError(RuntimeError):
    """An actionable error safe to print without a traceback."""


@dataclass(frozen=True)
class Operation:
    method: str
    path: str
    actor: str | None
    statuses: tuple[int, ...] = (200,)
    required: tuple[str, ...] = ()
    save: dict[str, str] | None = None
    idempotent: bool = False
    sensitive_response: bool = False
    defaults: dict[str, Any] | None = None
    document: bool = False
    query: tuple[str, ...] = ()


_STATE_KEYS = frozenset({
    "external_merchant_id", "external_outlet_id", "merchant_profile_id",
    "participation_request_id", "agreement_id", "agreement_template_id",
    "agreement_template_version_id", "signing_authority_id",
    "financing_plan_id", "financing_plan_version_id", "financing_eligibility_id",
    "channel_eligibility_id", "commercial_terms_proposal_id", "terminal_id",
    "payment_link_id", "contract_id", "policy_definition_id", "policy_version_id",
    "policy_assignment_id", "external_subject_id", "external_customer_id", "credit_eligibility_id",
})
_SENSITIVE = re.compile(
    r"token|otp|secret|password|credential|cookie|apikey|authorization|nationalid|"
    r"mobilenumber|phone|documentkey|redirecturl|paymenturl|checkouturl|publicurl|"
    r"hostedurl|linkurl|presigned|signeremail|returnurl|checkoutlink|"
    r"signature|storagekey|callback|sessionkey|nationalcode|email|iban|cardnumber|"
    r"evidence|htmlbody|documentdata|checkoutsessionid|providersessionid|birthdate|firstname|lastname|legalname|address|notes",
    re.I,
)
_ALLOWED_HEADERS = {
    "authorization", "x-api-key", "x-terminal-id", "idempotency-key",
    "x-request-id", "x-correlation-id", "x-trace-id", "x-command-id",
    "x-checkout-key", "x-checkout-secret", "if-match", "x-development-control-token",
}
_OUTPUT_DIR = Path(__file__).resolve().parents[1] / ".local"
_REPO_DIR = Path(__file__).resolve().parents[3]
_WRITES = {"POST", "PUT", "PATCH", "DELETE"}


def local_origin(value: str) -> str:
    if not value or any(ord(ch) <= 32 or ord(ch) == 127 or ch == "\\" for ch in value):
        raise FlowError("provide a loopback API origin in --base-url or BNPL_BASE_URL")
    try:
        parts = urlsplit(value)
        host = parts.hostname
        pinned_tls = host == "api.bnpl.test" and parts.scheme == "https"
        address = ipaddress.ip_address("127.0.0.1" if host == "localhost" or pinned_tls else host or "")
        port = parts.port
    except ValueError:
        raise FlowError("API origin must be an HTTP(S) loopback address") from None
    if (
        parts.scheme not in {"http", "https"} or not address.is_loopback
        or parts.username is not None or parts.password is not None
        or parts.path not in {"", "/"} or parts.query or parts.fragment
        or "?" in value or "#" in value or port == 0
    ):
        raise FlowError("API origin must be an HTTP(S) loopback address, without a path or credentials")
    # Bind localhost explicitly to loopback; never rely on DNS or /etc/hosts.
    safe_host = "api.bnpl.test" if pinned_tls else (f"[{address}]" if address.version == 6 else str(address))
    return f"{parts.scheme}://{safe_host}" + (f":{port}" if port is not None else "")


class _BlockRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class _PinnedHTTPS(urllib.request.HTTPSHandler):
    """Keep TLS/Host as the local Envoy name without DNS or proxy resolution."""

    def __init__(self):
        self.tls = ssl.create_default_context()
        if os.environ.get("BNPL_CA_CERT"):
            try:
                self.tls.load_verify_locations(cafile=os.environ["BNPL_CA_CERT"])
            except (ValueError, OSError):
                raise FlowError("could not load the configured local TLS CA") from None
        super().__init__(context=self.tls)

    def https_open(self, req):
        def connection(host, **kwargs):
            conn = http.client.HTTPSConnection(host, **kwargs)
            if urlsplit(req.full_url).hostname == "api.bnpl.test":
                def loopback_socket(address, timeout=None, source_address=None):
                    return socket.create_connection(("127.0.0.1", address[1]), timeout, source_address)
                conn._create_connection = loopback_socket
            return conn

        return self.do_open(connection, req, context=self.tls)


def _safe_path(path: str, masking: bool = True) -> str:
    if (
        not path.startswith("/") or path.startswith("//")
        or "#" in path or any(ord(ch) <= 32 or ord(ch) == 127 or ch == "\\" for ch in path)
    ):
        raise FlowError("use an origin-relative API path")
    u = urlsplit(path)
    decoded = unquote(u.path)
    if any(ch in decoded for ch in ("\\", "\n", "\r", "\x00")) or any(
        segment in {".", ".."} for segment in decoded.split("/")
    ):
        raise FlowError("invalid API path")
    if not masking:
        return path
    # Hosted checkout and payment links expose opaque credentials as path segments.
    u_path = re.sub(r"(/checkout-sessions/)[^/]+", r"\1[REDACTED]", u.path)
    u_path = re.sub(r"(?<!/merchant)(/payment-links/)[^/]+", r"\1[REDACTED]", u_path)
    u_path = re.sub(r"(/payment/links/|/control/payments/)[^/]+", r"\1[REDACTED]", u_path)
    return u_path + ("?[REDACTED]" if u.query else "")


def _compact_key(key: str) -> str:
    return re.sub(r"[^a-z0-9]", "", key.lower())


def _scrub(value: Any, secrets: tuple[str, ...]) -> Any:
    if isinstance(value, dict):
        out = {}
        for k, v in value.items():
            clean_key = _scrub(k, secrets)
            key = _compact_key(k)
            if _SENSITIVE.search(key) or key in {"jwt", "code", "pin", "authorization", "url", "location"}:
                # Keep useful machine-readable business error codes and plan codes.
                if key == "code" and isinstance(v, str) and re.fullmatch(r"[A-Za-z][A-Za-z0-9_-]{2,80}", v):
                    out[clean_key] = _scrub(v, secrets)
                else:
                    out[clean_key] = "[REDACTED]"
            else:
                out[clean_key] = _scrub(v, secrets)
        return out
    if isinstance(value, list):
        return [_scrub(item, secrets) for item in value]
    if isinstance(value, str):
        for secret in secrets:
            if secret:
                value = value.replace(secret, "[REDACTED]").replace(quote(secret, safe=""), "[REDACTED]")
        value = re.sub(r"https?://[^\s<>\"']+", "[REDACTED URL]", value)
        value = re.sub(r"(?i)\bbearer\s+[^\s,;]+", "[REDACTED]", value)
        value = re.sub(r"\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\b", "[REDACTED]", value)
        value = re.sub(r"\b(?:cs|pl|mpl)_[A-Za-z0-9_-]{8,}\b", "[REDACTED]", value)
        return re.sub(r"[\x00-\x1f\x7f]", " ", value)
    return value


def _id_value(key: str, value: Any) -> str:
    if key == "terminal_id" and isinstance(value, (str, int)) and not isinstance(value, bool):
        if re.fullmatch(r"[0-9]{1,24}", str(value)):
            return str(value)
    try:
        if isinstance(value, str):
            return str(uuid.UUID(value))
    except ValueError:
        pass
    raise FlowError(f"the API did not return a valid non-sensitive identifier for {key}")


def _out_path(path: str | Path) -> Path:
    target = Path(path).expanduser().absolute()
    final = target.parent.resolve() / target.name
    if final.is_relative_to(_REPO_DIR) and not final.is_relative_to(_OUTPUT_DIR):
        raise FlowError("write flow artifacts outside the repo or in scripts/test/.local/")
    return final


def validate_output(path: str | Path) -> Path:
    target = _out_path(path)
    if target.exists() or target.is_symlink() or not target.parent.is_dir() or not os.access(target.parent, os.W_OK):
        raise FlowError("secure output needs a new file in an existing writable directory")
    return target


def secure_output(path: str | Path, data: bytes) -> None:
    target = validate_output(path)
    try:
        fd = os.open(target, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
    except OSError:
        raise FlowError("secure output needs a new file in an existing private directory") from None
    try:
        with os.fdopen(fd, "wb") as handle:
            handle.write(data)
    except OSError:
        target.unlink(missing_ok=True)
        raise FlowError("could not write secure output") from None


def _object(raw: bytes | str, label: str) -> dict[str, Any]:
    try:
        value = json.loads(raw)
    except (ValueError, UnicodeError):
        raise FlowError(f"{label} must be valid JSON") from None
    if not isinstance(value, dict):
        raise FlowError(f"{label} must be a JSON object")
    return value


def read_json_file(file: str | Path, label: str) -> dict[str, Any]:
    try:
        with Path(file).expanduser().open("rb") as handle:
            data = handle.read(2_000_001)
    except OSError:
        raise FlowError(f"could not read {label}") from None
    if len(data) > 2_000_000:
        raise FlowError(f"{label} is too large")
    return _object(data, label)


def _form_keys(path: str) -> tuple[str, ...]:
    return tuple(name for _, name, _, _ in string.Formatter().parse(path) if name)


def _nested(data: dict[str, Any], key: str) -> Any:
    value: Any = data
    for component in key.split("."):
        if not isinstance(value, dict) or component not in value:
            raise FlowError(f"API response did not contain {key}; inspect current API state before retrying")
        value = value[component]
    return value


class FlowSession:
    def __init__(
        self, base_url: str, *, non_interactive: bool = False, confirm_write: bool = False,
        state_file: str | Path | None = None, verbose: bool = True, timeout: float = 30,
    ) -> None:
        self.origin = local_origin(base_url)
        self.non_interactive = non_interactive or not sys.stdin.isatty()
        self.confirm_write = confirm_write
        self.verbose = verbose
        if not math.isfinite(timeout) or not 0 < timeout <= 120:
            raise FlowError("timeout must be greater than zero and at most 120 seconds")
        opener = urllib.request.build_opener(
            urllib.request.ProxyHandler({}), _BlockRedirect(),
            _PinnedHTTPS(),
        )
        self._client = APIClient(self.origin, None, verbose=False, opener=opener, timeout=timeout)
        self._state_path = _out_path(state_file) if state_file else None
        self._state: dict[str, str] = {}
        self._commands: dict[str, str] = {}
        self._completed: dict[str, dict[str, str]] = {}
        self._workflow: str | None = None
        self._stats = {"PASS": 0, "FAIL": 0, "WARN": 0, "SKIP": 0}
        self._secrets: set[str] = set()
        if self._state_path and (self._state_path.exists() or self._state_path.is_symlink()):
            info = self._state_path.lstat()
            if not stat.S_ISREG(info.st_mode) or info.st_uid != os.getuid() or info.st_mode & 0o077:
                raise FlowError("state file must be a regular private file owned by this user")
            saved = read_json_file(self._state_path, "state file")
            if saved.get("origin") != self.origin:
                raise FlowError("state file belongs to another API origin")
            entries = saved.get("ids", {})
            commands = saved.get("commands", {})
            if not isinstance(entries, dict) or not isinstance(commands, dict):
                raise FlowError("invalid state file")
            self._state = {k: _id_value(k, v) for k, v in entries.items() if k in _STATE_KEYS}
            for key, val in commands.items():
                if not re.fullmatch(r"[a-f0-9]{64}", key):
                    raise FlowError("invalid state command")
                self._commands[key] = _id_value("command_id", val)
            self._workflow = saved.get("workflow")
            self._completed = saved.get("completed", {})
            if self._workflow is not None and (
                not isinstance(self._workflow, str) or not re.fullmatch(r"[a-f0-9]{64}", self._workflow)
            ):
                raise FlowError("invalid workflow binding")
            if not isinstance(self._completed, dict) or len(self._completed) > 100:
                raise FlowError("invalid workflow checkpoints")
            for step, captured in self._completed.items():
                if not re.fullmatch(r"[a-z0-9_.-]{1,80}", step) or not isinstance(captured, dict):
                    raise FlowError("invalid workflow checkpoint")
                for key, value in captured.items():
                    if key not in _STATE_KEYS or _id_value(key, value) != value:
                        raise FlowError("invalid workflow checkpoint identifier")

    @classmethod
    def from_args(cls, args: argparse.Namespace) -> FlowSession:
        return cls(args.base_url, non_interactive=args.non_interactive, confirm_write=args.confirm_write,
                   state_file=args.state_file, verbose=not args.quiet, timeout=args.timeout)

    @property
    def state(self) -> dict[str, str]:
        return dict(self._state)

    def persist(self) -> None:
        if not self._state_path:
            return
        try:
            with tempfile.NamedTemporaryFile(mode="w", dir=self._state_path.parent, delete=False, encoding="utf-8") as handle:
                temp_path = Path(handle.name)
                json.dump({"origin": self.origin, "ids": self._state, "commands": self._commands,
                           "workflow": self._workflow, "completed": self._completed},
                          handle, indent=2, sort_keys=True)
                handle.write("\n")
                handle.flush()
                os.fsync(handle.fileno())
            os.replace(temp_path, self._state_path)
        except OSError:
            if "temp_path" in locals():
                temp_path.unlink(missing_ok=True)
            raise FlowError("could not save private flow state") from None

    def bind_workflow(self, fingerprint: str) -> None:
        if not self._state_path or not re.fullmatch(r"[a-f0-9]{64}", fingerprint):
            raise FlowError("onboarding requires a private state file")
        if self._workflow is None and (self._state or self._commands):
            raise FlowError("use a new state file for this onboarding run")
        if self._workflow and self._workflow != fingerprint:
            raise FlowError("workflow inputs changed; resume with the original config and state")
        self._workflow = fingerprint
        self.persist()

    def command_pending(self, command_id: str) -> bool:
        return command_id in self._commands.values()

    def checkpoint(self, step: str) -> dict[str, str] | None:
        existing = self._completed.get(step)
        return dict(existing) if existing is not None else None

    def record_checkpoint(self, step: str, ids: dict[str, str]) -> None:
        if not self._workflow or not re.fullmatch(r"[a-z0-9_.-]{1,80}", step):
            raise FlowError("workflow checkpoint has no valid binding")
        if any(key not in _STATE_KEYS for key in ids):
            raise FlowError("workflow checkpoints only allow non-sensitive IDs")
        self._completed[step] = {key: _id_value(key, value) for key, value in ids.items()}
        self.persist()

    def remember(self, key: str, value: Any) -> None:
        if key not in _STATE_KEYS:
            raise FlowError("only approved non-sensitive IDs can be stored")
        self._state[key] = _id_value(key, value)
        self.persist()

    def secret(self, env_name: str, label: str | None = None) -> str:
        value = os.environ.get(env_name, "").strip()
        if not value and not self.non_interactive:
            value = getpass.getpass(f"{label or env_name}: ").strip()
        if not value or any(ord(c) < 32 or ord(c) == 127 for c in value):
            raise FlowError(f"supply {env_name} securely before continuing")
        self._secrets.add(value)
        return value

    def confirm(self, label: str) -> None:
        if self.confirm_write:
            return
        if self.non_interactive:
            raise FlowError("mutating steps require explicit --confirm-write in non-interactive mode")
        accepted = interactive.select(label, [("No, stop", False), ("Yes, run this local mutation", True)])
        if not accepted:
            self._stats["SKIP"] += 1
            raise FlowError("mutation not confirmed; no request sent")

    def _send(
        self, method: str, path: str, *, actor: str | None, body: dict[str, Any] | None,
        statuses: tuple[int, ...], headers: dict[str, str] | None, sensitive_response: bool,
        document: bool = False,
    ) -> tuple[int, Any]:
        method = method.upper()
        if method not in _WRITES | {"GET"}:
            raise FlowError("unsupported HTTP verb")
        path = _safe_path(path, False)
        safe_path = _safe_path(path)
        # Mask known path credentials and values passed by earlier responses.
        safe_path = _scrub(safe_path, tuple(self._secrets))
        req_headers = {"Accept": "application/pdf" if document else "application/json",
                       "X-Correlation-Id": str(uuid.uuid4()), "X-Request-Id": str(uuid.uuid4())}
        for key, val in (headers or {}).items():
            if key.lower() not in _ALLOWED_HEADERS or not isinstance(val, str) or any(
                ord(ch) < 32 or ord(ch) == 127 for ch in val
            ):
                raise FlowError("unsupported or invalid request header")
            if _SENSITIVE.search(_compact_key(key)):
                self._secrets.add(val.removeprefix("Bearer "))
            req_headers[key] = val
        if actor:
            if any(k.lower() == "authorization" for k in req_headers):
                raise FlowError("choose a configured actor or an explicit credential, not both")
            actor_env = "BNPL_" + re.sub(r"[^A-Z0-9]+", "_", actor.upper()) + "_JWT"
            req_headers["Authorization"] = "Bearer " + self.secret(actor_env)
        payload = None
        if body is not None:
            req_headers["Content-Type"] = "application/json"
            payload = json.dumps(body, allow_nan=False).encode()
        idx = sum(self._stats.values()) + 1
        if self.verbose:
            print(cli_style.step(f"{idx}. {method} {safe_path}"))
            if body is not None:
                cli_style.print_json(_scrub(body, tuple(self._secrets)))
        req = urllib.request.Request(self.origin + path, data=payload, headers=req_headers, method=method)
        began = time.monotonic()
        try:
            status, content_type, raw = self._client.exchange(req, max_bytes=16_000_000 if document else 4_000_000)
        except (ValueError, OSError, http.client.HTTPException):
            self._stats["FAIL"] += 1
            print(cli_style.err(f"FAIL {method} {safe_path}: local request failed"))
            raise FlowError("no confirmed response; verify API state and reuse the original command on retry") from None
        elapsed = (time.monotonic() - began) * 1000
        passed = status in statuses and not 300 <= status < 400
        if not passed:
            self._stats["FAIL"] += 1
            print(cli_style.err(f"FAIL {method} {safe_path} -> HTTP {status} ({elapsed:.0f} ms)"))
            if raw and content_type == "application/json" and self.verbose and not sensitive_response:
                try:
                    cli_style.print_json(_scrub(_object(raw, "response"), tuple(self._secrets)))
                except FlowError:
                    pass
            raise FlowError(f"unexpected HTTP {status}; expected {', '.join(map(str, statuses))}")
        if document:
            if content_type != "application/pdf" or not raw.startswith(b"%PDF-"):
                self._stats["FAIL"] += 1
                raise FlowError("the document endpoint did not return a PDF")
            result = raw
        else:
            try:
                result = _object(raw, "response") if raw else {}
            except FlowError:
                self._stats["FAIL"] += 1
                raise
        self._stats["PASS"] += 1
        if self.verbose:
            print(cli_style.ok(f"PASS HTTP {status} ({elapsed:.0f} ms)"))
            if not sensitive_response and not document:
                cli_style.print_json(_scrub(result, tuple(self._secrets)))
        return status, result

    def request(self, method: str, path: str, *, actor: str | None = None,
                body: dict[str, Any] | None = None, statuses: tuple[int, ...] = (200,),
                headers: dict[str, str] | None = None, sensitive_response: bool = False
                ) -> tuple[int, dict[str, Any]]:
        return self._send(method, path, actor=actor, body=body, statuses=statuses, headers=headers,
                          sensitive_response=sensitive_response)

    def perform(
        self, operation: Operation, *, params: dict[str, Any] | None = None,
        body: dict[str, Any] | None = None, label: str = "Run operation",
        replay_key: str | None = None, output: str | Path | None = None,
        query: dict[str, str] | None = None,
    ) -> dict[str, Any]:
        inputs = self.state | (params or {})
        fields = _form_keys(operation.path)
        for field in fields:
            if not inputs.get(field):
                if self.non_interactive:
                    raise FlowError(f"missing --param {field}=VALUE or saved {field}")
                inputs[field] = input(f"{field}: ").strip()
            if not inputs[field]:
                raise FlowError(f"missing {field}")
        path = operation.path.format(**{k: quote(str(inputs[k]), safe="") for k in fields})
        if query:
            if operation.method != "GET" or any(key not in operation.query for key in query):
                raise FlowError("query parameter is not supported for this operation")
            path += ("&" if "?" in path else "?") + urlencode(query)
        values = dict(body or {})
        for key, fixed in (operation.defaults or {}).items():
            if key in values and values[key] != fixed:
                raise FlowError(f"{key} is fixed for this operation")
            values[key] = fixed
        needs_body_command = "command_id" in operation.required or "command_id" in values
        for key in operation.required:
            if key == "command_id":
                continue
            if key in values and values[key] is not None and values[key] != "":
                continue
            if key in self._state:
                values[key] = self._state[key]
            elif self.non_interactive:
                raise FlowError(f"body is missing required {key}")
            else:
                if _SENSITIVE.search(_compact_key(key)):
                    raise FlowError(f"supply {key} in a private --body-file or config")
                raw = input(f"{key} (JSON value or text): ").strip()
                if not raw:
                    raise FlowError(f"body is missing required {key}")
                try:
                    values[key] = json.loads(raw)
                except ValueError:
                    values[key] = raw
        if operation.document:
            if output is None:
                raise FlowError("provide an explicit new --output path for PDF")
            validate_output(output)
        headers: dict[str, str] = {}
        if operation.method.upper() in _WRITES:
            self.confirm(label)
            if operation.idempotent or needs_body_command:
                provided = values.pop("command_id", None)
                if replay_key and provided and _id_value("command_id", replay_key) != _id_value("command_id", provided):
                    raise FlowError("command_id must match the explicit --replay-key")
                replay_key = replay_key or provided
                basis = json.dumps([operation.actor, operation.method, path, values], sort_keys=True, separators=(",", ":"))
                fingerprint = hashlib.sha256(basis.encode()).hexdigest()
                old = self._commands.get(fingerprint)
                if replay_key:
                    key = _id_value("command_id", replay_key)
                    if old and key != old:
                        raise FlowError("another idempotency key is already stored for this command")
                elif old:
                    key = old
                elif not self._state_path:
                    raise FlowError("provide --state-file or a stable --replay-key before a replayable mutation")
                else:
                    key = str(uuid.uuid4())
                if key in self._commands.values() and old != key:
                    raise FlowError("this idempotency key already belongs to a different command")
                self._commands[fingerprint] = key
                self.persist()
                if operation.idempotent:
                    headers["Idempotency-Key"] = key
                if needs_body_command:
                    values["command_id"] = key
        _, result = self._send(operation.method, path, actor=operation.actor, body=values or body,
                               statuses=operation.statuses, headers=headers,
                               sensitive_response=operation.sensitive_response, document=operation.document)
        if operation.document:
            secure_output(output, result)
            return {"bytes": len(result), "sha256": hashlib.sha256(result).hexdigest()}
        for field, location in (operation.save or {}).items():
            self.remember(field, _nested(result, location))
        return result

    def summary(self) -> None:
        print(" | ".join(f"{key}: {count}" for key, count in self._stats.items()))
        if self._state:
            cli_style.print_json(self._state)


def add_common_options(parser: argparse.ArgumentParser) -> None:
    parser.add_argument("--base-url", default=os.environ.get("BNPL_BASE_URL", "http://127.0.0.1:8080"))
    parser.add_argument("--state-file", default=os.environ.get("BNPL_FLOW_STATE_FILE"))
    parser.add_argument("--non-interactive", action="store_true")
    parser.add_argument("--confirm-write", action="store_true")
    parser.add_argument("--timeout", type=float, default=30)
    parser.add_argument("--quiet", action="store_true")


def parse_params(items: list[str]) -> dict[str, str]:
    values = {}
    for item in items:
        name, sep, value = item.partition("=")
        if not sep or not re.fullmatch(r"[a-z][a-z0-9_]*", name) or not value or name in values:
            raise FlowError("--param expects one unique NAME=VALUE per argument")
        values[name] = value
    return values


def run_cli(title: str, operations: dict[str, Operation], argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=title)
    parser.add_argument("operation", nargs="?", choices=operations)
    add_common_options(parser)
    parser.add_argument("--param", action="append", default=[], metavar="NAME=VALUE")
    parser.add_argument("--query", action="append", default=[], metavar="NAME=VALUE", help="Allowed list filters")
    body_args = parser.add_mutually_exclusive_group()
    body_args.add_argument("--body", help="Inline JSON without secrets; use a private --body-file otherwise")
    body_args.add_argument("--body-file")
    parser.add_argument("--replay-key", help="Stable UUID for an exact retry when not using a state file")
    parser.add_argument("--output", help="New private output file for a PDF operation")
    args = parser.parse_args(argv)
    session = None
    try:
        session = FlowSession.from_args(args)
        name = args.operation
        if not name:
            if session.non_interactive:
                raise FlowError("choose an operation; see --help")
            name = interactive.select(title, [(name, name) for name in operations])
        body = read_json_file(args.body_file, "request body") if args.body_file else (
            _object(args.body, "request body") if args.body is not None else None
        )
        result = session.perform(operations[name], params=parse_params(args.param), body=body,
                                 label=f"{title}: {name}", replay_key=args.replay_key, output=args.output,
                                 query=parse_params(args.query))
        if operations[name].document:
            cli_style.print_json(result)
        return 0
    except (FlowError, EOFError, KeyboardInterrupt) as error:
        print(cli_style.err(str(error) or "stopped"), file=sys.stderr)
        return 1
    finally:
        if session is not None:
            session.summary()
