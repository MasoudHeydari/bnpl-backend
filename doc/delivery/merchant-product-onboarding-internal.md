# Merchant Product Onboarding: architecture correction and verification

## Scope and candidate

Local correction on branch `feat/person-shared-credit-v1-20261124`, on reviewed baseline `6d2e778459673851266796b20530e460e48ec8e0`. It is not a new roadmap phase. The candidate is the working tree including tracked, staged-by-owner, and untracked source changes. The implementation session does not update the index, commits, remotes, or deployment.

## Findings and changes

| Finding | Original behavior | Correction and review anchors |
| --- | --- | --- |
| MO-01 Identity ownership | Participation and Eligibility treated the authenticated Identity subject as the external merchant; terminal authentication performed the reverse conversion. | `pkg/core/model/subject.go` no longer exports either merchant or CRS conversion. Participation and Eligibility use `permission.MerchantWorkspace`; terminal adapter uses the authorized terminal principal and its operation grants. Audit actors remain actual subjects or terminals as appropriate. Customer lookup by the same Identity subject is preserved. |
| MO-02 Merchant profile | No independent Identity reference on the profile. | `merchant_profiles.id` remains BNPL-owned and `external_merchant_id` remains Merchant Service-owned and unique. `external_subject_id` is nullable and uses existing `model.ExternalSubjectID`. Schema and Postgres read projection reflect it. Non-null zero UUID is rejected; no writes, backfill, alternate mapping or inferred cardinality. |
| MO-03 Workspace | Merchant Participation and Eligibility trusted the subject instead of checking the selected workspace. | Existing authenticated actor, operation permission and validated Workspace compose the boundary. Merchant-wide reads, writes and status require `ALL_OUTLETS`; restricted discovery reveals only general catalog data. Explicit admin proxy validates its own grant and target. Authorization occurs before receipt replay. |
| MO-04 Catalog | First-time merchant without profile could not select otherwise applicable published offers for an initial application. | Catalog discovery works before enrollment in a read-only snapshot. `selectable_for_initial_participation` differs from `requestable` for eligibility on an existing profile. Approval binds the exact published version; enabled is a local financing/catalog fact, not outlet availability, settlement readiness or authorization to sell. Neither catalog creates a profile nor calls external services. |
| MO-05 Ingress | Gateway already required JWT for merchant paths but Gin had exceptions to requiring Workspace. | Gin routes now require Workspace. Both existing Envoy configurations validate JWT and strip inbound internal headers; their generated snapshots are unchanged. Public Payment Link resolution, authenticated continuation and terminal partner routes retain separate boundaries. Production trusted Workspace Resolver and private upstream ingress are not verified. |
| MO-06 Initial outlet | Submission and approval without an outlet needed regression evidence independent of activation. | Preserved the lifecycle. PostgreSQL fixture covers no outlet at submission/approval, no automatic outlet, no activation without a valid selling outlet, and valid activation with governing agreement. Activation does not grant financing or purchase channels. |
| MO-07 Status | Frontend lacked one consistent enrollment summary. | `GET /api/v1/merchant/participation/status` gives one read-only repeatable snapshot of current request, profile, agreement, exact-version eligibility, channels, outlet and blockers. No new table or state machine. HTTP 200 for unregistered merchants. Next actions do not substitute for operation permissions. |
| MO-08 Integration docs | Active guides contradicted ownership and used obsolete terminal routes. | Updated architecture, merchant/terminal integration, frontend, and coordination guides. Preserved historical documents as such, JWT `sub`, and external protocol fields. No external communications. |

## Identifier invariants

Ownership checks covered domain types, use cases, repository projections, schema and
foreign keys, command receipts, permissions, REST, gRPC/event edges, audit evidence
and fixtures. Internal relationships use BNPL keys when the profile exists.
Pre-profile participation, external integration projections and compound integrity
checks legitimately retain external references. A matching UUID value is not a
mapping. `external_` is documented in [architecture](../architecture.md).
`AGENTS.md` and `.cursor/rules/` were not edited.

## HTTP example

Before enrollment: HTTP 200 with `participation.exists=false`,
`merchant_profile.exists=false`, empty eligibility lists and
`readiness.settlement_readiness="unknown"`. Blockers include
`PARTICIPATION_NOT_SUBMITTED` and `SETTLEMENT_READINESS_UNCONFIRMED`.
An approved request and a signed agreement can coexist with local unready state
due to absent eligibility or a selling outlet.

## Verification

- Working tree based on `6d2e778459673851266796b20530e460e48ec8e0`; test source manifest `9a7a468b1bca0d929141848f48ce09e75705d0cf98c68c1b07dd66c518271c9a` matched before and after the full suite. The staged snapshot is not the tested candidate.
- `make test-all` exited 0: 3,622 unit and 3,935 integration passes (PostgreSQL and real Gotenberg); no failures. Two opt-in load tests were skipped: `TestPhase3EffectiveAgreementReadLoad` and `TestPostgreSQLPhase2CreditReadLoad`.
- Local E2E: 134 passes, no skips or failures. The E2E run used the noop renderer; real rendering was checked separately in integration. Both development and production-tagged builds passed, and Swagger generation/contract checks passed.
- The focused PostgreSQL Race selection passed 86 test/subtest records before subsequent Swagger/comment changes and one test assertion type check. It covered the Gin status endpoint and outlet-free participation.
- Envoy 1.40.2 validated both existing snapshots; the isolated smoke check returned HTTP 200 on health and HTTP 401 on all 20 absent/invalid JWT requests. Positive authorization through a trusted deployed Workspace Resolver was not verified. The obsolete direct-to-app terminal smoke wrapper was not used.
- Full tagged lint reported 1,824 diagnostics versus 1,913 at the baseline: 0 new and 89 removed after comparing normalized file paths, rule, message and source. Repository lint still exits 1 because inherited diagnostics remain.
- The initial schema guard correctly rejected the changed baseline. All four canonical pins were then synchronized without weakening the guard; the complete suite above is the post-fix result.

## Production blockers

Authoritative Merchant–Identity mapping, settlement readiness before submission
and applicable origination, signing authority, reference versioning/events, and
deployed trusted workspace propagation still need their respective owners.
Commercial ACTIVE is not settlement readiness. No fake verified flag or
identity fallback was added. This report does not certify external integration or
production readiness.
