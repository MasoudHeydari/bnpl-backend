# Phase 1 independent review: remediation

Base: `a3998e1c3d0d95cba2bc99f8b493b6b1f8015549` on
`feat/person-shared-credit-v1-20261124`. This is a pre-release Policy Maker
change, not a Phase 2 review or a deployment. The later phases remain in the
branch. Financial Core remains the only source of truth for money movement.

| Finding | Original gap | Change and primary files | Acceptance evidence |
|---|---|---|---|
| P1-01 | Verified family precedence was documented as provisional; duplicate scope subjects could make the result depend on input order. | Final checkout and customer-fee order: owner, group, merchant, global. Reject conflicting subjects before query or resolution; identical scopes are harmless. Priority stays inside one partition. Existing eligibility, agreement, plan and affordability gates are separate. `dynamicpolicy/resolver.go`, `policymanagementuc/runtime.go`, `doc/architecture/policy-maker.md`. | Resolver scope/trace tests incl. reversed scope order, conflicting subjects in both orders, and lower-scope denial. Financing-plan tests verify eligibility and explicit partial-financing handling. |
| P1-02 | Registry knew old identities, but a current constructor could still run the algorithm. Managed checkout replay lacked the original plan binding. | Typed dispatch by family/schema/evaluator, including ranked runtime assignment, replay, and simulation. Checkout replay uses stored allocation, immutable published plan and frozen business rule. Unknown versions fail closed. See `dynamicpolicy/evaluator.go`, `policymanagementuc/{evaluator,checkout_history,simulation}.go`, and the evaluator rollout guide. | `TestManagedCollectionsExecutesExactCurrentAndHistoricalAlgorithms`, PostgreSQL `TestPostgreSQLPolicyMaker_VersionedCollectionsExecution`, and historical checkout version tests. |
| P1-03 | The composition-aware engine existed, but global-only helper and composition lifecycle proof were incomplete. | Remove the unused global-only snapshot resolver; preserve general `Select`, all matches and denial provenance. Effect classification uses the selected candidate's exact version rather than today's family. `dynamicpolicy/resolver.go`, existing runtime, activation/reorder paths. | PostgreSQL `TestPostgreSQLPolicyMaker_CompositionRuntimeSimulationAndReorder` runs all three strategies, priority collisions, reorder and live/simulation agreement. |
| P1-04 | Every unselected candidate appeared shadowed; multi-result had no evaluator output; reads lacked a common family fence. | Shared production trace, candidate-specific output, real conflict IDs, bounded snapshot read under shared family fence, and validated hypothetical partition/priority/capacity. Does not write decisions or populate runtime cache. Existing endpoint and Swagger updated. `policymanagementuc/simulation_runtime.go`, `policymanagementrs/resource.go`, `gen/swagger`. | PostgreSQL composition and HTTP tests, plus resolver applicability/conflict tests. Snapshot is not an unlimited report of expired historical rows. |
| P1-05 | Write checks counted overlapping intervals; Runtime counted nonoverlapping future intervals too. | Bounded SQL count uses the same candidate predicate as Runtime; checks run under the exclusive family fence. Reorder checks final occupancy after closing originals. Overflow still fails closed. `capacity.go`, `reorder.go`, `managedpolicyrp/repo.go`. | PostgreSQL tests cover 999/1000/1001, future intervals, concurrent activation, expiration, full-partition reorder, rollback and cache refresh. |
| P1-06 | Repository-side revision bumps did not prevent managed writes outside the expected path from bypassing cache invalidation. | Managed effective mutations atomically increment the revision via an owner-bound trigger. The Runtime role can read but cannot write revision directly. Registry pins trigger/function/ACL; lock order and deferred references preserved. `000_schema.sql`, `invariants`, `migrationsrp/settler.go`. | Real-role PostgreSQL invariant and privilege tests incl. direct permitted changes, deferred rollback, contention, and legacy/no-op behavior. No existing database was reset or migrated. |
| P1-07 | Business paths fabricated policy evidence from references without the evaluated assignment. | Carry actual selection and contributing families through decision creation and use immutable originating evidence on historical processing. Save in the same transaction; record actual evaluator version separately from configuration version. `policymanagementuc/evidence.go`, `decisionuc`, `customercredituc`, and `collectionsuc`. | Evidence unit tests inspect selected/denying IDs, provenance, source version and timestamps; PostgreSQL evidence test checks original assignment after replacement and atomic rollback. |

## Validation and release boundary

Verification results follow below. Tests use synthetic inputs and disposable
loopback PostgreSQL, never a production environment. An operations rehearsal
on real development/release infrastructure is separate. The 5 ms target is
for in-memory evaluation, not the PostgreSQL or HTTP endpoint. Test host
measurements do not establish production capacity.

- PostgreSQL runtime load, 1 million seeded members: 20,000 completed
  requests, no errors; measured 10,001 and 30,001 requests/minute. Response
  p99 162.11 ms and 211.13 ms, respectively. See the before/after discussion
  in `doc/architecture/policy-maker-performance.md`. This was not an HTTP
  load test; the administrative HTTP route was exercised functionally.
- Deployment and first live operation with a real Financial Core were not
  attempted. Existing development databases with the old baseline checksum
  are not reset, migrated or overwritten by this change.
- Both `make build-development` and `make build-production` passed.
  `make test-all` using the isolated PostgreSQL fixture and an always-on
  test trace sampler: 3,265 passed / 1 skipped in the normal phase, and
  3,467 passed / 4 skipped in the integration phase; the phases overlap.
- Skips: `TestGenerateAgreementVisualPersianPDF` (both phases),
  `TestGotenbergIntegration_PersianMultiPage`,
  `TestGotenbergIntegration_RejectsExternalResourceFetch`, and
  `TestGotenbergIntegration_Timeout`. Gotenberg was not running locally.
- Race Detector: 997 tests and subtests passed across 30 packages after
  rerunning the affected policy suite with the explicit typed unsupported-
  evaluator assertion. No individual test was skipped in that scope;
  the load profile ran separately, not under Race Detector.
- Microbenchmarks: 0.329 ms / 1.109 ms p99 for first/collect on the repeat at
  1,000 candidates per scope. The previous run yielded 4.624 / 9.221 ms,
  so the 5 ms target is not a consistent assertion under host contention.
- Full-repository lint is not green; the unchanged baseline itself produced
  2,080 findings with golangci-lint v2.12.2. This was not treated as passing.
