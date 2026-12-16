#!/usr/bin/env python3
"""Project only allowlisted Envoy stdout/stderr metadata into local JSONL files.

Supervisor retains its ordinary stdout/stderr forwarding. This listener's
stdout is reserved for its event protocol, never for captured child output.
"""

from __future__ import annotations

import json
import os
from pathlib import Path
import re
import stat
import sys
import time
from typing import BinaryIO, Callable

LOG_DIR = Path("/var/log/services/envoy")
MAX_LINE = 16_384
MAX_EVENT = 65_536
MAX_HEADER = 1_024

# Keep synchronized with config/common/lua/safe-route-labels.lua and the
# three special redaction labels in request-and-logging.hamravesh.lua.
EXACT_PATHS = frozenset({
    "/healthz", "/healthz/live", "/healthz/ready", "/swagger/auth-api.yaml",
    "/identity/swagger/auth-api.yaml", "/identity/swagger", "/identity/openapi",
    "/.well-known/jwks.json", "/api/v1/admin/agreements/generate",
})
ROUTE_FAMILIES = frozenset({
    "/api/v1/admin/merchant/purchasechanneleligibilities",
    "/api/v1/admin/merchant/financingeligibilities", "/api/v1/admin/merchant/participations",
    "/api/v1/admin/signingauthorities", "/api/v1/admin/agreementtemplates",
    "/api/v1/admin/business/partners", "/api/v1/admin/agreements", "/api/v1/admin/policies",
    "/api/v1/admin/policy", "/api/v1/customer-credit", "/api/v1/repayment-batches",
    "/api/v1/payout-destinations", "/api/v1/installments", "/api/v1/contracts",
    "/api/v1/payments", "/api/v1/partner", "/api/v1/merchant", "/bnpl/swagger",
    "/merchant/swagger", "/geography/countries",
})
SPECIAL_PATHS = frozenset({
    "/[REDACTED]", "/payment/links/[REDACTED]", "/checkout-sessions/[REDACTED]",
})
PATHS = EXACT_PATHS | ROUTE_FAMILIES | SPECIAL_PATHS | {p + "/[REDACTED]" for p in ROUTE_FAMILIES}
CLUSTERS = frozenset({
    "bnpl_backend", "customer_service", "financial_service", "identity_oidc_pilot",
    "identity_service", "identity_jwks", "location_geography_http", "merchant_service",
})
METHODS = frozenset({"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "CONNECT", "TRACE"})
PROTOCOLS = frozenset({"HTTP/1.0", "HTTP/1.1", "HTTP/2", "HTTP/3"})
FLAGS = frozenset({
    "LH", "UH", "UT", "LR", "UR", "UF", "UC", "UO", "NR", "DI", "FI", "RL", "UAEX",
    "RLSE", "DC", "URX", "SI", "IH", "DPE", "UMSDR", "RFCF", "NFCF", "DT", "OM", "DF",
    "DO", "UCE", "NC", "UPE", "UIL", "UIM", "FC", "DR", "UDO",
})
LEVELS = frozenset({"trace", "debug", "info", "warning", "warn", "error", "err", "critical"})
COMPONENTS = frozenset({
    "admin", "assert", "aws", "backtrace", "cache", "client", "config", "connection",
    "conn_handler", "dns", "envoy_bug", "event", "file", "filter", "forward_proxy",
    "grpc", "health_checker", "http", "http2", "http3", "init", "jwt", "kafka",
    "main", "misc", "pool", "quic", "rbac", "redis", "rocketmq", "router",
    "runtime", "secret", "stats", "tap", "testing", "thrift", "tracing", "upstream", "wasm",
})
COUNTERS = (
    "duration_ms", "request_duration_ms", "request_tx_duration_ms", "response_duration_ms",
    "response_tx_duration_ms", "request_body_bytes", "response_body_bytes", "request_headers_bytes",
    "response_headers_bytes", "upstream_request_attempt_count", "upstream_service_time_ms",
    "connection_id", "stream_id",
)
TIMESTAMP_FORMAT = r"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]{1,9})?Z"
TIMESTAMP = re.compile(TIMESTAMP_FORMAT)
RUNTIME = re.compile(rf"^({TIMESTAMP_FORMAT}) \[([a-z]{{1,12}})\] \[([a-z0-9_]{{1,32}})\](?: |$)")
UUID = re.compile(r"[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}")
TRACE_ID = re.compile(r"[0-9a-f]{32}")
UNSIGNED = re.compile(r"0|[1-9][0-9]{0,18}")
OUTPUT_NAMES = {"access": "access.jsonl", "runtime": "runtime.jsonl"}


def _allowed(value: object, choices: frozenset[str] | set[str]) -> bool:
    return type(value) is str and value in choices


def _uint(value: object) -> int | None:
    if type(value) is str and UNSIGNED.fullmatch(value):
        value = int(value)
    return value if type(value) is int and 0 <= value <= (1 << 63) - 1 else None


def _unique_pairs(pairs: list[tuple[str, object]]) -> dict[str, object]:
    record: dict[str, object] = {}
    for key, value in pairs:
        if key in record:
            raise ValueError("duplicate key")
        record[key] = value
    return record


def project_access(line: str) -> dict[str, object] | None:
    try:
        record = json.loads(line, object_pairs_hook=_unique_pairs)
    except (ValueError, RecursionError):
        return None
    if not isinstance(record, dict):
        return None
    timestamp = record.get("timestamp")
    status = _uint(record.get("response_code"))
    method = record.get("method")
    if type(timestamp) is not str or not TIMESTAMP.fullmatch(timestamp):
        return None
    if status is None or (status != 0 and not 100 <= status <= 599):
        return None
    if not _allowed(method, METHODS) and method not in ("-", None):
        return None
    result: dict[str, object] = {"timestamp": timestamp, "response_code": status}
    if _allowed(method, METHODS):
        result["method"] = method
    for field, choices in (
        ("path", PATHS), ("protocol", PROTOCOLS), ("upstream_protocol", PROTOCOLS),
        ("scheme", {"http", "https"}), ("upstream_cluster", CLUSTERS),
        ("downstream_tls_version", {"TLSv1", "TLSv1.1", "TLSv1.2", "TLSv1.3"}),
    ):
        value = record.get(field)
        if _allowed(value, choices):
            result[field] = value
    for name in COUNTERS:
        value = _uint(record.get(name))
        if value is not None:
            result[name] = value
    for name in ("request_id", "correlation_id", "trace_id"):
        value = record.get(name)
        if type(value) is str and (UUID.fullmatch(value) or (name == "trace_id" and TRACE_ID.fullmatch(value))):
            result[name] = value
    flags = record.get("response_flags")
    if type(flags) is str and len(flags) <= 64:
        if flags == "-" or all(item in FLAGS for item in flags.split(",")):
            result["response_flags"] = flags
    return result


def project_runtime(line: str) -> dict[str, object] | None:
    match = RUNTIME.match(line)
    if not match:
        return None
    timestamp, level, component = match.groups()
    if level not in LEVELS:
        return None
    return {"timestamp": timestamp, "level": level, "component": component if component in COMPONENTS else "other"}


class LineBuffer:
    """Retain at most one bounded record per child stream."""

    def __init__(self) -> None:
        self.partial = bytearray()
        self.discard = False

    def reset(self, *, resynchronize: bool = False) -> None:
        self.partial.clear()
        self.discard = resynchronize

    def feed(self, chunk: bytes, callback: Callable[[bytes], None]) -> None:
        while chunk:
            part, sep, chunk = chunk.partition(b"\n")
            if not self.discard:
                if len(self.partial) + len(part) > MAX_LINE:
                    self.reset(resynchronize=True)
                else:
                    self.partial.extend(part)
            if sep:
                line = None if self.discard else bytes(self.partial)
                self.reset()
                if line is not None:
                    callback(line)


def append_jsonl(directory: Path, stream: str, record: dict[str, object]) -> None:
    path = directory / OUTPUT_NAMES[stream]
    data = (json.dumps(record, ensure_ascii=True, separators=(",", ":")) + "\n").encode("ascii")
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_APPEND | os.O_NOFOLLOW | os.O_NONBLOCK, 0o640)
    try:
        info = os.fstat(fd)
        if not stat.S_ISREG(info.st_mode):
            raise OSError("collector output must be a regular file")
        # Keep a hard cap even when periodic rotation cannot run.
        if info.st_size + len(data) > 64 * 1024 * 1024:
            raise OSError("collector output exceeded its disk budget")
        if os.write(fd, data) != len(data):
            raise OSError("incomplete collector record")
    finally:
        os.close(fd)


def _headers(value: bytes) -> dict[str, str]:
    return dict(word.split(":", 1) for word in value.decode("ascii").split())


class Collector:
    def __init__(self, sink: Callable[[str, dict[str, object]], None]) -> None:
        self.sink = sink
        self.buffers = {"access": LineBuffer(), "runtime": LineBuffer()}
        self.pid: str | None = None

    def reset(self, *, resynchronize: bool = False) -> None:
        for buffer in self.buffers.values():
            buffer.reset(resynchronize=resynchronize)

    def event(self, event: str, payload: bytes) -> None:
        metadata, separator, chunk = payload.partition(b"\n")
        if len(metadata) > MAX_HEADER:
            return
        try:
            headers = _headers(metadata)
        except (ValueError, UnicodeError):
            return
        if headers.get("processname") != "envoy":
            return
        if event == "PROCESS_STATE_STARTING":
            self.pid = None
            self.reset()
            return
        stream = {"PROCESS_LOG_STDOUT": "access", "PROCESS_LOG_STDERR": "runtime"}.get(event)
        pid = headers.get("pid", "")
        if stream is None or not separator or not UNSIGNED.fullmatch(pid) or pid == "0":
            return
        if self.pid != pid:
            self.reset()
            self.pid = pid
        self.buffers[stream].feed(chunk, lambda data: self.line(stream, data))

    def line(self, stream: str, line: bytes) -> None:
        try:
            text = line.decode("utf-8")
        except UnicodeError:
            return
        record = project_access(text) if stream == "access" else project_runtime(text)
        if record:
            self.sink(stream, record)


def read_exact(reader: BinaryIO, size: int) -> bytes | None:
    """Read a protocol payload or drain an oversized one with bounded memory."""
    if size <= MAX_EVENT:
        payload = reader.read(size)
        if len(payload) != size:
            raise EOFError
        return payload
    while size:
        block = reader.read(min(size, MAX_EVENT))
        if not block:
            raise EOFError
        size -= len(block)
    return None


def main() -> int:
    # Supervisor's documented length counts bytes, not Unicode characters.
    # Use its response helpers, but read incoming frames as bytes.
    from supervisor import childutils

    if os.environ.get("EDGE_LOGGING_AVAILABLE", "1") != "1":
        return 0

    collector = Collector(lambda stream, record: append_jsonl(LOG_DIR, stream, record))
    last_diagnostic = float("-inf")
    serial: int | None = None
    reader = sys.stdin.buffer
    while True:
        childutils.listener.ready()
        header = reader.readline(MAX_HEADER + 1)
        if not header:
            return 0
        try:
            if len(header) > MAX_HEADER or not header.endswith(b"\n"):
                raise ValueError
            headers = _headers(header)
            size = _uint(headers.get("len"))
            next_serial = _uint(headers.get("poolserial"))
            if size is None or next_serial is None:
                raise ValueError
            payload = read_exact(reader, size)
        except (EOFError, ValueError, UnicodeError):
            print("envoy log collector: invalid event framing", file=sys.stderr)
            return 1
        if (serial is not None and next_serial != serial + 1) or payload is None:
            collector.reset(resynchronize=True)
        serial = next_serial
        try:
            if payload is not None:
                collector.event(headers.get("eventname", ""), payload)
        except OSError:
            # Never include raw payloads, exception text or path-derived data.
            now = time.monotonic()
            if now - last_diagnostic >= 60:
                print("envoy log collector: unable to write projected log", file=sys.stderr)
                last_diagnostic = now
        childutils.listener.ok()


if __name__ == "__main__":
    raise SystemExit(main())
