# REST resource verification

This tracked document is the canonical structure and transport rule. For a concrete Resource, see
`pkg/adapter/restful/gin/merchantterminalrs` (registration, per-endpoint
handlers, transport DTOs, error handling and Swagger schemas). Shared checkout
offer, financing-plan and cancellation response projection lives in
`checkoutprojection`, which is not an endpoint Resource.

## Canonical structure and boundaries

The Gin resources under `pkg/adapter/restful/gin/*rs/` use a transport-only
structure. The standard example is `merchantterminalrs`; the shared checkout
projection is `checkoutprojection`. The conventions are enforced by
`pkg/adapter/restful/gin/architecture_test.go`, including source files behind
development and production build tags.

- Each independently registered HTTP endpoint has its own handler file, named
  snake_case after the handler method. Keep the Swagger operation annotation and
  useful comments with that handler. A true route alias may share an existing
  handler; do not introduce dummy handlers or duplicate business behavior.
- `resource.go` contains Resource dependencies, constructors, route groups,
  route registration and middleware wiring only. If build tags require
  separate registrations, use `resource_development.go` or
  `resource_production.go`; preserve the actual registration and middleware
  order, permissions, ownership and authentication.
- `serdser.go` owns HTTP request/response, path/query/header/nested DTOs and
  explicit input/output mappers. Do not bind HTTP input directly into Core,
  repository or external-service DTOs. Keep wire names, required/optional and
  null/empty semantics, numeric precision, validation, size limits and identity
  provenance unchanged. Do not move business decisions into mappers.
- Schema-only Swagger envelopes and declarations belong in
  `swagger_schema.go`; runtime DTOs stay in `serdser.go`. Use stable Swaggo
  schema names when relocating an existing public schema; regenerate via
  `make swagger` and compare the semantic contract.
- Use the existing `serdser.Bind`, `NewStrictJSONDecoder` or
  `DecodeStrictJSON` according to the endpoint's existing contract. Strict
  unknown-field, trailing document, body cap, error details and i18n policies
  must not be changed inadvertently. Error helpers specific to a Resource
  belong in `error.go` and must preserve public codes/statuses.
- A Resource may depend on Core use cases and REST infrastructure, not another
  Resource or infrastructure/database/messaging adapters. Extract truly shared
  HTTP DTOs and mappers into a focused transport projection package, not Core,
  a catch-all helper package or a compatibility layer.
- Keep package godoc in the package-named file. Use named response DTOs
  rather than anonymous payloads or gin.H. Prefer stable Core scalar types at
  the transport boundary while explicitly projecting domain records.
- Run the architecture fixtures and enforcement tests on both build profiles,
  then focused Resource/HTTP tests. New rules must discover packages without a
  hand-maintained list and report file, line, symbol, rule and remedy. Only
  evidence-based, narrowly documented exceptions are acceptable.
- Before a structural refactor, capture registered routes, effective middleware
  chains, permissions and Swagger schemas; compare after changes. Use
  `make test-all` at final HEAD and the relevant isolated E2E/Race checks.
  Never exercise real external financial operations during structural tests.


## Checks during development

- `go test -tags='go_json nomsgpack development' ./pkg/adapter/restful/gin/...`
- `go test -tags='go_json nomsgpack production' ./pkg/adapter/restful/gin/...`
- `go test -tags='go_json nomsgpack development' ./cmd/bnpl/bootstrap -run 'TestSwaggerCoversRegisteredRoutes|TestRegisterRoutes_RequiresExactEndpointPermission|TestRegisterPartnerRoutes_RequiresExactEndpointPermission'`
- Repeat the Bootstrap tests with production tags.
- `make swagger` and compare paths, methods, parameter/required constraints,
  responses, security definitions and stable schema identifiers. Enum order alone
  is not a value change, but compare names paired with values. Do not edit
  generated source by hand.
- `make test-all` once after the complete refactor, plus relevant isolated E2E,
  Race, builds, vet and graphify checks per repository rules.

The AST architecture test scans source independently of current build tags and
looks at route registration, annotations, handler names, struct tags, mappings,
imports and binding targets. Positive/negative fixtures keep the checks
independent of Postgres or external providers. It is not a whole-program
semantic verifier; exact middleware and permission behavior also needs
Bootstrap contract tests. Gin's route-list API includes only the last handler,
not the effective middleware chain.

## Known existing contract exception

Policy Maker’s hypothetical merchant simulation response preserves the nested
`model.MerchantParticipationIssue` value. Its message is produced as English
prose by the existing Core evaluator, without REST localization. The
architectural refactor does not re-label that message as localized or change
the wire contract. A separate localization change needs independent behavioral
review. Other response DTOs explicitly project the existing fields; no new
identity or internal fields are exposed.
