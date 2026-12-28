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

## Mandatory mapper and error boundaries

The following rules apply to every Resource (including Development-only and
Production-only files), not just the examples listed here. A function's actual
responsibility and resolved types determine its placement; renaming a mapper
never makes it compliant.

| Rule | MUST / MUST NOT | Reason and real example | Architecture diagnostic |
| --- | --- | --- | --- |
| Endpoint file | MUST have one independently registered HTTP endpoint per snake_case handler-named file. A true alias may share an endpoint; MUST NOT hide multiple independent handlers in a shared helper. | Makes a route's transport flow discoverable. See `merchantpaymentlinkrs/rotate.go`; Point branches belong to their corresponding `paymentlinkrs/confirm.go`, `get_checkout_session.go`, `select_selection.go` and `create_checkout_session.go`. | `multiple endpoint handlers`, `handler file name` |
| Resource registration | MUST define Resource dependencies, constructors, groups, middleware and route registration in `resource.go` or the explicit build-specific registration file. MUST NOT implement an endpoint there. | Makes route and permission coverage independently reviewable; see `merchantterminalrs/resource.go` and `swaggerrs/resource_production.go`. | `handler in resource registration`, `route registration outside resource`, `non-wiring function in resource` |
| HTTP request mapping | MUST declare transport DTOs, extract/validate HTTP inputs and map them to UseCase inputs in `serdser.go`. MUST NOT bind Core entities or UseCase inputs directly (even through pointers, aliases or local bind helpers). | Keeps wire validation and identity provenance separate from Core. See `checkoutsessionrs/ConfirmHostedExternal` and its `toConfirmHostedExternalInput`. | `transport DTO outside standard file`, `direct binding to Core`, `inline transport DTO construction`, `inline UseCase input construction` |
| HTTP response mapping | MUST construct response, nested response, list, pagination, optional and pointer fields in `serdser.go`. MUST NOT construct them inside an endpoint/helper file. Preserve exact JSON omission, nil versus empty slices, amounts, timestamps, UUID and enums. | Prevents accidental changes to public contracts. See `merchantpaymentlinkrs/toRotateResponse`, `agreementrs/toSigningAuthorityResponse`, `repaymentbatchrs/toStatusResponse`, `businesspartnerrs/toObligationPage`. | `inline transport DTO construction`, `transport mapper outside serdser.go` |
| Mapper purity | MUST NOT invoke repositories, external services or UseCase collaborators from a mapper. A mapper MAY perform pure transport validation and convert named scalars. The Handler MUST retain UseCase orchestration, errors and HTTP status/success code/message selection. | Separates transformations from behavior and dependencies. See `paymentlinkrs/session_lookup.go` for the shared authoritative Outlet/session lookup; its inputs and resulting Core command are mapped in `serdser.go`. | `business dependency call in serdser.go` |
| Resource errors | MUST define Resource-specific error constructors in `error.go`. MUST preserve error code, message key, internal cause, details and HTTP mapping. Use common `serdser.SerErr`, `SerValidationErr`, and standard `cerr` constructors directly where appropriate; do not wrap them merely for style. | One place to audit nonstandard public errors. See `checkoutsessionrs/error.go`, `paymentlinkrs/error.go`, `merchantpaymentlinkrs/error.go`, `creditallocationrs/error.go`. | `resource error constructor outside error.go` |
| Documentation schemas | MUST place Swagger-only envelopes and schemas in `swagger_schema.go`; MUST NOT run endpoint or mapping code there. Regenerate via `make swagger`; do not hand-edit generated files. | API definition changes can be reviewed independently of implementation. See `agreementrs/swagger_schema.go`. | `Swagger envelope outside schema file`, `function in Swagger schema file` |
| Dependency direction | Resource packages MUST NOT import each other or concrete Database/Messaging/external adapters. Use explicitly scoped shared transport projections or Core use cases. Core MUST remain independent of HTTP/Gin. MUST NOT create catch-all utility packages. | Keeps transport independent of infrastructure. See `checkoutprojection`. | `cross-resource dependency`, `infrastructure dependency` |
| Permission and build boundaries | MUST preserve permission, authentication, ownership, middleware order and build-profile exposure. Development does not justify weakening these guards. | Existing public APIs and production capability builds retain distinct exposure rules. See `cmd/bnpl/bootstrap/permission_contract_test.go`, `route_test.go` and `swagger_coverage_test.go`. | Both build-profile architecture checks and bootstrap permission/Swagger coverage checks |
| Automation | Architecture checks MUST discover new `*rs` Resource packages without a hardcoded list; MUST detect type-related violations rather than relying on mapper name prefixes; MUST NOT use broad exceptions or skip failures. | Prevents structural regressions as the application grows. See `architecture_test.go` and its typed and fixture helpers. | Deterministic path/line/column, symbol, rule and remedy |

### Correct and incorrect patterns

Do not build the Core input or response directly at the handler call site:

