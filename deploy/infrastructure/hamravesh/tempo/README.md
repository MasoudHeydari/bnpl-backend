# dpay Tempo — development tracing (phase 1)

Own image: `registry.hamdocker.ir/parstis-technology/dpay-tempo:v0.1.2`.
Upstream pin: `docker.arvancloud.ir/grafana/tempo:3.1.0` (3.x monolithic configuration).
Back up the Tempo disk and drain existing 2.x WAL before upgrading; see the upstream migration guide. No BNPL rebuild or instrumentation is needed for this phase.

```text
Existing Edge Alloy(s) -- Loki push --> Central Alloy :3500 --> Loki :3100
Synthetic / future OTel clients -- OTLP --> Central Alloy :4317 / :4318
                                            |
                                            +-- OTLP/gRPC --> Tempo :4317
Grafana -- HTTP query --> Loki :3100 / Tempo :3200
```

## 1. Build and validate

From `deploy/infrastructure/hamravesh`:

```bash
make tempo-image
make alloy-image
make grafana-image

docker run --rm dpay-tempo:v0.1.2 -config.verify

docker run --rm \
  -e LOKI_PUSH_URL=http://loki:3100/loki/api/v1/push \
  -e TEMPO_OTLP_ENDPOINT=tempo:4317 \
  dpay-alloy:v0.1.2 validate /etc/alloy/config.alloy

make tempo-push-to-hamravesh
make alloy-push-to-hamravesh
make grafana-push-to-hamravesh
```

These targets do not rebuild or push the BNPL or Loki images. Build and push
are separate. The Alloy/Grafana tags are incremented to avoid overwriting the
previous images used for rollback. Check that these tags are unused in the
registry before pushing; if already used, choose fresh tags and update Compose.

## 2. Deploy Tempo in Darkoob

Create an app named `tempo` in `parstis-technology-dpay-dev`, using the
`tempo` service from `../compose.yaml` as the reference. Do not recreate or
replace the existing observability stack as a whole.

| Setting | Initial dev value |
| --- | --- |
| Image | `registry.hamdocker.ir/parstis-technology/dpay-tempo:v0.1.2` |
| Replicas | 1 |
| CPU / memory | 1 CPU / 2 GiB (initial sizing, tune under load) |
| Disk | 10 GiB, mounted at `/var/tempo` |
| Ports | 3200 HTTP query/ready, 4317 OTLP/gRPC; internal only |
| Retention | 168h (7 days; not a hard disk quota) |

Like Loki, the image uses Alpine and runs as the named, non-root account
`tempo:tempo` (fixed UID/GID 10001 for volume compatibility). Make sure the
attached disk is writable by that account using the platform volume permission
mechanism or a temporary authorized maintenance container with the same disk.
Do not run Tempo as root to work around permissions. The WAL and block paths are both
on this disk. Keep one replica; local storage is not HA and not a production
storage recommendation. No Kafka, object store or new collector is required.

From a host/container that can reach the namespace:

```bash
curl -fsS http://tempo.parstis-technology-dpay-dev.svc:3200/ready
```

## 3. Update the existing Central Alloy app

Keep the existing disk and Loki configuration. Update the image to
`dpay-alloy:v0.1.2` and keep `LOKI_PUSH_URL` unchanged. Add:

```text
TEMPO_OTLP_ENDPOINT=tempo.parstis-technology-dpay-dev.svc:4317
```

Expose internal ports `4317` (OTLP/gRPC) and `4318` (OTLP/HTTP) in addition
to the existing `3500` and `12345`. Initially allow at least 1 GiB RAM for
Alloy (the memory limiter observes the process, including log workloads).
Do not change BNPL Edge Alloy or its environment.

```bash
curl -fsS http://alloy.parstis-technology-dpay-dev.svc:12345/-/ready
curl -fsS http://loki.parstis-technology-dpay-dev.svc:3100/ready
```

Check that the existing BNPL logs still arrive in Grafana. Inspect Alloy's
component status if trace delivery fails. The trace queue is bounded and
in-memory; a prolonged outage or restart may lose traces. Readiness alone
is not proof of delivery.

