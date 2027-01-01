#!/usr/bin/env python3
"""Exercise the baked Envoy Edge Alloy against disposable Central Alloy and Loki."""
from __future__ import annotations

import argparse
from collections import Counter
import json
import os
from pathlib import Path
import subprocess
import sys
import time
from urllib.parse import urlencode
from uuid import uuid4

HERE = Path(__file__).resolve().parent
LOG_ROOT = "/var/log/services/envoy"
LABELS = 'service="envoy",application_env="development"'
IDS = {"request_id", "trace_id", "correlation_id"}
KINDS = ("access", "runtime")


class CheckFailed(RuntimeError):
    """Report only a fixed safe diagnostic, never test service output."""


def docker(*args: str, required: bool = True) -> subprocess.CompletedProcess[str]:
    try:
        result = subprocess.run(
            ["docker", *args], capture_output=True, text=True, timeout=30, check=False,
        )
    except (OSError, subprocess.TimeoutExpired) as exc:
        raise CheckFailed("Docker could not execute a disposable smoke-test command.") from exc
    if required and result.returncode:
        raise CheckFailed(f"Docker {args[0]} failed for a disposable smoke-test resource.")
    return result


def require(condition: object, message: str) -> None:
    if not condition:
        raise CheckFailed(message)


def wait_until(label: str, operation, *, timeout: float = 65) -> object:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        result = operation()
        if result:
            return result
        time.sleep(0.5)
    raise CheckFailed(f"Timed out: {label}.")


def health_success(lines) -> Counter:
    found = Counter()
    for line in lines:
        try:
            record = json.loads(line)
        except ValueError:
            continue
        if (isinstance(record, dict) and record.get("method") == "GET"
                and record.get("path") == "/healthz" and str(record.get("response_code")) == "200"):
            # Compare the original line, including order, spacing and every field.
            found[line] += 1
    return found


def log_lines(raw: str) -> list[str]:
    # The LF delimiter is not part of a Loki entry. Preserve all other text.
    return raw.removesuffix("\n").split("\n") if raw else []


