# Local development infrastructure

The root `docker-compose.local.yml` is only an assembly of service-owned Compose
files. Docker Compose >= 2.20.3, GNU Make, Docker, and Python 3 are required.
BNPL is a host process; the eleven Compose services keep their original service
names, container names, network and named-volume keys.

## Migrate an existing checkout

Before applying the patch, stop the old Compose stack (`make down`); do not use
`down -v`. Back up PostgreSQL, Kafka, Loki, Grafana and Tempo data (and their
configuration) before upgrading images. In particular, drain the Tempo 2.x WAL
and back up its block store before moving to Tempo 3.x. Follow the upstream
[Tempo migration guide](https://grafana.com/docs/tempo/latest/set-up-for-tracing/setup-tempo/migrate-to-3/).
Check Grafana's existing Loki datasource UID and preserve it in the new Grafana
`.env` (the migration copies the old value if configured). Do not run `init-dev`
just because the deployment layout changed.

After applying the patch, from the repository root:

```sh
python3 deploy/infrastructure/local/migrate.py
make -C deploy local-prepare
```

The migration moves known runtime certs, log files and the Grafana secret from
the retired local-assets directory, transfers legacy `.env` settings to their
owners, and backs up the original `.env` as `.env.before-local-refactor` (private,
gitignored). It refuses conflicting destination files/settings. It does not
remove unknown files or Docker volumes. If custom files remain in the old
folder, move them manually, then rerun. Check custom absolute/relative paths,
shared endpoints, pgpass entries and the Envoy listener/upstream addresses.
The root app `.env` and the shared `deploy/.env` are loaded by root Make targets;
IDE/host launches outside Make must load both explicitly. Do not use the local
shared credentials for production. Shell environment variables can override
Compose interpolation; remove stale exported values when switching environments.

## Build and run separately

```sh
make -C deploy local-images             # build all local images explicitly (incl. Gotenberg)
make -C deploy local-config             # validates Compose; does not run it
make up                                # no build or pull
make -C deploy local-ps
make -C deploy local-logs SERVICE=kafka-init
make -C deploy local-logs SERVICE=alloy
make -C deploy/infrastructure/local/tempo image
make -C deploy local-recreate SERVICE=tempo
make down                              # no volume deletion
```

Fresh checkout: `make -C deploy local-prepare` creates missing service/shared
`.env` files, host log directories and a local Grafana password file. It never
replaces existing env or password files. Place Envoy listener TLS certificates
in `deploy/gateway/local/envoy/certs` and BNPL client materials in
`deploy/bnpl/local/certs` before running the respective service. Default host
IP is intentionally preserved from the previous example; set `COMPOSE_PUBLISH_HOST`
and host client endpoints in `deploy/.env` to match your workstation.

Each service owns its `Dockerfile`, `Makefile`, `compose.yaml`, `.env.example`,
README, and its baked configuration if needed. `make env`, `make print-image`
and `make image` initialize only its missing `.env`. Image tags and upstream
base refs are service-specific variables; `make image` pulls the pinned upstream
base and builds a local `dpay-*-local` tag. There are no `build:` entries in the
Compose model and `pull_policy: never` protects against accidental registry pulls.
For direct Compose access use:

```sh
docker compose --env-file deploy/.env -f docker-compose.local.yml ps -a
```

The `include` mechanism uses each service's directory for relative paths and
its `.env` for interpolation defaults. The project directory remains the repo
root, so existing Compose project/volume names are unchanged. If you previously
set `COMPOSE_PROJECT_NAME`, continue using the same value. Never remove volumes
as part of the refactor. `POSTGRES_PORT` is shared; if you change it, adjust
pgpass entries as well. `KAFKA_PORT` is the published external port; adjust
`KAFKA_BROKER_1` accordingly. `TEMPORAL_PORT` likewise maps the host port, so
adjust `TASK_TEMPORAL_ADDRESS` if required.

## Base image pins (reviewed 2026-11-30)

All public local defaults use `docker.arvancloud.ir`. Override `<SERVICE>_BASE_IMAGE`
in the service `.env` if the mirror has not synchronized a tag, then rebuild.
For Redpanda Console, the upstream alternative is
`docker.redpanda.com/redpandadata/console:v3.15.0`. Registry pull availability
and runtime compatibility require a real Docker build on the target machine.

| Service | Upstream pin |
|---|---|
| PostgreSQL | 18.7 (latest 18.x; preserve the existing volume) |
| Kafka / init | 4.4.0 |
| Redpanda Console | v3.15.0 |
| Temporal CLI dev server | 1.10.1 |
| Temporal UI | 2.58.1 |
| Envoy | v1.40.2 |
| Loki | 3.7.11 |
| Tempo | 3.1.0 |
| Alloy | v1.22.0 |
| Grafana | 13.3.2 |
| Alpine runtime | 3.24.4 |
| BNPL builder | Go 1.27.4 (go.mod minimum unchanged) |

PostgreSQL 19.0 is available but requires a planned major-version migration
(`pg_upgrade` or dump/restore), not reusing a PG18 data directory. Do not change
`POSTGRES_BASE_IMAGE` to 19 against the existing volume. Back up, migrate and
verify separately before changing that pin. Kafka upgrades may also change
metadata compatibility; do not assume downgrading works. Grafana can migrate its
SQLite database on startup; back up the volume before upgrading. Team-owned
private Hamravesh image digests are not changed without verified release tags.
No production or Hamravesh rollout is triggered by this patch.

## Verification

```sh
bash deploy/infrastructure/local/loki/scripts/validate.sh
python3 deploy/infrastructure/local/loki/scripts/verify-loki.py
python3 deploy/infrastructure/hamravesh/tempo/smoke-test.py \
  --alloy http://127.0.0.1:4318 --tempo http://127.0.0.1:3200
```

Use your configured host/ports for smoke tests. The Loki host pipeline test
expects the eight log sources to be `host`; test Docker discovery separately.
