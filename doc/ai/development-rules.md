# Development rules for engineers and AI agents

These are the existing project-wide engineering conventions, independent of
product admission or financial business policy. The [documentation index](README.md)
points to the relevant domain authority. Preserve the current implementation's
contracts; an engineering guideline is not permission to change product behavior.

## Code layout, responsibility and dependency direction

For concrete Core UseCase layout, operation and error placement, DI and automated checks, see [UseCase development rules](usecase-development-rules.md).

- Apply the accepted [layered architecture](../adr/0001-layered-architecture.md)
  and [repository-port pattern](../adr/0002-repository-ports.md). Domain/model,
  errors, policies and use cases live in Core. Infrastructure, database, HTTP,
  Kafka, gRPC and provider/configuration details stay in adapters. Use cases
  coordinate ports and domain operations, not concrete database drivers.
  Keep transport DTOs/mapping outside Core according to the
  [REST rules](rest-resource-architecture.md).
- Every Go package has a doc-only `<package>.go` with package godoc and
  package clause; no imports, functions, types, constants or variables.
  Other implementation files use descriptive names. Parent directories with
  no Go files need no package file.
- Validate stored collaborators once in `New`/wiring-only `Validate`. Fail
  fast, or compose an appropriate explicit Noop when disabled. Do not scatter
  nil checks of required dependencies through methods. Optional per-call data,
  optional callbacks and partial-construction cleanup are distinct.
- A UseCase recording business metrics receives required
  `coremetrics.BusinessMetrics` in `New`, validated against nil. No setter or
  repeated metric nil guards; inject real metrics in composition and
  `metricsnoop.New()` in unit tests. Use the existing clock and ID-generator
  dependencies where the application requires time or new identifiers.