class Smoke:
    def __init__(self, args: argparse.Namespace) -> None:
        self.args = args
        self.prefix = "bnpl-gateway-alloy-" + uuid4().hex[:12]
        self.markers = {
            label: "synthetic-" + label + "-" + uuid4().hex
            for label in ("query", "cookie", "authorization", "proof", "proxy-proof")
        }
        self.containers: list[str] = []
        self.network_up = False
        self.volume_up = False
        self.start_ns = time.time_ns() - 2_000_000_000

    def name(self, key: str) -> str:
        return self.prefix + "-" + key

    def run(self, key: str, image: str, *options: str, command: tuple[str, ...] = ()) -> None:
        name = self.name(key)
        require(not image.startswith("-"), "An image name must not start with a dash.")
        self.containers.append(name)
        docker(
            "run", "--pull=never", "-d", "--name", name,
            "--network", self.prefix, "--network-alias", key,
            *options, image, *command,
        )

    def start(self) -> None:
        for image in (self.args.gateway, self.args.central, self.args.loki, self.args.probe):
            require(not image.startswith("-"), "An image name must not start with a dash.")
            if docker("image", "inspect", image, required=False).returncode:
                raise CheckFailed("A required local smoke-test image is missing. Build/cache it first; no pulls are performed.")
        docker("network", "create", "--internal", self.prefix)
        self.network_up = True
        self.run(
            "loki", self.args.loki, "--mount",
            f"type=bind,source={HERE / 'loki.yaml'},target=/etc/loki/smoke.yaml,readonly",
            command=("-config.file=/etc/loki/smoke.yaml",),
        )
        central_conf = (
            HERE.parents[2] / "deploy/infrastructure/hamravesh/alloy/config.alloy"
            if self.args.use_repository_central else HERE / "central.alloy"
        )
        self.run(
            "central", self.args.central, "--mount",
            f"type=bind,source={central_conf},target=/etc/alloy/smoke.alloy,readonly",
            "-e", "LOKI_PUSH_URL=http://loki:3100/loki/api/v1/push",
            "-e", "TEMPO_OTLP_ENDPOINT=unused-isolated-tempo:4317",
            command=("run", "--storage.path=/tmp/alloy-smoke", "/etc/alloy/smoke.alloy"),
        )
        self.run("probe", self.args.probe, command=("sleep", "600"))
        wait_until("isolated Loki readiness", lambda: self.fetch("http://loki:3100/ready").returncode == 0)
        docker("volume", "create", self.name("gateway-logs"))
        self.volume_up = True
        self.run(
            "gateway", self.args.gateway, "--stop-timeout", "45",
            "--mount", f"type=volume,source={self.name('gateway-logs')},target=/var/log/services",
            "-e", "ALLOY_PUSH_URL=http://central:3500/loki/api/v1/push",
            "-e", "APP_ENVIRONMENT=development",
            "-e", "IDENTITY_ACCESS_JWT_ISSUER=isolated-envoy-alloy-test",
            "-e", "IDENTITY_ACCESS_JWT_AUDIENCE=isolated-envoy-alloy-test",
            "-e", f"GATEWAY_TRUST_PROOF={self.markers['proof']}",
            "-e", f"PAYMENT_LINK_RESOLVE_PROXY_PROOF={self.markers['proxy-proof']}",
        )

    def fetch(self, url: str, *options: str) -> subprocess.CompletedProcess[str]:
        return docker(
            "exec", self.name("probe"), "wget", "-qO-", "-T", "4", *options, url,
            required=False,
        )

    def health(self, *, sensitive: bool) -> bool:
        # The URL is a fixed alias on the un-routed disposable network. TLS
        # certificate checking is disabled for this synthetic probe only.
        url = "https://gateway:443/healthz"
        options = ("--no-check-certificate",)
        if sensitive:
            url += "?" + urlencode({"diagnostic": self.markers["query"]})
            options += (
                "--header", "Authorization: Bearer " + self.markers["authorization"],
                "--header", "Cookie: session=" + self.markers["cookie"],
            )
        result = self.fetch(url, *options)
        try:
            return result.returncode == 0 and json.loads(result.stdout).get("status") == "UP"
        except (ValueError, AttributeError):
            return False

    def no_markers(self, raw: str, where: str) -> None:
        require(not any(marker in raw for marker in self.markers.values()),
                f"Synthetic sensitive input leaked in {where}.")

    def file(self, kind: str) -> list[str]:
        result = docker(
            "exec", self.name("gateway"), "cat", f"{LOG_ROOT}/{kind}.log", required=False,
        )
        self.no_markers(result.stdout, f"{kind} log file")
        return log_lines(result.stdout) if result.returncode == 0 else []

    def console(self, kind: str) -> list[str]:
        result = docker("logs", self.name("gateway"))
        raw = result.stdout if kind == "access" else result.stderr
        self.no_markers(raw, f"{kind} console")
        return log_lines(raw)

    def shipped(self, kind: str, request_id: str | None = None) -> Counter:
        selector = "{" + LABELS + f',log_type="{kind}"' + "}"
        if request_id is not None:
            # JSON quoting keeps the value opaque in LogQL. No JSON parsing
            # stage is added here: the match proves ingestion-time metadata.
            selector += " | request_id = " + json.dumps(request_id)
        query = urlencode({
            "query": selector,
            "start": self.start_ns, "end": time.time_ns() + 1_000_000_000,
            "limit": 4000, "direction": "forward",
        })
        result = self.fetch("http://loki:3100/loki/api/v1/query_range?" + query)
        if result.returncode:
            return Counter()
        self.no_markers(result.stdout, f"Loki {kind} query")
        try:
            payload = json.loads(result.stdout)
            require(payload["status"] == "success", "Loki query did not succeed.")
            streams = payload["data"]["result"]
            lines = [
                line for stream in streams
                for _, line, *_ in stream["values"]
            ]
        except (ValueError, TypeError, KeyError):
            raise CheckFailed("Unexpected response from the disposable Loki instance.") from None
        return Counter(lines)

    def indexed_labels(self, kind: str) -> list:
        selector = "{" + LABELS + f',log_type="{kind}"' + "}"
        query = urlencode({
            "match[]": selector, "start": self.start_ns, "end": time.time_ns() + 1_000_000_000,
        })
        result = self.fetch("http://loki:3100/loki/api/v1/series?" + query)
        if result.returncode:
            return []
        self.no_markers(result.stdout, f"Loki {kind} series")
        try:
            payload = json.loads(result.stdout)
            require(payload["status"] == "success", "Loki series lookup did not succeed.")
            return payload["data"]
        except (ValueError, KeyError, TypeError):
            raise CheckFailed("Unexpected series response from the disposable Loki instance.") from None

    def exercise(self) -> None:
        wait_until("Gateway TLS health", lambda: self.health(sensitive=False))
        require(self.health(sensitive=True), "Synthetic headers/query broke local Gateway health.")
        wait_until("two health access records", lambda: sum(health_success(self.file("access")).values()) >= 2,
                   timeout=15)
        access_before = health_success(self.file("access"))
        require(sum(access_before.values()) == 2, "Expected exactly two health access records.")
        for line in access_before:
            entry = json.loads(line)
            require(
                entry.get("scheme") == "https"
                and entry.get("route_name") == "gateway_health"
                and isinstance(entry.get("protocol"), str)
                and isinstance(entry.get("request_id"), str),
                "Existing gateway console JSON fields changed.",
            )
        runtime = Counter(wait_until("Envoy runtime file", lambda: self.file("runtime"), timeout=15))
        require(
            any("[info]" in line and len(line.split("] ", 2)) == 3 for line in runtime),
            "No complete native Envoy runtime message was captured.",
        )
        require(runtime <= Counter(self.console("runtime")), "Runtime file differs from the original console.")
        wait_until("both labeled streams in Loki",
                   lambda: access_before <= self.shipped("access") and runtime <= self.shipped("runtime"))
        for kind in KINDS:
            indexed = wait_until(f"indexed Loki {kind} series", lambda: self.indexed_labels(kind), timeout=15)
            require(all(not (IDS & series.keys()) for series in indexed),
                    "A high-cardinality request identifier was indexed as a Loki stream label.")
        metadata = {json.loads(line).get("request_id") for line in access_before}
        require(None not in metadata and len(metadata) == 2, "Safe unique request IDs were not retained.")
        for request_id in metadata:
            require(sum(self.shipped("access", request_id).values()) == 1,
                    "Request ID is not independently queryable as structured metadata.")
        require(health_success(self.console("access")) == access_before,
                "The full console access records differ from the file.")

        docker("stop", "--time", "4", self.name("central"))
        require(self.health(sensitive=True), "Gateway health failed with Central Alloy offline.")
        wait_until("access file during Central Alloy outage",
                   lambda: sum(health_success(self.file("access")).values()) >= 3, timeout=15)
        access_after = health_success(self.file("access"))
        require(sum(access_after.values()) == 3 and access_before <= access_after,
                "Gateway did not preserve the access log during the collector outage.")
        require(health_success(self.console("access")) == access_after,
                "Console lost, changed or duplicated an access line during the outage.")
        require(access_after != health_success(self.shipped("access").elements()),
                "The isolated receiver unexpectedly ingested the outage request before its restart.")

        docker("start", self.name("central"))
        wait_until("outage row delivery after Central Alloy restart",
                   lambda: access_after <= self.shipped("access"))
        time.sleep(3)
        final_access = health_success(self.shipped("access").elements())
        require(final_access == access_after, "Loki has duplicated, changed or lost an access line.")
        recorded_runtime = Counter(self.file("runtime"))
        wait_until("full native runtime stream", lambda: recorded_runtime <= self.shipped("runtime"))
        require(self.shipped("runtime") == recorded_runtime == Counter(self.file("runtime")),
                "Loki has duplicated, changed or lost a runtime line.")
        require(recorded_runtime <= Counter(self.console("runtime")),
                "Native runtime lines differ from the console.")

        # Stop the gateway cleanly, then make a new request on the same disk.
        # Old lines must not be sent again when Alloy reloads its file offset.
        docker("stop", "--time", "25", self.name("gateway"))
        result = docker("inspect", "--format", "{{.State.ExitCode}}", self.name("gateway"))
        require(result.stdout.strip() == "0", "Gateway did not shut down cleanly with raw capture active.")
        docker("start", self.name("gateway"))
        wait_until("Gateway TLS health after restart", lambda: self.health(sensitive=False))
        wait_until("new access line after persistent position reload",
                   lambda: sum(health_success(self.file("access")).values()) >= 4, timeout=15)
        access_restarted = health_success(self.file("access"))
        require(sum(access_restarted.values()) == 4 and access_after <= access_restarted,
                "The active file did not persist across Gateway restart.")
        wait_until("access delivered after Gateway restart", lambda: access_restarted <= self.shipped("access"))
        require(health_success(self.shipped("access").elements()) == access_restarted,
                "Persistent position reload lost or replayed an access line.")

    def cleanup(self) -> None:
        for container in reversed(self.containers):
            docker("rm", "-f", "-v", container, required=False)
        if self.volume_up:
            docker("volume", "rm", self.name("gateway-logs"), required=False)
        if self.network_up:
            docker("network", "rm", self.prefix, required=False)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--gateway", default=os.environ.get("BNPL_GATEWAY_ALLOY_IMAGE", "dpay-envoy:alloy-smoke"))
    parser.add_argument("--central", default=os.environ.get("BNPL_GATEWAY_TEST_CENTRAL_IMAGE",
                        "docker.arvancloud.ir/grafana/alloy:v1.22.0"))
    parser.add_argument("--loki", default=os.environ.get("BNPL_GATEWAY_TEST_LOKI_IMAGE",
                        "docker.arvancloud.ir/grafana/loki:3.7.11"))
    parser.add_argument("--probe", default=os.environ.get("BNPL_GATEWAY_TEST_PROBE_IMAGE",
                        "docker.arvancloud.ir/library/alpine:3.21"))
    parser.add_argument("--use-repository-central", action="store_true",
                        help="Mount the existing Central Alloy configuration read-only, with exclusively isolated sinks")
    smoke = Smoke(parser.parse_args())
    try:
        smoke.start()
        smoke.exercise()
        print("PASS: exact native console/file/Loki log text, both streams, outage/recovery and persistent positions without duplicate rows.")
        return 0
    except (CheckFailed, KeyboardInterrupt) as exc:
        print(f"FAIL: {exc}", file=sys.stderr)
        return 1
    finally:
        smoke.cleanup()


if __name__ == "__main__":
    raise SystemExit(main())
