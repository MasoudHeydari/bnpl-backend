# Merchant Product Onboarding Stage 2: Outlet-based Payment Link

State: Stage 2 implemented and verified locally. Independent acceptance, production
readiness and external Merchant/Financial Core integration are not claimed.
Stage 3 is out of scope and was not started.

## Impact analysis

The old standalone Presence mixed external identifier ownership with link
attribution. Active changes cover Merchant and Outlet references, Payment
Link issue/resolve/lifecycle, exact Checkout source and first commitment,
PostgreSQL constraints and admission/reference fences, REST/Swagger,
fixtures and active coordination docs. Physical/virtual capabilities owned
by Outlet remain legitimate. Historical review reports and accounting
facts are not rewritten. Settlement readiness and signing authority
remain separate. No novel external Proto or Gateway claim was introduced.

## Acceptance matrix

| Requirement | Local candidate | Evidence or open gate |
| --- | --- | --- |
| PL-01, PL-10 | Runtime independent Presence path disconnected; historical proposal has no operative role. | The inactive standalone models, clients, repository and generated mocks were removed from the tested copy. The historical proposal is marked obsolete and is not generated or implemented. |
| PL-02, PL-03 | Internal outlet binding; compound ownership FKs; same outlet for every source version. Public request uses external outlet ID. | Disposable PostgreSQL applied the schema and verified two roots per outlet, rejection of wrong profile and cross-outlet rotation, legal rotation and immutable source. |
| PL-04, PL-05 | Independent outlet sales capability for Payment Link; version floors separate Merchant and Outlet, use current facts for new mutations. | Focused rule and reference tests plus final PostgreSQL concurrency verification. No distributed atomicity claim. |
| PL-06, PL-07, PL-08 | Historical ownership, exact source version, root-scoped checkout identity, current Workspace scope and bounded token replay retained. | The real HTTP E2E accepted both products; verify final PostgreSQL concurrency and full regression separately. |
| PL-09 | Public resolve, authenticated continuation and rate-limit architecture retained. | Native Redis and Envoy validation passed in isolated fixtures; no deployment or throughput claim. |
| PL-11, PL-12 | Repository tests and architecture/coordination docs updated in candidate. | Final manifest, builds, unit, integration, Race, E2E and normalized lint are recorded below. |

The supplied stage brief states the accepted Merchant business meaning.
The two exact upstream supporting files were not present in the local
project search. Their contents and the production contract are not claimed.

## Verified local evidence

- Baseline is Stage 1 commit `5a18125aaeee1eda755d29920447008e3c7bc29e` on
  `feat/person-shared-credit-v1-20261124`.
- Exact cleaned candidate: `make test-e2e` passed **134** test/subtest records
  (no skips or failures). Real Gin and disposable PostgreSQL exercised
  installment and monthly Payment Link sessions, authenticated continuation,
  immutable historical source through rotation, automatic completion and
  merchant sales, with synthetic financial responses. Production provider
  settlement and deployment were not exercised.
- Native Redis 7.4.2 on loopback: two clients shared 25 increments, the
  original 5-second window was not extended and the next window reset to 1.
- Envoy 1.40.2 validated both existing deployment configurations offline
  with synthetic certificate/proof values. This does not certify external
  workspace propagation, traffic volume, or the real gateway topology.

- Full `make test-all` exited 0: **3,628** unit passes and **3,942**
  integration passes. Two opt-in load tests were skipped:
  `TestPhase3EffectiveAgreementReadLoad` and `TestPostgreSQLPhase2CreditReadLoad`.
- PostgreSQL Race selection passed **29** records including source- and
  parent-fence concurrency, issuance replay, projection invalidation versus
  exact historical reads, and merchant/outlet link rotation invariants.

- Development and production-tagged builds both exited 0.
- Test source manifest:
  `f7825367b10e98a1b958bf2b4ef7f3baa574de2888e0cf219a1e4cc18a8c6582`.
  The final source recheck matches the initial manifest after excluding two
  ignored workload-result outputs created by the suite. Local environment
  files and result outputs are not part of the transfer.

- Full tagged lint on the same path and unchanged configuration found
  **1,808** existing items vs **1,911** on Stage 1. Normalized comparison
  showed **0 added, 103 removed**. Global lint still exits 1 on existing
  findings; no checks, asserts or suppressions were relaxed.
