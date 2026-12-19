#!/usr/bin/env python3
"""Send a synthetic two-service OTLP trace and verify it via Tempo's query API."""

import argparse
import json
import secrets
import time
import urllib.error
import urllib.request


def post_json(url, payload):
    request = urllib.request.Request(
        url, data=json.dumps(payload).encode(),
        headers={"Content-Type": "application/json"}, method="POST",
    )
    with urllib.request.urlopen(request, timeout=10) as response:
        return response.read()


def resource_spans(service, span):
    return {
        "resource": {"attributes": [
            {"key": "service.name", "value": {"stringValue": service}},
            {"key": "deployment.environment.name", "value": {"stringValue": "development"}},
        ]},
        "scopeSpans": [{"scope": {"name": "dpay-tracing-smoke"}, "spans": [span]}],
    }


def span_names(value):
    # Tempo versions may wrap the OTLP response in different envelopes.
    if isinstance(value, dict):
        if "spanId" in value and "name" in value:
            yield value["name"]
        for child in value.values():
            yield from span_names(child)
    elif isinstance(value, list):
        for child in value:
            yield from span_names(child)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--alloy", default="http://alloy.parstis-technology-dpay-dev.svc:4318")
    parser.add_argument("--tempo", default="http://tempo.parstis-technology-dpay-dev.svc:3200")
    parser.add_argument("--loki-push-url", help="Optional Central Alloy Loki push URL for log correlation")
    parser.add_argument("--timeout", type=int, default=90, help="Seconds to wait for both spans")
    args = parser.parse_args()
    trace_id = secrets.token_hex(16)
    parent_id = secrets.token_hex(8)
    child_id = secrets.token_hex(8)
    start = time.time_ns() - 250_000_000
    root = {
        "traceId": trace_id, "spanId": parent_id, "name": "smoke.http.server",
        "kind": 2, "startTimeUnixNano": str(start),
        "endTimeUnixNano": str(start + 200_000_000), "status": {"code": 1},
    }
    child = {
        "traceId": trace_id, "spanId": child_id, "parentSpanId": parent_id,
        "name": "smoke.grpc.server", "kind": 2,
        "startTimeUnixNano": str(start + 25_000_000),
        "endTimeUnixNano": str(start + 150_000_000), "status": {"code": 1},
    }
    payload = {"resourceSpans": [
        resource_spans("tracing-smoke-http", root),
        resource_spans("tracing-smoke-grpc", child),
    ]}
    print(f"Trace ID: {trace_id}", flush=True)
    result = post_json(args.alloy.rstrip("/") + "/v1/traces", payload)
    if result and json.loads(result).get("partialSuccess", {}).get("rejectedSpans", 0) not in (0, "0"):
        raise SystemExit(f"OTLP rejected spans: {result!r}")
    if args.loki_push_url:
        line = json.dumps({"level": "info", "msg": "tracing-smoke", "trace_id": trace_id, "span_id": parent_id})
        post_json(args.loki_push_url, {"streams": [{
            "stream": {"service": "tracing-smoke-http", "application_env": "development"},
            "values": [[str(time.time_ns()), line]],
        }]})
    print("OTLP accepted; polling Tempo for both spans...", flush=True)
    deadline = time.monotonic() + args.timeout
    expected = {root["name"], child["name"]}
    url = args.tempo.rstrip("/") + "/api/traces/" + trace_id
    while time.monotonic() < deadline:
        try:
            request = urllib.request.Request(url, headers={"Accept": "application/json"})
            with urllib.request.urlopen(request, timeout=10) as response:
                names = set(span_names(json.load(response)))
            if expected <= names:
                print("PASS: both synthetic spans found in Tempo.")
                print(f"Grafana Explore -> Tempo -> Trace ID: {trace_id}")
                return
        except urllib.error.HTTPError as error:
            if error.code not in (404, 429, 502, 503, 504):
                raise
        except (urllib.error.URLError, TimeoutError):
            pass
        time.sleep(2)
    raise SystemExit(f"FAIL: both spans not found before timeout; Trace ID: {trace_id}")


if __name__ == "__main__":
    main()
