# UseCase development rules

This document governs `pkg/core/usecase/**` alongside [project development rules](development-rules.md), [layered architecture](../adr/0001-layered-architecture.md) and [repository ports](../adr/0002-repository-ports.md). It specifies engineering structure, not product or financial policy. Preserve the published API, ownership/permission checks, domain invariants, external service contracts and existing transaction semantics in every refactor.

## Package and operation layout

```text
exampleuc/
    exampleuc.go         # package godoc only
    usecase.go           # UseCase, collaborators, constructor, startup wiring
    create.go            # Create operation + its dedicated input/output
    create_test.go
    get_by_id.go         # GetByID operation
    get_by_id_test.go
    error.go             # named specialized public error constructors
```

- Use the exact snake_case of an independent exported `UseCase` operation (`GetByID` → `get_by_id.go`). Keep one such operation per file. Constructors, bootstrap-only setters, getters and transaction-hook interfaces are not independent business operations.
- Place the primary `UseCase` struct, private collaborators and `New` in `usecase.go`. Keep constructor validation and technical configuration there; move executable operation logic into its operation file. True shared helpers belong in descriptive responsibility files (e.g. `notification_eligibility.go`, `batch_persistence.go`), not generic catch-all packages. Do not duplicate or redesign a Saga merely to satisfy file layout.
- Keep exclusive Input/Output types near the corresponding operation. Keep shared value objects, genuinely shared inputs, and stable persisted/event/command payloads in the appropriate cohesive domain file; the earlier `customercredituc` and `merchantuc` history demonstrates both patterns. Do not impose HTTP `serdser.go` on Core.
- Prefer `uc` for the primary receiver, meaningful private collaborator names and local `XxxQ` queryers. Keep the existing named domain IDs, appropriate import aliases when needed to distinguish dependencies, and consistent Go formatting. Do not perform unrelated bulk renaming, or manually alter generated files.
- Preserve useful comments, especially lock ordering, invariants, exact identity provenance and orchestration boundaries. Do not add comments that merely repeat code. Use injected Clock/ID generators as already specified in [project rules](development-rules.md), never change their timing or values to satisfy a refactor.

## Dependencies and composition