```go
// Incorrect: binds the business command and constructs the HTTP response here.
var input checkoutsessionuc.ConfirmExternalInput
if !serdser.Bind(c, &input, binding.JSON) {
    return
}
output, err := rs.checkoutSession.ConfirmExternal(c.Request.Context(), input)
if err != nil {
    serdser.SerErr(c, err)
    return
}
serdser.Ser(c, http.StatusOK, code, message, confirmResponse{PaymentRequired: output.PaymentRequired})
```

```go
// Correct: in the endpoint file, retain the transport flow and UseCase call.
input, ok := toConfirmHostedExternalInput(c)
if !ok {
    return
}

output, err := rs.checkoutSession.ConfirmExternal(c.Request.Context(), input)
if err != nil {
    serdser.SerErr(c, err)
    return
}

// Status and code/message selection stay here; the DTO mapper belongs in serdser.go.
serdser.Ser(c, http.StatusOK, code, message, toHostedExternalConfirmResponse(output))
```

The actual Confirm endpoint also handles reconfirmation; this excerpt is an
architecture example, not a substitute for its existing behavior. The same
rule applies to output-only transformation helpers (regardless of name):
`financingPlanFromContract` lives in `customerrs/serdser.go`, and a nested
retiring-link projection lives with `merchantpaymentlinkrs/toRotateResponse`.

A Resource-specific public error must be constructed in the Resource's
`error.go`, not inline in an endpoint or its mapper. For example, the
authenticated-terminal outlet mismatch mapping calls
`errAuthenticatedOutletMismatch` instead of constructing a specialized
`cerr.NewPublic` inline. Preserve ordinary `cerr.InvalidArgument(err)` and
the existing shared response writers without meaningless wrappers.

### Scope of shared flow helpers

The repository deliberately retains helpers that are genuine shared flows,
rather than moving orchestration into `serdser.go` or duplicating logic:

- `businesspartnerrs/command.go`: membership operations share the same command
  shape and response; each endpoint selects the exact UseCase method.
- `merchantparticipationrs/participation_status.go`: identical participation
  status mutations differ only in the UseCase operation.
- `merchanteligibilityrs`: financing and channel decision flows share each
  respective request mapping across explicit approve/reject/action endpoints.
- `paymentlinkrs/session_lookup.go` and `point_checkout.go`: common owned
  Outlet and published Point lookup/classification, not a collection of full
  endpoint implementations. The Point branch that writes an endpoint-specific
  response belongs to that endpoint's file.
- A dependency bundle such as `merchantparticipationuc.PointEligibilityRepositories`
  is bootstrap-injected Core orchestration wiring, not a user-supplied command.
  Empty typed return values in failed lookup branches are not input or response
  projections.

The historical signing authority wire contract exposes a stored legal role
"title" provided by the operator. That title must remain verbatim (the
private storage key was already JSON-omitted). It is not application-generated
localized prose. The explicit DTO and narrowly identified localization rule
preserve this distinction; byte-for-byte JSON characterization tests compare
the projected record with the original Core serialization. No new fields are
introduced by the projection.

### Architecture test implementation and boundaries

`TestRESTResourceArchitecture` first parses all non-generated source files,
irrespective of active build tags, for placement, registration, import and
schema rules. It then loads the real Development and Production packages
in one `go/packages` call per profile, reusing shared type information.
The checks distinguish named and alias types, pointers, local variables,
request-origin JSON decoders, actual Gin methods, dedicated error constructors,
and UseCase input arguments from dependency bundles. Core scalar enum
validation is not a UseCase collaborator invocation.

`TestRESTArchitectureFixtures` exercises valid Go packages using a small
in-process typed importer for known Gin/Core/serializer contracts. It tests
both positive and negative fixtures without network, database or Docker.
Negative tests assert the specific diagnostic, rather than accepting an
unrelated syntax/type/import error. The real source test uses actual types,
not the fixture stubs. Request-origin and one-hop/local helper analysis is
bounded; this is not a whole-program taint-analysis or a general compiler.
Additional interprocedural shapes should be covered by named fixtures when
encountered. Actual middleware chains, authorization policy and HTTP
serialization still require bootstrap and characterization tests.

The type checks require the project's existing Go module dependencies in the
local cache (GOPROXY and GOSUMDB are disabled for architecture test loading).
They perform no live network or database operations.

Run locally:

```bash
go test -tags='go_json nomsgpack development' ./pkg/adapter/restful/gin \
  -run '^TestREST(ArchitectureFixtures|ResourceArchitecture)$' -count=1
go test -tags='go_json nomsgpack production' ./pkg/adapter/restful/gin \
  -run '^TestREST(ArchitectureFixtures|ResourceArchitecture)$' -count=1
```

Run affected HTTP/Resource characterizations (e.g. authority, payment-link,
repayment-batch projection tests) before each logical commit. At the final
HEAD run the complete verification workflow above.

### Before implementation

