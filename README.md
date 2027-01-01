SQL formatter: [SQLFluff](https://github.com/sqlfluff/sqlfluff), pinned to 4.5.0.
Run `make install-sqlfluff` for a project-local Python virtual environment (no
system pip installation); `make install-tools` also installs it. An existing
matching SQLFluff executable on PATH can be used without installation.

- `make sql-fmt` formats every tracked regular PostgreSQL `.sql` source once.
- `make sql-fmt SQL=assets/db/init/000_schema.sql` formats one file, resolving
  the reference symlink to the canonical embedded schema. New SQL files can
  be selected explicitly before adding them to Git.
- `make sql-fmt-check` (or pass `SQL=...`) reports files that need formatting,
  without modifying them.

The checked-in `.sqlfluff` config uses the PostgreSQL dialect, four-space
indentation, upper-case keywords and a 120-character line-length target.
SQLFluff wraps long CHECK expressions, IN lists and other long SQL clauses;
CASE branches (`WHEN` and `ELSE`) start on new lines. Long comments are
exempt from line wrapping. Short composite-key,
index and INSERT lists can remain compact because SQLFluff has no
context-specific one-item-per-line setting for every DDL list. Formatting
compares parsed SQL tokens and rejects parse errors or any changes beyond
whitespace and keyword case. Only unfixable LT05 line-length findings may
remain (for example long JSON literals); the formatter reports them without
changing the literal. PL/pgSQL dollar-quoted bodies remain opaque
and unchanged. It does not reformat SQL embedded in Go strings.

**Important:** Before the first Production release, the canonical
`pkg/adapter/db/postgres/migrationsrp/000_schema.sql` may be revised.
The formatter updates the four reviewed baseline SHA-256 constants only when
the prior schema matches them and the format-only token check passes. The
function body fingerprints remain unchanged. Review source and digest diffs
together. The baseline becomes immutable after the first Production release;
never format already-applied migrations or rewrite database migration history.
Formatting never accesses a database and cannot update recorded migration
checksums in `bnpl.migrations`.

Terminal database browser: [Rainfrog](https://github.com/achristmascarl/rainfrog).

- `make install-rainfrog` downloads and verifies the pinned official release
  (0.4.7) for Linux/macOS Intel or ARM64 into `build/tools/rainfrog/`; no Cargo,
  package manager, or system-wide installation is needed. `make install-tools`
  includes this target.
- `make db-connect` (alias `make connect-db`) opens the project PostgreSQL
  database using the same normal application role as BNPL. Start local
  infrastructure with `make up` first if it is not already running.
- Connection settings come from the existing `deploy/.env` and `.env` files:
  `POSTGRES_HOST`, `POSTGRES_PORT`, `POSTGRES_DB`, `POSTGRES_SSL_MODE`, and
  `POSTGRES_NORMAL_PGPASS`. The normal-role pgpass entry must match that exact
  destination. No connection URL/password is stored in the repository or
  passed on the command line. Rainfrog receives the derived URL via its
  `DATABASE_URL` environment variable. It does not initialize or migrate the DB.

Current database/security architecture: [roles](doc/architecture/database-roles.md),
[privilege policy](doc/architecture/database-privileges.md), and
[build/deployment commands](doc/architecture/database-deployment.md).
Runtime is `cmd/bnpl` (`configs/runtime.yaml`); schema administration is the
independent `cmd/bnpl-dbadmin` (`configs/dbadmin.yaml`). Database commands below
use the admin executable; Runtime never loads administrative credentials.

# BNPL Platform

Go backend for the Buy Now Pay Later platform, with implemented checkout decisioning,
installment offers, customer credit/exposure, contract lifecycle, repayment,
Financial Core payment orchestration, collections, merchant operations, and
transactional Inbox/Outbox messaging.

## Current Status (pre-first-production-release)

The main business flows are implemented. This repository is **pre-release**:
tests passing does not by itself establish production deployment readiness.

- HTTP business endpoints under `/api/v1`, including partner terminal
  authentication, token-based hosted checkout, and Gateway-authenticated routes.
- Domain models and use cases for decisions, contracts, installments, credit
  accounts, repayment, payment reconciliation, collections, and policies.
- PostgreSQL financial invariants, idempotency, and transactional Inbox/Outbox.
- Financial Core gRPC payment-session creation and authoritative payment-status
  retrieval; Kafka payment results and reconciliation-result consumers.
- Runtime `cmd/bnpl` and separate privileged DB administration
  `cmd/bnpl-dbadmin` binaries, with development and production build profiles.
- Production deployment still requires a **verified trusted-Gateway boundary**:
  BNPL trusts injected `X-Auth-*` headers after upstream authentication. The
  runtime does not independently verify bearer JWTs.
- Required release validation: `make test-all`, `make test-e2e` in an isolated
  environment, DB invariant/privilege verification, and integration-contract
  tests with Financial Core.

See [architecture](doc/architecture.md), [API](doc/api.md),
[security](doc/security.md), and [operations](doc/operations.md).

## BNPL Platform Vision

The intended platform will support:

| Domain | Purpose |
| --- | --- |
| Contract | BNPL agreement lifecycle |
| Decision | Credit and checkout financing decisions |
| RepaymentPlan / Installment | Schedule generation and tracking |
| PaymentAttempt | Payment initiation and reconciliation |
| CreditLimit | Customer exposure management |
| CollectionsCase / LegalCase | Delinquency and escalation workflows |
| MerchantProfile / MerchantOutlet | Channel-neutral merchants and physical/online selling points |
| Restriction / Block | Risk controls |
| Audit | Regulatory and operational traceability |

Several listed domains are implemented; others (including legal-case escalation) remain future scope. See the current use cases and API for precise coverage.

## Architecture Summary

```
cmd/bnpl          Runtime entrypoint (HTTP, integrations, workers and policy assignment)
cmd/bnpl-dbadmin  Privileged database initialization and migration commands
cmd/bnpl/bootstrap Application wiring (repos, infrastructure, tasks, routes, shutdown)
pkg/core          Domain models, repository ports, use cases, infrastructure ports
pkg/adapter       Config, Gin HTTP, PostgreSQL, infrastructure implementations
configs/          Environment-expanded YAML configuration (config 0.3.0 / database 0.2.0)
```

Dependency flow is inward: adapters and CLI depend on use cases; use cases depend on `pkg/core` ports; PostgreSQL and infrastructure adapters implement those ports.

Details: [doc/architecture.md](doc/architecture.md) · ADRs: [doc/adr/](doc/adr/)

## Repository Structure

| Path | Role |
| --- | --- |
| `cmd/bnpl/` | Runtime process entrypoint, server, operational policy commands |
| `cmd/bnpl/bootstrap/` | Startup wiring, graceful shutdown, HTTP and tasks |
| `pkg/core/model/` | Domain aggregates and financial state machines |
| `pkg/core/repo/` | Database and repository port interfaces |
| `pkg/core/health/` | Lifecycle and dependency-check ports for probes |
| `pkg/core/usecase/` | Checkout, contract, credit, repayment, collection, reconciliation and worker use cases |
| `pkg/core/cache`, `clock`, `log`, `messaging`, `task`, `trace`, `circuitbreaker` | Infrastructure port interfaces |
| `pkg/adapter/config/` | YAML loading, version validation, provider factories |
| `pkg/adapter/infrastructure/` | Cache, clock, log, messaging, task, trace, health, circuit breaker adapters |
| `pkg/adapter/db/postgres/` | `pgx` pool, outbox, health, migration adapters |
| `pkg/adapter/restful/gin/` | Gin wrapper, middleware, healthrs, serdser, pagination |
| `pkg/core/mock/` | Mockery-generated test doubles |
| `configs/runtime.yaml` | Canonical configuration shape |
| `deploy/bnpl/entrypoint.sh` | Runtime container startup; does not initialize the DB |
| `deploy/gateway/local/envoy/envoy.yaml` | Local Envoy snapshot (host-specific; gateway proof placeholder) |
| `doc/` | Architecture, operations, security, and ADR documentation |

## Configuration Overview

Configuration is loaded from YAML with `${VAR}` placeholders expanded from the process environment. `versions.config` must be compatible with **0.3.0** and `versions.database` with **0.2.0**.

Resolution order for the config file path:

1. `--config` / `-c` CLI flag
2. `CONFIG_FILE` environment variable
3. Default: `configs/runtime.yaml`

Key environment variables are documented in [.env.example](.env.example) and [doc/configuration.md](doc/configuration.md).

**Local development with minimal dependencies** — defaults in `.env.example` already use:

```bash
CACHE_PROVIDER=noop
MESSAGING_PROVIDER=noop
```

PostgreSQL is still required for the HTTP server. Redis is only required when `CACHE_PROVIDER=redis`.

## Local Development

**Requirements:** Go 1.26.2, Docker with Compose >= 2.20.3 and Python 3 (for the local infrastructure).

```bash
make -C deploy local-prepare  # creates missing per-service/shared .env files
cp -n .env.example .env       # adjust application settings; shared settings in deploy/.env
make -C deploy local-images   # build all local images explicitly
make up                       # start infrastructure and bootstrap local Kafka topics
make build                    # build build/bin/bnpl
make init-dev                 # one-time (or reset): recreates schema bnpl
make run                      # start app; does not re-init the database
# make run loads both .env and deploy/.env
```


Local Kafka topics are provisioned automatically by the one-shot `kafka-init`
service in `docker-compose.local.yml`, after Kafka passes its healthcheck.
The job uses topic names from `deploy/.env` (with local defaults), ignores duplicates,
and creates missing topics with **3 partitions / replication factor 1** on the
single-broker development cluster. Existing topics are not deleted; partition counts below the desired count are increased. To use
Kafka messaging in the host-side BNPL process, set `MESSAGING_PROVIDER=kafka`
in `.env` (the example defaults to `noop`).

```bash
make -C deploy local-logs SERVICE=kafka-init
make -C deploy local-ps
docker exec bnpl-kafka /opt/kafka/bin/kafka-topics.sh --bootstrap-server localhost:9092 --list
```

The init service should exit successfully (code 0). It may still be running
immediately after `make up`; check its completion before starting a Kafka-
dependent process. This provisioning is **local-only**, not a production topic
management strategy.

Direct CLI usage:

```bash
./build/bin/bnpl                                            # start HTTP server (default command)
./build/bin/bnpl-dbadmin-development --config configs/dbadmin.yaml db init-dev                                # reset schema and apply embedded bootstrap SQL
./build/bin/bnpl-dbadmin-development --config configs/dbadmin.yaml db migrate                                 # apply filesystem migrations
```

Full operational guide: [doc/operations.md](doc/operations.md)

## Database Bootstrap

`init-dev` is **destructive** and requires `APP_ENVIRONMENT=development`: it drops and recreates managed schema `bnpl`.
`init-prod` requires `APP_ENVIRONMENT=production`: it creates schema `bnpl` only when missing and refuses when it already exists (use `db migrate` instead).

Flow (see [doc/database.md](doc/database.md)):

1. DB Admin provisions/validates `bnpl_owner`, `bnpl_migrator`, and restricted `bnpl` roles and the owned schema.
2. The migrator assumes `bnpl_owner` to install the complete embedded `000_schema.sql`, including financial integrity triggers and reviewed Runtime privileges, followed by environment-specific seed SQL.

Embedded SQL lives in `pkg/adapter/db/postgres/migrationsrp/` and is compiled into the binary via `go:embed`.

**Note:** The first Production release freezes the complete initial schema. Later releases use `db migrate` for versioned changes; `init-prod` is only for a fresh schema. Old disposable Development databases should be reset rather than silently reusing obsolete migration history.

## Migrations

| Mechanism | Command | Source | Status |
| --- | --- | --- | --- |
| Embedded bootstrap | `db init-dev` / `db init-prod` | `go:embed` SQL in binary | Implemented |
| Filesystem migrations | `db migrate` | `MIGRATIONS_FILES_DIR` | Wired — add SQL files under `assets/db/migrations` |

## Docker Usage

```bash
make -C deploy/bnpl/local image-development
make -C deploy/bnpl/local image-production
# Runtime container needs explicit application configuration and network access.
```

Container startup (`deploy/bnpl/entrypoint.sh`):

1. Logs a short startup banner
2. `exec bnpl` to start the HTTP server as PID 1

Database bootstrap is separate: `make init-dev`, `make init-prod`, or `bnpl db migrate`.

| Variable | Default | Purpose |
| --- | --- | --- |
| `CONFIG_FILE` | `configs/runtime.yaml` | Application configuration path |
| `APP_EXECUTABLE` | `./bnpl` | Binary path inside the container |

## Makefile Usage

| Target | Description |
| --- | --- |
| `make build` | Compile static binary to `build/bin/bnpl` |
| `make run` | Build, start Compose, run entrypoint (starts app only) |
| `make up` / `make down` | Start/stop local Compose services |
| `make init-dev` | Destructive development schema recreate (`APP_ENVIRONMENT=development`) |
| `make init-prod` | One-time production schema create (`APP_ENVIRONMENT=production`; refuses if exists) |
| `make test` | Run unit tests |
| `make test-integration` | Run integration tests with isolated PostgreSQL 18 and Gotenberg containers |
| `make test-coverage` | Generate coverage report |
| `make lint` | Run golangci-lint |
| `make -C deploy/bnpl/local image-development` | Build BNPL runtime image |

`make test` does not start Gotenberg. The real PDF integration tests (run by
`make test-integration` and `make test-all`) use Testcontainers to start
disposable renderers with randomized names and ports published only on
loopback. Each fixture waits for health before use and is removed when its
test ends. It does not use the development renderer or its PDF URL. Override
the pinned `INTEGRATION_GOTENBERG_IMAGE` if needed.
The development renderer started by `make up` is separate: Compose names
it within the project, it retains the configured `GOTENBERG_PORT`, and its
network name remains `gotenberg`. Read its logs with
`make -C deploy/infrastructure/local logs SERVICE=gotenberg`.

## Release Preconditions and Known Limits

- The first production schema is installed with the separate DB Admin executable; do not put DB admin credentials in runtime deployments.
- Enforce and test the trusted Gateway boundary. All untrusted incoming `X-Auth-*` values must be stripped and replaced after JWT validation; prevent direct access to the BNPL business port from untrusted sources.
- Validate Financial Core idempotency, authoritative status lookup, payment session expiration and Kafka delivery contracts in a safe integration environment.
- Apply the first-release database invariant/privilege verifiers, run unit/integration/E2E tests, and verify Kafka handler-topic alignment.
- The outbox has at-least-once delivery semantics; downstream consumers must be idempotent.
- Further production-hardening work (for example deployment-specific network policy, secret provisioning and runbooks) is described in the operations and security documents.

## Future Work

Documented future items should be distinguished from existing business flows:
deployment manifests and rollback procedures, operational monitoring and
alerting, and additional integration-contract tests remain environment-specific
tasks. See [operations](doc/operations.md).

## Documentation Index

| Document | Contents |
| --- | --- |
| [doc/architecture.md](doc/architecture.md) | Layers, infrastructure, flows, gaps |
| [doc/ai/](doc/ai/README.md) | Tracked software development rules and domain documentation ownership index |
| [doc/local-development/](doc/local-development/) | Workstation tooling and troubleshooting |
| [doc/api.md](doc/api.md) | HTTP server, health probes, trace headers |
| [doc/database.md](doc/database.md) | Bootstrap, migrations, outbox |
| [doc/configuration.md](doc/configuration.md) | YAML, env vars, providers |
| [doc/operations.md](doc/operations.md) | Makefile, Docker, shutdown, probes |
| [doc/security.md](doc/security.md) | Secrets, pgpass, operational risks |
| [doc/adr/](doc/adr/) | Architecture decision records |
| [CHANGELOG.md](CHANGELOG.md) | Release history |

## Contributing

1. Fork or branch from `main`
2. Copy `.env.example` to `.env` for local development
3. Run `make build`, `make test`, `make lint` before opening a merge request
4. Keep documentation aligned with code — do not describe unimplemented features as complete
5. Follow existing package layout: core interfaces inward, adapters outward
6. ADRs are required for significant architectural changes under `doc/adr/`