- Use named types based on UUID for domain IDs, defined alongside their model,
  with the existing Parse/UUID/String/IsZero and SQL/text codecs. Prefer typed
  IDs for Core and repository methods; use `IsZero`, optional FK pointers,
  typed scan targets, and explicit conversions at HTTP/gRPC/Kafka/Postgres
  boundaries. Keep genuinely polymorphic IDs as UUID; do not cross-cast
  semantic IDs to silence a compiler error or create a shared ID junk drawer.
  Separate trusted external identity, actor, target and local aggregate keys.
  Their actual ownership and mapping are in [architecture](../architecture.md)
  and [Customer Identity Trust Contract](../credit-allocation.md#customer-identity-trust-contract).
  Never log protected identity evidence; preserve the verified source boundary.

## Go formatting and internal error handling

- Check `if err != nil` directly after the producing statement, then one blank
  line after the block before a sibling statement. Separate sibling `if`
  blocks similarly; do not add a blank line before `else`, `}`, `case`,
  or `default`. Prefer the existing two-line error check style nearby.
- Separate sibling `case`/`default` sections in switch/select with a blank
  line after the body (including empty select cases), not between label/body.
- Calls with more than four arguments put each argument on its own line with
  the closing parenthesis aligned on its own line; prefer the same for long
  parameter lists. Readable shorter calls may stay on one line.
- Internal errors created/wrapped with `fmt.Errorf` include a local
  `const op = "package.Function"` (or `"package.Type.Method"`) and meaningful
  context. Wrap causes with `%w` to preserve `errors.Is`/`errors.As`, without
  redundant prefixes. Do not wrap existing typed/sentinel/predefined errors
  just to attach an op. Never disclose operation names in public business
  error codes, messages, translations or API contracts.
- Collection GET with zero items is HTTP 200 with an empty list in the
  established response shape; resource-not-found is for an absent addressed
  resource, not a collection. Preserve established error/wire contracts.
- Never hand-edit generated files, including `gen/`, `pkg/core/mock/` and
  files marked Code generated / DO NOT EDIT; exclude them from format sweeps.
  Change sources/interfaces/configuration and use existing generate targets
  (`make mock`, `make swagger`, Proto generation).

## Repository SQL formatting and set-based access

- In every multiline embedded SQL raw string, start SQL at column one, with
  no indentation inherited from the Go statement. Main clauses start at column
  one; indent SQL-internal continuations using exactly four spaces, never tabs.
  Put the closing backtick on its own line at column one. This applies equally
  to shared projection constants and SQL fragments. The Go code around the
  string remains formatted by gofmt. Preserve whitespace needed between
  concatenated fragments, SQL string literals, comments and quoted identifiers.

Incorrect (Go indentation leaks into the embedded SQL):

```go
const query = `
    SELECT id
    FROM records
    WHERE owner_id = $1
    `
```

Correct (SQL layout is independent of the Go nesting):

```go
const recordColumns = `
    id,
    owner_id
`
const query = `
SELECT` + recordColumns + `
FROM records
WHERE owner_id = $1
    AND active = TRUE
ORDER BY id
`
```

- Avoid avoidable SQL-per-item access. Follow the actual runtime call chain,
  including helpers, callbacks, interface implementations and database
  triggers; a loop is a lead, not proof of a defect. Batch exact keys using
  typed arrays or a keyed relation, guard cardinality and duplicates, and
  preserve each item's evidence, error handling, lock order and transaction
  boundaries. Do not replace distinct authoritative checks with preflight
  data, combine independent worker transactions blindly, or introduce global
  mutable caches to conceal repeated reads.
- Demonstrate the query growth on the unchanged implementation before fixing
  it. Compare like-for-like valid workloads in a disposable PostgreSQL
  environment, exclude seed and assertions from tracing, and distinguish
  traced SQL commands, transaction boundaries, lock statements, affected rows,
  measured round trips and elapsed time. Capture important execution plans
  with EXPLAIN ANALYZE/BUFFERS in rollback-only scope where appropriate.
  Preserve a meaningful regression test for cardinality, authorization,
  atomicity and the designed bound on query growth. Row triggers may still
  perform work for each item even when the network-facing statement is grouped.

## Transactions, stable command identity and external recovery

- Use the existing `repo.Pool.Conn` callback. When a path needs a transaction,
  enter `conn.Tx` immediately inside the Conn callback; do not interleave
  pre-transaction Conn accesses and nested mid-flow transactions.
  Read-only paths can use Conn. Bind a repository queryer once to a named
  local (`contractQ := uc.contract.Tx(tx)` or `decisionQ := ...Conn(conn)`)
  before every call or passing it as an argument; never chain `.Tx(...).Method`
  or pass inline bound queryers. Reuse locals within the scope; mock
  expectations are not repository access.
- Preserve the established lock order across all participating operations and
  the transaction consistency boundary. Acquire authoritative locks and
  revalidate the state at mutation/dispatch authorization, not only preflight.
  A stale observation must not silently retarget a command or release another
  operation's claim. Be explicit about read-only lookups vs row locks.
- Keep external I/O (including RPC) outside database transactions. A short
  transaction can reserve a stable command/immutable request, lease and
  generation, then release locks before remote dispatch; record/apply the
  authoritative result in its correct local transaction. Use existing
  receipt/outbox/inbox/recovery mechanisms where applicable. Do not invent
  distributed atomicity between PostgreSQL and a remote provider.
- Distinguish an infrastructure retry/recovery from a distinct user/business
  command. Persist and recover stable command identity, request fingerprint,
  immutable input and original correlation/evidence. Known commands recover the
  original operation across restarts/concurrent callers; do not derive identity
  from the latest unrelated state or generate new keys to make retry pass.
  Respect the owning operation's idempotency/replay contract and existing
  infrastructure retry budget; do not duplicate irreversible side effects.
  A lease timeout, lost response, local error, or absence of evidence does not
  imply remote failure or authorize compensation.
- Definite pre-commit/COMMIT rejection and an ambiguous acknowledgement after
  successful commit are different failure classes. Atomic rollback leaves no
  partial aggregate/receipt/lineage/outbox; an already committed command must
  remain discoverable by its original key in a fresh pool/process. An
  ambiguous external dispatch keeps unresolved evidence and uses only the
  existing authorized recovery path, never a new business command to replace
  an unresolved effect. Preserve genuine late/conflicting evidence; do not
  overwrite an authoritative committed success based on transport error.
- Record outbox state atomically with the local business write and use the
  existing publisher/inbox de-duplication, not remote publish in the write
  transaction; see [ADR 0012](../adr/0012-transactional-outbox-publisher.md)
  and the current [database architecture](../database.md). Count RPC attempts
  separately from unique committed external effects; same-key identical
  retransmission does not by itself prove a second provider effect.

## External adapters, runtime composition and infrastructure

- Core external ports live in `pkg/core/external`; actual organization
  service adapters in `pkg/adapter/external/services`, third party in
  `thirdparty`, technical dependencies in `pkg/adapter/infrastructure`.
  Preserve ownership of authoritative facts; do not invent unavailable RPCs
  or fake provider success. Use official versioned contracts, canonical
  protobuf/request/response/error mappings, and shared `fakereply` transport
  where practical. Update descriptor-based contract inventory and the owned
  `configs/fakes` service sample for new or changed RPCs, including uncalled
  owned methods. Document Gateway-only ownership rather than adding unused ports.
- Use named real infrastructure adapters and meaningful Noop implementations;
  private test doubles are fine. Third-party providers have real and Noop
  unless explicitly scoped otherwise; organization services with actual gRPC
  contracts have gRPC, fail-closed Noop and Development-only Fake. Fake config
  validates startup, matches explicit fields, requires otherwise, rejects
  overlapping rules, preserves presence and protects payloads. Simulate only
  the minimally necessary reference/session/idempotency/event semantics,
  not a ledger, settlement engine or policy DSL. Fake providers/controls
  do not compose in Production; controls opt-in and loopback-only.
  Follow [provider development guide](../development/external-fake-providers.md)
  for concrete setup. Generate Mockery mocks for all Core interfaces and
  keep coverage passing; mocks are not runtime providers.
- Local and Hamravesh use the same rendered Gateway behavior with explicit
  environment-specific endpoints/TLS/listeners/origins, trusted headers,
  authentication and logging policy. Never inject unverified identity/workspace
  claims or describe unavailable integrations as working; see
  [Gateway configuration](../../deploy/gateway/README.md).
- At the common background execution boundary, preserve valid operation
  context values and cancellation/deadline semantics and generate missing
  trace identifiers per independent execution using the shared provider.
  Do not weaken required adapter metadata, replace financial/event identity
  with tracing identity, or inject tracing in the test before exercising the
  scheduler. Distinguish durable-runtime and ephemeral caller deadlines.
- Separate the technical queue generation, lease and consecutive-failure
  counter from business aggregate versions and immutable command identity.
  Give failure scheduling one owner, distinguish stale CAS from errors, and
  never ignore persistence failures. A worker waiting for an authorized
  human action is not a completed workflow. Reuse domain orchestration
  across entrypoints only with their independent authority checks intact.
- In Dockerfile / Dockerfile.* use named users/groups for `USER`, `chown`
  and `COPY --chown`, not hardcoded numeric identities. Match upstream names;
  use root temporarily only when needed and restore the named non-root runtime
  user. Numeric mappings may be explanatory comments.

## Tests, verification and change workflow

### Test integrity and production fidelity

- Prove each behavioral defect with a failing regression on the unchanged
  implementation before fixing it. Record the baseline, failure and actual
  repaired result; a green count is not evidence that the defective path ran.
- Never repair production behavior inside a test-only repository, adapter,
  use case, fake, fixture, seed, decorator or copied SQL. Do not mask failures
  with weakened assertions, swallowed errors/panics, skips or artificial
  final state. In integration and end-to-end tests, execute the actual
  production components whose behavior the test claims to verify.
- Unit tests may isolate collaborators outside the unit under test. Integration
  and end-to-end tests may simulate external services, inject named faults,
  control clocks, observe calls or coordinate scheduling through bounded
  barriers. These substitutions must not implement, bypass or alter the
  internal logic being verified. Identify which real entry points and
  components were exercised and which dependencies were simulated.
- Check durable effects, authorization, error semantics and call counts as
  applicable. Seed legitimate preconditions, not the outcome that the test
  claims to prove. A deliberately tested panic must fail the assertion if
  unexpected; a recovery wrapper must not turn it into a passing path.
- If a separate production defect blocks a test, demonstrate and report it.
  Correct it at its actual source if within approved scope, then rerun the
  original test. Otherwise report that test as blocked and continue independent
  work; do not make a misleading passing substitute.
- For retry tests, read the persisted due time, prove no work before it,
  move the controlled clock to the real deadline and assert a claim plus
  actual adapter invocation and durable outcome. Test stale and concurrent
  owners with independent connections and deterministic barriers.
- Report actual failures, skips, unavailable scenarios and limitations.
  Distinguish isolated consumer behavior from external provider conformance.


- Follow existing package tests; put manual Python/smoke flows under
  `scripts/test/<flow-name>/` (reuse `scripts/test/lib`, use a thin runner
  resolving repo root and document its invocation). Integration PostgreSQL
  harness is under `scripts/test/testing`; operational scripts stay in their
  existing directories.
- For atomicity/recovery tests isolate PostgreSQL, fake external effects and use
  independent connections to assert durable row state plus external committed
  effect counts, not only return values. Exercise pre-COMMIT SQL rejection,
  real deferred-constraint COMMIT rejection, and where relevant committed
  transaction with simulated lost ACK using test-only fault injection after
  verified commit; distinguish synthetic response loss from actual network
  packet loss. Recover the same identity through a fresh pool/worker and
  assert no partial rows, duplicates, incorrect state or discarded evidence.
  Do not add production fault switches or simulate distributed atomicity.
- Concurrency tests should use independent connections/transactions and
  deterministic bounded barriers/channels to force each lock ordering, not
  sleeps as synchronization. Assert authoritative rows, claims, receipts,
  operation counts, stale-generation outcomes, no deadlock and no duplicate
  external effect. Preserve existing authentication and single-use evidence;
  recovery after a committed authentication transaction is a domain contract,
  not permission to restore consumed credentials.
- Every Docker/Podman test run MUST clean up its own containers and volumes
  after completion, failure, timeout or interruption. Register cleanup before
  starting resources (test cleanup hooks or an EXIT/INT/TERM trap); label or
  record their identities and remove all containers and disposable named and
  anonymous volumes created by that run. Do not rely on removing containers
  alone: explicitly verify that no test-owned container or volume remains
  after cleanup, and report any cleanup failure or remaining resource. Never
  remove working databases, unrelated containers, shared volumes or other
  developers' resources; do not use indiscriminate Docker/Podman prune commands.
- Configure fake/isolated test services; never use working data or real
  financial operations as a verification shortcut. Run focused tests during
  development. When verifying implementation changes run `make test-all`
  (unit plus PostgreSQL integration) at final HEAD, after required generation;
  do not report all tests green if relevant tests were skipped. Run appropriate
  E2E, Race, vet/build and architecture checks for the actual change; E2E is
  not mandatory for every edit. Documentation-only changes can be verified
  by diff/link/reference checks without implying a code-test claim.
- Use Graphify first for code exploration (`graphify query`, `path`, or
  `explain`); check existing graph/wiki and use targeted source reads.
  After code changes run `graphify update .`. Keep user-authorized
  scope/branch and existing working changes intact; group related changes into
  coherent conventional English commits, with the user's current branch,
  validation and hook instructions. Do not push/deploy absent authorization.
  Never silently weaken a rule, assertion, contract or data boundary to
  satisfy a check.
