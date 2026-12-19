# Local Loki stack configs

Configs for the local Docker Compose Loki / Alloy / Tempo / Grafana stack.

| Path | Role |
|------|------|
| `config.yaml` | Loki single-binary config (filesystem TSDB, default 744h retention) |
| `../alloy/config.alloy` | Alloy host/Docker sources and shared processing pipeline for eight Parstis services |
| `../tempo/` | Tempo single-binary config and local tracing instructions |
| `../grafana/provisioning/` | Grafana Loki and Tempo datasources |
| `../grafana/secrets/` | Grafana admin password Docker secret (not committed) |
| `../alloy/logs/<service>/` | Default host log dirs mounted read-only into Alloy |
| `scripts/` | Optional verify helpers (`verify-loki.sh`, etc.) |

## Bring up

From the repository root:

```bash
make -C deploy local-images
make up
```

That starts the full local stack (DB, Kafka, Temporal, Envoy, Loki, Alloy,
Tempo, Grafana, …). The Makefile creates the Grafana password secret and empty log
dirs when they are missing.

- Grafana: http://127.0.0.1:3001 (user `admin`, password from the secret file)
- Loki: http://127.0.0.1:3100 (no auth; trusted network only)
- Tempo: http://127.0.0.1:3200 (see [local tracing](../tempo/README.md))

Point `BNPL_LOG_DIR` (and sibling `*_LOG_DIR` vars) at real host log directories when
the default `deploy/infrastructure/local/alloy/logs/*` folders are empty placeholders.

## Collector migration and verification

The local collector uses the same Alloy v1.22.0 pin as the Darkoob collectors,
but its configuration is intentionally separate: local files and Docker logs
are read directly, while Darkoob uses per-app edge collectors and HTTP push.
The eight `*_LOG_DIR` and `*_LOG_SOURCE` settings remain compatible with
the service `.env` file. Use `host` (default) or `docker` for each service; Docker
containers must also carry `logging.parstis.enabled=true` and have an allowed
Compose service name. The local collector runs as root only to access the host
files and Docker socket. The socket is privileged even when mounted read-only;
use this configuration only on a trusted development machine.

From the repository root, replace the old collector with:

```bash
make -C deploy local-recreate SERVICE=alloy
curl -fsS http://127.0.0.1:3101/-/ready
bash deploy/infrastructure/local/loki/scripts/validate.sh
python3 deploy/infrastructure/local/loki/scripts/verify-loki.py
```

Use the actual `COMPOSE_PUBLISH_HOST`, `ALLOY_PORT`, `LOKI_PORT` and
`GRAFANA_PORT` from `deploy/.env` and the corresponding service `.env` when necessary. Before restarting an existing
Grafana, set `LOKI_DATASOURCE_UID` to its current Loki datasource UID.
The new
`bnpl_alloy_data` volume has independent read offsets. Existing files or
container history may be re-read during the first startup; keep the old
positions volume for rollback if needed. No Loki/Grafana data volume is deleted.
The verifier checks the host-file pipeline; verify Docker-selected services
separately. The trace pipeline is independent of log collection. See
[local tracing](../tempo/README.md) for the OTLP smoke test and datasource setup.
