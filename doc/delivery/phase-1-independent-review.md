# Phase 1 Independent Review — Fixes

**Branch:** `feat/person-shared-credit-v1-20261124` (tip, not `ec9e0f9`)  
**Date:** 2026-12-08  
**Persian:** [`phase-1-independent-review.fa.md`](phase-1-independent-review.fa.md)  
**Scope:** P1-01 … P1-07 only. Phase 2 review not started.

## Summary

All seven findings were **validated against current source** and addressed on
the latest branch tip. No Phase 7 / dual-read / backfill work.

Product decision confirmed: for `checkout` and `customer_financing_fee`, the order is `credit_owner → credit_group → merchant_profile → global`. Priority only orders assignments in the same scope and subject.

---

## P1-01 — Scope Precedence & Priority Resolution

| | |
| --- | --- |
| **Valid?** | **Yes** |
| **Root cause** | `collectMatches` merged all scopes then sorted by priority; activation only conflict-checked inside one partition → configurable states could `ErrConflict` at runtime across scopes. |
| **Fix** | Code-owned `Family.ScopePrecedence`. `Snapshot.Select` walks precedence; priority compared only inside a scope. Caller scope order is irrelevant. `deny_overrides` still honors Deny from lower scopes. Composition-aware activation conflict (`collect_matches` allows equal priorities). |
| **Files** | `dynamicpolicy/registry.go`, `resolver.go`, `scope_precedence_test.go`; Family defs for initial credit / checkout / fee / commission / settlement; `doc/architecture/policy-maker.md` |
| **Tests** | `TestSelect_FirstMatchUsesScopePrecedenceNotPriorityAcrossScopes`, deny lower-scope, in-scope conflict |
| **Architecture** | Scope and Priority are independent. Admin reorders only inside a partition. Family developer owns precedence. |

## P1-02 — Historical Evaluator Versioning

| | |
| --- | --- |
| **Valid?** | **Yes** |
| **Root cause** | Registry keyed only by Family Code; Historical compared published versions to the **current** Family. |
| **Fix** | `EvaluatorKey{Code,SchemaVersion,EvaluatorVersion}`; `NewRegistryWithHistorical`; `Registry.Evaluator` for replay; `Family()` remains current-only (cannot activate obsolete evaluators). `Runtime.Historical` and `NewSnapshot` use Evaluator lookup. No silent fallback to current evaluator or compiled catalog. |
| **Files** | `registry.go`, `registry_historical_test.go`, `runtime.go`, `resolver.go` |
| **Tests** | `TestRegistry_HistoricalEvaluatorKeepsV1WhileCurrentIsV2` |
| **Architecture** | Identity of evaluator is Family + SchemaVersion + EvaluatorVersion. Unknown evaluator → operational fail-closed. |

## P1-03 — Complete Runtime Composition

| | |
| --- | --- |
| **Valid?** | **Yes** |
| **Root cause** | Snapshot had all strategies; Runtime only returned one candidate via `ResolveFamily`. |
| **Fix** | `Runtime.Select` end-to-end; `Resolve` wraps exclusive selection. Priority conflict validation skips for `collect_matches`. Composition remains Family-developer-owned. |
| **Files** | `runtime.go`, `capacity.go` (conflict helper), composition docs |
| **Note** | No registered Family uses `collect_matches` / `deny_overrides` yet; strategies remain available for reviewed integrations. Existing Family behaviour unchanged. |

## P1-04 — Real Policy Simulation

| | |
| --- | --- |
| **Valid?** | **Yes** |
| **Root cause** | `Simulate` only validated one hypothetical configuration in isolation. |
| **Fix** | Kept configuration dry-run as `Simulate` (validation). Added `SimulateRuntime` + HTTP `POST …/simulate-runtime` overlaying optional draft onto durable candidates via production `Snapshot.Select` (no writes, no cache mutation, no FC / Decision / Assignment). |
| **Files** | `simulation_runtime.go`, `policymanagementrs/resource.go`, swagger, permission catalog |
| **Architecture** | Validation ≠ Simulation. Simulation reuses production Resolver/Evaluator. |

## P1-05 — Candidate Capacity Validation

| | |
| --- | --- |
| **Valid?** | **Yes** |
| **Root cause** | Runtime capped at 1000; activation did not. |
| **Fix** | Shared `dynamicpolicy.MaxCandidatesPerPartition`. `CountOverlappingCandidates` under family fence on Activate (includes scheduled overlaps; expired/closed do not count). Runtime still fails closed; no silent truncation. Limit not raised. |
| **Files** | `capacity.go` (dynamicpolicy + UC), `managed_policyrp.go`, `managedpolicyrp/repo.go`, Activate path |
| **Tests** | Capacity boundary coverage in UC / repo paths; load profile still exercises ≤1000 |

