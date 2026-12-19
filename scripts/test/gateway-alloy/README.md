# Gateway Edge Alloy smoke test

This script exercises the **baked** Envoy Development Alloy image. It starts an
ephemeral Docker-internal network with a fresh Central Alloy receiver, Loki
storage and a disposable probe container. It does not publish ports, pull
images, discover production addresses, or use the application's existing
containers, credentials or logs.

## Run

Build the Gateway `runtime-development-alloy` target and tag the local image
`dpay-envoy:alloy-smoke`, or supply the local built tag with `--gateway`.
Cache the Central Alloy, Loki and Alpine probe images first (see
[`.env.example`](.env.example) for names); the harness will not fetch them.
Requires Docker access and Python 3.10+ (standard library only).

```bash
./scripts/test/gateway-alloy/run_gateway_alloy_smoke.sh --gateway dpay-envoy:alloy-smoke
```

Override cached tags with `--central`, `--loki`, and `--probe`, or export
the matching variables from the example. No actual TLS, gateway or login
secret is supplied. The only request target is the container's own `/healthz`.
The probe accepts the image's test TLS certificate on that network only.

Expected: exit 0 and a PASS for both `service=envoy` streams
(`log_type=access` and `log_type=runtime`). A unique synthetic query value,
Authorization, cookie and proofs must stay absent because the existing
Envoy access logger does not emit them at the source. The smoke compares the
original access JSON lines and complete native runtime text across the
console, active files and Loki without reserializing the entries, so a dropped
field, removed whitespace or shortened runtime message fails the check.
Two request IDs must remain independently queryable as structured metadata,
not stream labels. The harness stops and restarts **only its own** Central
Alloy, verifies Envoy stayed healthy, then checks the outage row was delivered
once. It also restarts the Gateway with a dedicated disposable volume and
checks that the new access line arrives without replaying the old ones.
It removes the containers, volumes and network it created on exit.
No result from this test is evidence of deployed transport reachability.

The smoke run checks the visible Loki entries for duplicates. It does not claim
exactly-once delivery at the HTTP transport layer. Loki WAL is disabled only
in this disposable test, and no existing Loki instance is used.

Use `--use-repository-central` to exercise the existing Central configuration
read-only instead of the smaller test fixture. It still uses disposable Loki
and an intentionally unavailable Tempo alias on the un-routed network. The
test sends no traces.
