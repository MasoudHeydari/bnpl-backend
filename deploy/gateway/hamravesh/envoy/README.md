# Envoy images for Hamravesh

Both images consume the generated `envoy.yaml`. Edit the [Gateway config sources](../../README.md), not the generated file. The Make build targets render the Hamravesh config first. An explicit Docker build takes the checked-in artifact. Place TLS files under gitignored `certs/`. Keep JWT issuer, audience and gateway trust proof in the Darkoob environment panel.

## Plain and Dev Alloy images

`make image`, `make tag` and `make push-to-hamravesh` still refer to the plain Envoy image. The default `docker build` target remains plain. Local and production do not use the Dev Alloy image.

The [Hamravesh Dev manifest](../compose.yaml) uses the explicit
`runtime-development-alloy` variant. From the repository root:

```bash
make -C deploy/gateway/hamravesh image-alloy
make -C deploy/gateway/hamravesh print-alloy-image
# Run only when publishing the verified image is authorized:
make -C deploy/gateway/hamravesh push-alloy-to-hamravesh
```

With the default `TAG=v0.1.2`, the build tags
`dpay-envoy:v0.1.2-development-alloy` locally and
`registry.hamdocker.ir/parstis-technology/dpay-envoy:v0.1.2-development-alloy`
for Hamravesh. `tag-alloy` retags without rebuilding; `push-alloy-to-hamravesh`
publishes the remote tag without rebuilding or deploying. If you override
`TAG` or `ALLOY_TAG`, use the same tag in the Dev app.

## Disk and delivery

Attach one persistent Darkoob disk named `dpay_gateway_logs` to the **Gateway
app only**, mounted at `/var/log/services`. Keep one replica with this disk;
do not share the disk with BNPL, Central Alloy or Loki. The volume holds:

- `envoy/access.jsonl`: an allowlisted JSON projection of the redacted access record. The original safe JSON remains on the console.
- `envoy/runtime.jsonl`: structured runtime severity and category. Raw runtime
  messages remain console-only; they are not shipped.
- `alloy-data/`: Edge Alloy state and file positions, not an archival queue.

Edge Alloy ships both streams to `ALLOY_PUSH_URL`, defaulting to
`http://alloy.parstis-technology-dpay-dev.svc:3500/loki/api/v1/push`. The Edge
does not send to Loki directly, expose a public management port, read Docker
logs through the socket or require a privileged container. Central Alloy
normalizes the records and forwards them to Loki. Keep the ingest endpoint on
the private Dev network; network reachability is **not** authentication.

The bootstrap and Supervisor parent use root for initial directory ownership
and access to Docker-owned stdout/stderr pipes. Envoy, Alloy, the collector and
logrotate run as the image's stock non-root `envoy` user. The Dev Compose
gives shutdown 45 seconds for listener drain, Supervisor child stops and Alloy
flush. Confirm the Darkoob app honors this grace period after import; Docker
Compose validation alone does not establish platform behavior. Keep the existing
Envoy admin health probe; Supervisor's presence does not prove Envoy or log
delivery is healthy.

## Grafana Explore

```logql
{service="envoy", application_env="development", log_type="access"}
```

```logql
{service="envoy", application_env="development", log_type="runtime", level="ERROR"}
```

```logql
{service="envoy", application_env="development", log_type="access"} | request_id="<request-id>"
```

```logql
{application_env="development"} | correlation_id="<correlation-id>"
```

Request, correlation and trace IDs, when present, are structured metadata in
Central's pipeline, not indexed labels. Restrict who can read shipped and console logs. Do not enable
logging of headers, credentials, full request paths/query strings or bodies to
troubleshoot ingestion.

For local verification with disposable images and data, see the
[Gateway Alloy smoke](../../../../scripts/test/gateway-alloy/README.md).

## Failure and rollback

Central/Edge outage is not a request-admission failure. A log mount that
cannot be prepared disables Edge delivery and leaves console logging on.
The local rotation threshold is 50 MiB, with up to five archives per stream;
the collector caps each active file at 64 MiB if rotation falls behind. Local
retention and bounded network retries do not
provide exactly-once or guaranteed delivery. Extended outages, disk pressure,
rotation and restarts can drop or duplicate records. Keep disk headroom for
active files, retained copies, transient rotation overhead and collector state.
Alert on free disk space, missing streams and collector errors; verify actual
delivery in Grafana rather than inferring it from an Alloy readiness probe.

For rollback, restore the previous known-good **plain** Envoy image in the Dev
Gateway app. Keep the Gateway disk for diagnostics and leave Central Alloy and
Loki running for other services. Do not remove or reinitialize their disks.