## P1-06 — Database Invariants

| | |
| --- | --- |
| **Valid?** | **Yes** |
| **Root cause** | Denormalized assignment identity not fully constrained; expiration could theoretically reopen; insert guard initially used BEFORE INSERT which could not see sibling CTE version rows. |
| **Fix** | Split triggers: `guard_policy_assignment_update` (BEFORE UPDATE — immutable identity; expiration-only shorten); `guard_policy_assignment_insert` (CONSTRAINT TRIGGER AFTER INSERT DEFERRABLE INITIALLY DEFERRED — published version + denormalized identity alignment, visible after CTE peers); `guard_policy_family_revision_update` (monotonic revision). Registered in `invariants` with EXECUTE grants. Schema hash / privilege fingerprints updated (`3244…` → `d9cc…` after trigger split). Denormalized columns retained for historical query shape. |
| **Files** | `migrationsrp/000_schema.sql`, `migrationsrp/settler.go`, `invariants/registry.go`, `invariants/registry_test.go`, `invariants/privilege_registry.go` |
| **Tables** | `policy_assignments`, `policy_family_revisions`, `policy_versions` (via join in insert guard) |
| **Architecture** | DB enforces critical write invariants; composition/precedence stay in app. |

## P1-07 — Decision Evidence

| | |
| --- | --- |
| **Valid?** | **Yes** |
| **Root cause** | Evidence stored policy id/version but not selection provenance. |
| **Fix** | Checkout, fixed credit, and collections entry/recovery carry real provenance from the policy selection that governed the business operation. Checkout captures fee selections including zero and the frozen collections assignment. Historical Decisions copy immutable origin evidence. `RuleVersion` is the evaluator version, not the configuration version. The legacy fabricated-candidate helper is removed. |
| **Files** | `policymanagementuc/evidence.go`, policy family resolution helpers, `decisionuc/create.go`, `decisionuc/installments.go`, `customercredituc/credit_request.go`, `collectionsuc/assess.go`, `managedpolicyrp/repo.go`. |
| **Verification** | Checkout entry-point unit tests compare persisted evidence to actual assignment IDs for approved and denied decisions. PostgreSQL verifies that historical evidence preserves the original assignment after replacement and rolls back atomically with the Decision. |

---

## Architecture decisions

1. Scope precedence is Family developer-owned; never Admin.
2. Priority never crosses scopes.
3. Historical evaluators are registry-resident, not Admin-selectable for new work.
4. Capacity is a single shared constant enforced at write and read.
5. Simulation runtime is a read-only use of the production selector.
6. Assignment insert identity checks are deferred to commit so same-transaction CTE seeds remain valid; updates stay BEFORE for immutability.
7. Provisional precedence for checkout/fee: `credit_owner → credit_group → merchant_profile → global` (needs product confirmation on merchant vs group).

## Performance (microbench, this host)

In-memory `BenchmarkResolveFirstMatch` / `BenchmarkSelectCollectMatches` (not Production capacity claims):

| Case | p99 (approx) |
| --- | --- |
| first_match, 10 candidates/scope | ~22 µs |
| first_match, 100 | ~111 µs |
| first_match, 1000 | ~1.1 ms |
| collect_matches, 10 | ~39 µs |
| collect_matches, 1000 | ~3.1 ms |

p99 stays under the 5 ms in-memory evaluator target for first_match at full partition size on this laptop. Full 1M-member / sustained 10k–30k rpm soak was not re-run in this pass (environment: single-node Docker Postgres for IT; no long soak).

## Verification (this pass)

| Check | Result |
| --- | --- |
| `gofmt` on touched Go | Done |
| `make build-development` | **PASS** |
| `make build-production` | **PASS** |
| `make test-all` | **PASS** — 3450 tests, 4 skipped (Gotenberg PDF unavailable); integration Postgres ran |
| Race (`dynamicpolicy/...`, `policymanagementuc`) | **PASS** |
| Schema fingerprint / privilege registry unit | **PASS** |
| Focused IT (privileges, migrator drift, LoadProfile, bootstrap DB fail-closed) | **PASS** |
| Microbench Resolve/Select | Ran (see above) |
| `graphify update .` | Ran after code changes |

## Remaining / non-blocking

1. Confirm `merchant_profile` vs `credit_group` precedence for checkout + fee.
2. Optional soak: capacity-at-activate concurrency + Policy Maker load re-measure after precedence change.
3. Do **not** start Phase 2 independent review until this pass is re-reviewed.

No commit / push (per instruction).
