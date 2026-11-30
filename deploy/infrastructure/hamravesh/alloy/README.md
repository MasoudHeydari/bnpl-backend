# dpay Central Grafana Alloy

Own image: `registry.hamdocker.ir/parstis-technology/dpay-alloy:v0.1.1`

Central Alloy receives Loki push from Edge collectors (BNPL Edge Alloy today;
other services later), normalizes JSON when possible, applies low-cardinality
labels + structured metadata, and forwards to Loki. It also receives OTLP
traces on a separate pipeline and exports them to Tempo. See the
[Tempo runbook](../tempo/README.md) for the tracing rollout and smoke test.

## Why Central Alloy

Hamravesh Darkoob disks are **per-app**. A central file collector cannot read
BNPL’s log files on another app’s disk. Edges push over HTTP instead.

Local development uses a separate Alloy config under `deploy/infrastructure/local/alloy/`.

## Architecture

```text
Edge Alloy(s) --Loki push--> Central Alloy :3500
                               │  loki.process (normalize)
                               ▼
                             Loki :3100
                               ▲
                            Grafana
```

## Build / push

```bash
cd deploy/infrastructure/hamravesh/alloy
make image
make push-to-hamravesh
# or: make -C deploy alloy-image && make -C deploy alloy-push-to-hamravesh
```

Pin: `docker.arvancloud.ir/grafana/alloy:v1.22.0` (same as Edge).

Config is baked at `/etc/alloy/config.alloy` (no host bind mounts).

## Environment

| Key | Default / example |
| --- | --- |
| `LOKI_PUSH_URL` | `http://loki.parstis-technology-dpay-dev.svc:3100/loki/api/v1/push` |
| `TEMPO_OTLP_ENDPOINT` | `tempo.parstis-technology-dpay-dev.svc:4317` (required; gRPC host:port) |

## Ports (internal only)

| Port | Use |
| --- | --- |
| `3500` | Loki push ingest (`loki.source.api`) |
| `12345` | Alloy ready / management HTTP |
| `4317` | OTLP/gRPC trace ingest |
| `4318` | OTLP/HTTP trace ingest (`/v1/traces`) |

Do not publish these to the public internet.

## Persistent disk

Compose volume `dpay_alloy_data` → `/var/lib/alloy/data` (positions / storage).

- Darkoob replica count **1** while the disk is attached.
- Official image user: `alloy` (UID 473). If a fresh disk is root-owned and
  Alloy cannot write, fix ownership once in the panel/terminal.

## Labels and structured metadata

Index labels (low cardinality):

- `service` (from edge, e.g. `bnpl-service`)
- `application_env`
- `level` (normalized upper-case when present)
- `namespace` = `parstis-technology-dpay-dev` (static)

Structured metadata (not stream labels):

- `trace_id`, `request_id`, `correlation_id`, `span_id`

Do **not** promote borrower/customer/contract/payment IDs to stream labels.

### LogQL examples

```logql
{service="bnpl-service"}
```

```logql
{service="bnpl-service", level="ERROR"}
```

```logql
{application_env="development"} | correlation_id="CORRELATION_ID"
```

## Retry / buffering

`loki.write` uses bounded retries (`max_backoff_retries=10`, backoff up to 5m).
WAL for `loki.write` is experimental in Alloy and is **not** enabled here
(would require `--stability.level=experimental`). Expect at-least-once with
possible loss under prolonged Loki outage or disk pressure — no exactly-once
guarantee.

The trace pipeline uses a 512 MiB process-memory limiter, bounded batches,
and a bounded in-memory exporter queue with retry. It does not persist
queued traces to disk; loss is possible during outages/restarts. Allow at
least 1 GiB RAM initially for Central Alloy, including the log workload.

## Deploy order (Darkoob)

For an existing log stack, use the [Tempo rollout](../tempo/README.md)
instead of rebuilding BNPL. The following steps also describe initial
log-stack deployment; deploy Tempo before this Alloy version.

1. Confirm Loki ready: `curl -i http://loki.parstis-technology-dpay-dev.svc:3100/ready`
2. `make alloy-image` / `make alloy-push-to-hamravesh`
3. Create/update Darkoob app `alloy` from `deploy/infrastructure/hamravesh/compose.yaml`
4. Attach disk at `/var/lib/alloy/data`, replica=1, set `LOKI_PUSH_URL` and `TEMPO_OTLP_ENDPOINT`
5. `curl -i http://alloy.parstis-technology-dpay-dev.svc:12345/-/ready`
6. Build/push BNPL Alloy image; update BNPL app image + env (`ALLOY_PUSH_URL`, `LOG_*`)
7. Verify Edge ready + Grafana Explore shows BNPL lines
8. Do **not** delete Loki or Grafana disks

## Smoke tests

```bash
curl -i http://loki.parstis-technology-dpay-dev.svc:3100/ready
curl -i http://alloy.parstis-technology-dpay-dev.svc:12345/-/ready

# Optional push probe (from any pod that can reach alloy):
curl -s -X POST \
  "http://alloy.parstis-technology-dpay-dev.svc:3500/loki/api/v1/push" \
  -H "Content-Type: application/json" \
  --data-raw '{"streams":[{"stream":{"service":"probe","application_env":"development"},"values":[["'$(date +%s)000000000'","{\"time\":\"'$(date -Iseconds)'\",\"level\":\"info\",\"msg\":\"alloy-probe\"}"]]}]}'
```

Ready ≠ end-to-end delivery; always confirm lines in Grafana.

## Validate config (same Alloy version)

```bash
# Run from this directory, after make image.
docker run --rm \
  -e LOKI_PUSH_URL=http://loki:3100/loki/api/v1/push \
  -e TEMPO_OTLP_ENDPOINT=tempo:4317 \
  dpay-alloy:v0.1.1 validate /etc/alloy/config.alloy
```

## Security

- Keep ports internal to the namespace.
- Private networking ≠ authentication; add Loki multi-tenant auth before
  exposing ingest beyond trusted edges.
- Retention stays with existing Loki config (744h) unless intentionally changed.

## Rollback

- Stop receiving by reverting BNPL to the non-Alloy image.
- Leave Central Alloy + Loki data intact; disable the Alloy app only after
  edges stop pushing.
