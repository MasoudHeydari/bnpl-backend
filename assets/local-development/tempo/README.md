# Local distributed tracing

Local development only. Alloy collects OTLP traces and forwards them to Tempo;
Grafana queries Tempo and Loki. No BNPL instrumentation is needed for the
synthetic smoke test. The existing log pipeline is independent of Tempo and
continues to deliver logs to Loki while Tempo is unavailable.

```text
Host application / smoke test -> Alloy (4317 gRPC / 4318 HTTP) -> Tempo (4317)
Host files / Docker logs      -> Alloy                       -> Loki  (3100)
Grafana                       -> Tempo (3200) / Loki (3100)
```

The Compose service builds the same Tempo 2.10.0 Dockerfile as Darkoob, with
its named non-root `tempo` user and entrypoint. Only the config is mounted
from this directory. The dedicated `tempo_data` volume keeps traces and WAL
across container recreation. Do not remove it unless you intend to delete
local trace history. `make up` builds the local Tempo image using Docker's
build cache; no registry push or Darkoob deployment is needed.

## Configuration and first start

Use the local observability section in `.env.example`. Merge new settings
into your existing `.env`; do not overwrite application credentials.
Defaults are also provided in Compose so existing `.env` files remain usable.

**Existing Grafana volume:** Before starting the updated Grafana, open the
current Loki datasource (Connections > Data sources > Loki) and copy its
UID from the datasource settings URL (`/connections/datasources/edit/<uid>`).
Set `LOKI_DATASOURCE_UID` to that exact value in `.env`. The default `loki`
is intended for fresh installations only. Changing the existing UID may
break dashboard references or provisioning. Tempo's UID is fixed to `tempo`.

| Setting | Default | Purpose |
|---------|---------|---------|
| `COMPOSE_PUBLISH_HOST` | existing `.env` value | Host interface for mapped ports |
| `ALLOY_PORT` | `3101` | Alloy management API |
| `ALLOY_OTLP_GRPC_PORT` | `4317` | OTLP/gRPC from host apps |
| `ALLOY_OTLP_HTTP_PORT` | `4318` | OTLP/HTTP from host apps |
| `TEMPO_PORT` | `3200` | Tempo HTTP API and readiness |
| `LOKI_PORT` | `3100` | Loki HTTP API |
| `GRAFANA_PORT` | `3001` | Grafana UI |
| `TEMPO_BLOCK_RETENTION` | `168h` | Local trace retention |
| `LOKI_RETENTION_PERIOD` | `744h` | Local log retention |
| `TEMPO_OTLP_ENDPOINT` | `tempo:4317` | Alloy's internal gRPC destination |
| `LOKI_PUSH_URL` | `http://loki:3100/loki/api/v1/push` | Alloy's internal log destination |
| `GRAFANA_TEMPO_URL` | `http://tempo:3200` | Grafana's internal trace query URL |
| `GRAFANA_LOKI_URL` | `http://loki:3100` | Grafana's internal log query URL |
| `ALLOY_LOG_LEVEL` | `info` | Collector's own log level |
| `ALLOY_TRACE_MEMORY_LIMIT` | `512MiB` | Trace processor hard memory limit |
| `ALLOY_TRACE_MEMORY_SPIKE_LIMIT` | `128MiB` | Memory spike allowance (less than limit) |
| `ALLOY_TRACE_BATCH_TIMEOUT` | `5s` | Maximum batch wait |
| `ALLOY_TRACE_RETRY_MAX_ELAPSED_TIME` | `2m` | Export retry budget |

Internal Docker ports are stable: changing a published port does not change
internal service endpoints. The receiver/exporter protocol, local storage
paths, queue bounds and image versions are deliberately fixed. No SDK
configuration is introduced yet. OTLP receivers and query APIs have no auth;
keep them on a trusted development interface (prefer `127.0.0.1` for local-only
access when compatible with the rest of your stack).

From the repository root:

```bash
make up
bash assets/local-development/loki/scripts/validate.sh
```

## Smoke test (no Go code changes)

Use the actual host/ports from `.env` in the following examples. The defaults
shown here assume the stack is published on loopback.

```bash
curl -fsS http://127.0.0.1:3101/-/ready
curl -fsS http://127.0.0.1:3200/ready

python3 deploy/infrastructure/hamravesh/tempo/smoke-test.py \
  --alloy http://127.0.0.1:4318 \
  --tempo http://127.0.0.1:3200
```

The existing shared smoke test sends two synthetic spans through Alloy over
OTLP/HTTP and polls Tempo for them. Copy the printed trace ID into Grafana
Explore > Tempo > Trace ID. The two spans must be displayed under one trace,
with `smoke.grpc.server` nested below `smoke.http.server`.

To also exercise the Grafana log links, repeat the smoke test with
`--loki-push-url http://127.0.0.1:3100/loki/api/v1/push`. This optional fixture
pushes a JSON log directly to Loki (not through the host/Docker collector).
In Grafana Explore > Loki, query `{service="tracing-smoke-http"} |= "tracing-smoke"`,
then use **View Trace** on the matching line. In Tempo, open the root span's
Logs link and confirm the same log is found. The standard log collector can
be checked separately with `python3 assets/local-development/loki/scripts/verify-loki.py`.

To query traces by service using TraceQL:

```traceql
{ resource.service.name = "tracing-smoke-http" }
```

The smoke test is synthetic; instrumenting actual HTTP/gRPC calls in BNPL is
intentionally deferred. No metrics or log OTLP pipelines are enabled here.