- [ ] Read this document and relevant tracked `doc/ai/README.md` rules.
- [ ] Identify the existing registered endpoint, exact permission/ownership,
  transport validation, status/error and JSON schemas.
- [ ] Identify the designated handler, `serdser.go`, `error.go` and
  `swagger_schema.go`; do not introduce a new compatibility layer or endpoint
  merely to reorganize code.
- [ ] Capture baseline routes, middleware and Swagger for structural API work.

### Before commit

- [ ] Verify no direct HTTP binding to Core, inline DTO or UseCase input,
  misplaced mapper or specialized error constructor.
- [ ] Verify the mapper has no UseCase/repository/remote collaborator calls.
- [ ] Verify nil/empty, optional values, numeric precision, UUIDs, timestamps
  and public error contracts are unchanged.
- [ ] Verify endpoint registration, middleware, authentication, ownership
  and permission checks are unchanged under both build profiles.
- [ ] Run architecture fixtures/checks and relevant isolated characterization
  tests; regenerate Swagger and compare semantically.
- [ ] Run `make test-all` once after the complete implementation and the
  remaining required isolated E2E, Race, builds, vet and graphify checks.

## Typed request construction and nested binding

`TestRESTArchitectureFixtures` (typed subtests) reproduces these rules on valid,
independently type-checked Go fixtures. `TestRESTResourceArchitecture` applies
both rules to all discovered Resource packages under Development and Production,
using shared `go/types` information for each profile.

**UseCase Input construction:** composite literals, `new`, and explicit `var`
construction/field mapping belong in `serdser.go`, even when the input type is
an alias or its name does not end in `Input` (the resolved UseCase signature
identifies data arguments). A handler may hold a complete mapper result, with
inferred or explicit variable type, but must not construct/map its fields.
A zero-valued declared input passed to Core is construction. A variable that
is only a temporary or a UseCase output, scalar, or dependency/wiring bundle
is not an input construction. Diagnostics: `inline UseCase input construction`.

```go
// Incorrect in create.go:
var input agreementuc.CreateTemplateInput
input.Name = req.Name
// ... pass input to the UseCase

// Correct in create.go:
input, ok := toCreateTemplateInput(c)
if !ok {
    return
}
// serdser.go owns construction, validation and explicit mapping.
```

**Nested HTTP binding:** request binding must not populate a Core entity,
UseCase input, repository/external DTO or generated Proto, either directly or
through any reachable bindable named/embedded field, pointer, slice, array,
map or nested struct. Independent transport records are allowed. The analyzer
tracks resolved types (including aliases, defined types and instantiations),
visits each type once per bind target and handles recursive DTOs without
re-entering cycles. This is a bounded typed check, not whole-program taint
analysis. Diagnostic: `direct binding to Core`.

```go
// Incorrect: JSON/query/header input reaches an internal record.
type createRequest struct {
    Payload *agreementuc.MerchantTermsProposal `json:"payload"`
}

// Correct: declare an independent DTO and explicitly map it in serdser.go.
type merchantTermsRequest struct {
    PlanIDs []model.FinancingPlanID `json:"plan_ids"`
    Channels []model.PurchaseChannel `json:"purchase_channels"`
    CommissionMinBPS *model.RateBPS `json:"commission_min_bps,omitempty"`
    CommissionMaxBPS *model.RateBPS `json:"commission_max_bps,omitempty"`
}
type createRequest struct {
    Payload *merchantTermsRequest `json:"payload"`
}
```

The check is binding-specific: ordinary unexported fields cannot be populated;
embedded fields can promote visible fields. `json:"-"` excludes only JSON,
`form:"-"` only query/form, `header:"-"` only header, and `uri:"-"` only URI.
An unspecified/dynamic binding mode is conservatively checked; a JSON-only
ignore never authorizes other modes. Output-only DTOs and schema-only types are
not binding targets. Scalar named types, enum, UUID, `time.Time`,
`json.RawMessage` and opaque model scalar structs with no exported record fields
and a correctly typed text decoder preserve their existing representation.
A custom JSON decoder alone does **not** make an entity safe to bind.

The specific `model.SigningScope` legal value object is accepted only for its
existing JSON decoder (`UnmarshalJSON([]byte) error`): it is deliberately not a
persisted entity, and its codec rejects nonobjects, duplicate and unsupported
scope keys. Do not copy or relax that existing legal contract merely to replace
a type name. Other bind modes (query/header/URI) are not exempt. Fixtures check
that a different model entity with custom JSON decoder is still rejected;
`TestSigningScopeRequestPreservesStrictCodec` verifies the actual production
codec through Gin. `TestMerchantTermsRequestPreservesBindingContract`,
`TestFinancingScheduleRequestPreservesBindingContract`, and
`TestCommercialTermsRequestPreservesStrictBindingContract` compare old and new
nested request binding and explicit projection, including null/empty values,
invalid fields, exact integer precision and strict JSON where previously used.
Public Swagger names remain unchanged; use `make swagger` to verify its
tracked files have zero diff.