## 4. Update the existing Grafana app

Before upgrading, open Connections > Data sources > Loki and copy the UID
from its URL (or inspect `GET /api/datasources/name/Loki` as an authorized
Grafana user). The previous provisioned Loki has no explicit UID; this patch
intentionally leaves it untouched to preserve dashboard references.

Update the Grafana image to `dpay-grafana:v0.1.2`, preserve the existing disk,
admin password and URL, and set `LOKI_DATASOURCE_UID` to the exact existing
UID in the Darkoob panel. This setting is needed for Tempo-to-Loki links,
not for trace search. For a fresh Grafana, read Loki's UID after provisioning
and set the variable, then restart. Do not rename or recreate Loki.

Tempo is provisioned with UID `tempo`, Loki stays the default. If a Tempo data
source already exists, check its UID/name before upgrading to avoid conflicts.

In Connections > Data sources > Tempo, test the connection. The query URL
must be `http://tempo.parstis-technology-dpay-dev.svc:3200`.

## 5. End-to-end smoke test (no BNPL code changes)

Run the included Python 3 standard-library probe from a machine/container
that can reach the two internal endpoints. It generates two synthetic spans
with one trace ID and an explicit parent-child relationship, sends OTLP/HTTP
JSON to Alloy, then polls Tempo's query API for both spans. The optional Loki
probe checks trace/log navigation later in Grafana. It contains no real data.

```bash
python3 tempo/smoke-test.py \
  --loki-push-url http://alloy.parstis-technology-dpay-dev.svc:3500/loki/api/v1/push
```

If running from outside the namespace, use private access / authorized port
forwarding to Alloy and Tempo and override `--alloy` and `--tempo`. Do not
publish ingestion or query endpoints to the internet for this test.

Alternative: use an OpenTelemetry `telemetrygen` binary inside the namespace
for a separate OTLP/gRPC transport check:

```bash
telemetrygen traces --otlp-insecure \
  --otlp-endpoint alloy.parstis-technology-dpay-dev.svc:4317 \
  --traces 1 --service tracing-smoke-grpc-transport
```

In Grafana Explore, select Tempo, choose Trace ID, and paste the probe's ID.
Check that both synthetic spans appear under one trace with the gRPC-named
span nested under the HTTP-named span. These are synthetic spans, not actual
HTTP/gRPC instrumentation. To search instead, select a recent time range and
use TraceQL:

```traceql
{ resource.service.name = "tracing-smoke-http" }
```

If the Loki probe was enabled, search Loki Explore for:

```logql
{service="tracing-smoke-http"} |= "tracing-smoke"
```

Expand the log line and follow `View Trace`; in Tempo follow the span's Logs
link back to Loki. These checks do not validate actual BNPL correlation; that
requires OTel-format trace IDs in application logs in phase 2.

## Acceptance criteria / rollback

- Tempo ready, both Alloy receivers configured, existing Loki logs unaffected.
- Probe returns PASS and Grafana renders both synthetic spans in one trace.
- Optional log probe navigates both ways using the existing Loki data source.
- If needed, revert Alloy and Grafana to `v0.1.0` and restore their prior app
  settings. Grafana provisioning does not automatically delete the new Tempo
  data source on rollback; remove it explicitly only if desired. Preserve
  all existing disks. Stop Tempo after removing trace exporters, and keep its
  disk unless intentionally deleting trace data.

Dev-only private, unauthenticated transport. Do not collect secrets or real
customer/payment payloads. Service graph metrics, sampling in applications,
HTTP/gRPC instrumentation, Kafka, outbox and Saga tracing are separate phases.

References: [Tempo 2.10 release notes](https://grafana.com/docs/tempo/latest/release-notes/version-2/v2-10/),
[Alloy OTLP receiver](https://grafana.com/docs/alloy/latest/reference/components/otelcol/otelcol.receiver.otlp/),
[Grafana Tempo provisioning](https://grafana.com/docs/grafana/latest/datasources/tempo/configure-tempo-data-source/provision/).