- Validate required collaborators once in `New` or a startup-only `Validate` called by the composition root. Keep existing error-return constructor style; do not introduce new panics or a service locator. Direct injection is preferred to required dependency setters. A real, scoped lifecycle binding or cyclic hookup may use validated wiring when necessary.
- An optional callback, dependency used exclusively by a deliberately absent capability, and required always-on dependency are distinct. Document the capability semantics; never enable a disabled financial integration by substituting a successful Noop. Preserve an existing explicit fail-closed missing-capability path and its existing replay/recovery ordering.
- Do not require otherwise legitimate isolated helper tests to perform unneeded external effects. Construct focused fixtures appropriate for the behavior under test; the production composition itself must have validated mandatory collaborators. See [test integrity](development-rules.md#test-integrity-and-production-fidelity).
- For example, startup-only `merchantuc.UseCase.Validate`, `migrationsuc.InitDBUseCase.Validate`, and `financialcorepaymentresultuc.UseCase.ValidateCollectionsCoordination` are called by the actual application/DBAdmin bootstrap. The migration logger is capability-dependent, and the Financial Core coordination hook is bound before consumers start. Preserve these deliberate lifecycle boundaries; do not weaken ownership or lock behavior.

## Repository and transaction scope

```go
return pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
    return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
        contractQ := uc.contract.Tx(tx)
        // Call contractQ methods with the existing context and order.
        return work(ctx, contractQ)
    })
})
```

Do not chain a repository call on `uc.contract.Tx(tx)`/`.Conn(conn)`, pass an inline bind as an argument or embed it invisibly in a struct literal. Bind at the exact scope where it is needed and reuse a named local in the same execution path. Preserve the evaluation order of receiver/arguments. Do not move optional or conditional work across guards, reopen connections, change the query/RPC count, alter locks, change transaction boundaries, return a transaction queryer for use outside its lifetime, store one globally or use it across goroutines. The established [transaction and recovery rules](development-rules.md#transactions-stable-command-identity-and-external-recovery) take precedence over a cosmetic rewrite. Distinct scopes, callbacks, conditional branches and legitimate separate snapshots are not automatically duplicate bindings.

## Transport and public errors

- Core ports/types must not import concrete Adapter, database drivers, HTTP/Gin, external generated Protobuf/gRPC, Kafka or Redis transport packages. HTTP `binding`, `form`, `uri`, query/header and Swagger annotation tags belong to REST DTOs. `json` tags are not automatically transport-only: canonical JSON, idempotency fingerprints, immutable command payloads, persisted evidence, events and Saga state rely on their current representation. Do not strip or reorder these fields. Preserve exact HTTP and Swagger semantics with characterization tests and official generation.
- Build specialized public `cerr.NewPublic`/`NewPublicWithParams` and structured `cerr.Details`/`Violation` in meaningful package-local helpers in `error.go` (or deliberate build-profile `error_development.go`/`error_production.go`). Preserve Code, MessageKey, MessageParams, details, nil/empty behavior, private Cause and `errors.Is`/`errors.As`. Simple standard error constructors and contextual technical wrapping need not become pointless helpers.
- `cerr` legacy variadic arbitrary maps are intentionally ignored by `newError`, not exposed metadata. Do not pass them as if they were public context. Use supported typed details only for already agreed client-facing fields; preserve public/i18n contracts and never leak internal diagnostics.

## Tests and automated checks

- Test helpers not used by runtime belong in `*_test.go` or the explicit `test/support/` fixtures, not a package reachable as an ordinary Core helper. Generated Mockery mocks remain outside handwritten production source. Only run actual production guards/repositories/transaction code when claiming their behavior is verified. Faithful isolated unit tests may exercise a helper with scoped collaborators; fake external providers in isolated integration/E2E, not fake business success.
- `TestUseCaseArchitecture` discovers packages and parses all handwritten production files. It checks dependency boundaries, HTTP tags (not JSON), doc-only package files and primary UseCase/New placement; a single Go type load per Development and Production profile checks actual operation receivers, transaction hook signatures, selector aliases, named/aliased queryer interfaces, inline or stored bind sites, legacy map arguments and specialized error placement. Fixtures test positive/negative rules and constructor aliases; unsupported patterns are not recognized by string searches alone.
- Explicit technical exceptions are `With`/`Set` startup/configuration signatures, zero-argument `Validate*`, transaction hooks with `repo.Tx`/`repo.Conn` (including aliases), `policymanagementuc.Registry`, `otp.Terms`, `merchantpaymentlinkuc.TrustedClientKey` and `UsePointIssuanceSources` (technical accessors/configuration), `financialcorepaymentresultuc.ReassessSettledContract` and `ReassessSettledAttempt` (post-commit coordination), `repaymentbatchuc.RequireCustomerBatch` (shared authorization guard), and `contractuc.PrepareCheckoutContract`/`SubmitPreparedCheckoutFulfillment` (two historical phases of the same CreateContract flow). Policy `Validate` with business inputs and `Families` are independent operations and have dedicated files. Do not use this exception set to exempt new unrelated operations. Other auxiliary types such as runtime/guarantee validators own their descriptive files; the primary UseCase convention does not force every package helper type or constructor into `usecase.go`.
- The analyzer is intentionally bounded; it is not a proof of alias dataflow across arbitrary methods, query execution counts, all transaction escapes, runtime optional-dependency correctness, financial event validity, test fixture integrity or business lock order. Review those semantics and run appropriate behavior/race/E2E tests. Mechanical file moves should compare typed/AST declarations and package initializer ordering before/after, not just observe compilation. Actual SQL/financial work must remain isolated from live services.

Focused checks (the architecture test itself covers both profiles):

```bash
go test -tags='go_json nomsgpack development' ./pkg/core/usecase \
  -run '^TestUseCaseArchitecture' -count=1
go test -tags='go_json nomsgpack development' ./pkg/core/usecase/<affected-package>
go test -tags='go_json nomsgpack production' ./pkg/core/usecase/<affected-package>
```

At final HEAD, execute the project verification rules and record real failures/skips. Run `make test-all` once, with isolated PostgreSQL, full E2E when requested, relevant Race checks, both build profiles, `go vet`, generated contract/Mockery validation when affected, `git diff --check` and Graphify update. No live financial operation is a verification shortcut.

## Checklists

**New UseCase:** package godoc; primary constructor/validated collaborators; independent operation file and dedicated IO; Core ports; named scoped queryers; named specialized errors; appropriate tests; composition root wiring and generated interfaces if needed.

**Existing UseCase refactor:** compare actual business contract before/after; preserve DI capability and error/serialization behavior; move code without changing algorithms, initialization order, query order or remote side effects; characterize relevant paths; commit coherent groups and verify final SHA. Do not add unnecessary compatibility aliases, wrappers, packages or abstractions.
