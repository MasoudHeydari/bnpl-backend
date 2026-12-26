# Phase 4 independent review: local verification report

## Closure decision

**APPROVED IN REDUCED SCOPE** by the Product Owner for the main purchase flow, Merchant Commission, Customer Financing Fee and Merchant Settlement. Baseline: `6339031891cd25b2f3e92c0f2d6a6fba7bc23945`. This is not Production Readiness or external acceptance. Earlier sections describe historical findings, proof and disposition before scope was reduced.

| Finding | Closure disposition |
| --- | --- |
| P4-R01 | Approved |
| P4-R02 | Approved |
| P4-R03 | Approved within current scope |
| P4-R04 | Deferred capability; previous fix retained |
| P4-R05 | Deferred |
| P4-R06 | Deferred; refund eligibility not finalized |
| P4-R07 | Deferred; external recovery contract pending |
| P4-R08 | Deferred; required before refund activation |

The existing cancellation endpoint keeps ownership checks and exact replay. A new request for an active owned contract returns the existing service-unavailable error (HTTP 503) before write, audit, Saga creation or financial calls. Runtime retry settings do not enable initiation. The TODO requires an authoritative Financial Core cancellation and entitlement reversal contract and review of settlement, commission, refund, recovery and credit exposure before enabling it. Historical results remain processable; this is not a rollback of prior financial evidence.

The existing settlement job still pays due obligations and reconciles dispatched payouts. It still processes authoritative refund facts already received and can observe previously claimed recoveries; it cannot dispatch a first recovery instruction. Pending unclaimed recovery rows are left untouched. Refund ingress has no default topic or checked-in production binding; do not configure new subscriptions or expose standalone Refund, Recovery or Reversal without approved policy, producer identity, and external contracts. Checkout/offer/payment-pending expiry, valid payment results, payment reconciliation, and customer/business-partner repayments were not gated.

For payout of real funds, [FC-001 through FC-004](../coordination/financial-core/README.md#fc-001) and [FC-009](../coordination/financial-core/README.md#fc-009) are still open where applicable: Option A, recognition time, exact instruction and finality, and authoritative payment result/reconciliation. Settlement-related manual review and monitoring remain rollout gates. Before re-enabling deferred capabilities, reopen P4-R04 through P4-R08 and validate [FC-005](../coordination/financial-core/README.md#fc-005), [FC-006](../coordination/financial-core/README.md#fc-006) and [FC-008](../coordination/financial-core/README.md#fc-008), including refund eligibility, reversal/recovery coverage and no double financial effects.

### Verification of the reduced-scope change
- `gofmt`, `git diff --check`, generated Swagger and both Development/Production builds passed.
- `make test-all` passed against disposable PostgreSQL 18.7: 3,440 unit and 3,717 integration tests/subtests passed; 1 unit and 6 integration cases skipped (renderer unavailable at the default local URL, and opt-in load cases). No production database or real financial provider was used.
- Focused PostgreSQL runs passed: owned active cancellation is rejected with no provider call or status change; historical exact replay and late authoritative refund still work, and observation-only processing leaves an unclaimed recovery untouched while reconciling a previously attempted one without resending.
- The no-attempt expiry controls passed: `TestPaymentPendingContractSafeToExpire_NoAttemptInitialPaymentIsSafe` and `TestPaymentPendingContractSafeToExpire_NoAttemptMerchantFundingIsUnsafe`.
- Development + integration changed-line lint passed. Full development lint remains non-green for inherited findings (1534 baseline, 1532 current; zero new, 2 removed by source-mapped comparison). No lint or Git Hook was disabled. E2E was not rerun for this closure.
- Local working-tree changes only; staging preserved and no commit, push, or Phase 5 work.

## Historical verification and findings

**Follow-up candidate `b5454657`: local verification complete with a formatting-only working-tree correction. Not independently approved and not released.** The previously tested candidate's evidence below is historical. The independent review returned P4-R01–P4-R05; neither this follow-up nor final Phase 4 acceptance is closed. Financial Core coordination remains [proposed or pending](../coordination/financial-core/README.md#fc-003).

Baseline: `90983b6c`. This report records local evidence, not a release or independent approval. The code review and implementation evidence below do not substitute for independent approval and external acceptance. No production service was changed or tested. Staging is preserved; no commit or push, and no Phase 5 review.

## Independent-review findings on `da149ab2`

These findings were validated against the local branch. The targeted results below do not represent the final candidate's complete suite.

| Finding | Root cause and implemented change | Targeted evidence and remaining gate |
| --- | --- | --- |
| P4-R01 · Critical | Persisting `sent` before RPC left a crash-before-send instruction eligible for lookup only. The existing scheduled reconciliation now restores the frozen request, and uses the exact original key, source, amounts and due date only after explicit fenced absence or certified exact replay. The local attempt fence protects stale acknowledgments without discarding fully matched authoritative results. Unknown results preserve the obligation; explicit payload conflict or repeated unresolved lookup escalates to review without a new payment. Independent records continue after record-specific errors. Source: `merchantsettlementuc/process.go`, settlement external port, installment repository and job reporting. | Disposable PostgreSQL and stateful FC substitute exercise crash before RPC, lost response, restart, stale ACK and fair batch behavior. Real adapter does not certify replay/absence; contracts [FC-003](../coordination/financial-core/README.md#fc-003), [FC-004](../coordination/financial-core/README.md#fc-004), [INFRA-004](../coordination/infrastructure/README.md#infra-004), [BNPL-OPS-004](../coordination/bnpl-operations/README.md#bnpl-ops-004) remain open. |
| P4-R02 · Critical | Activation inserted a completed zero-net plan where PostgreSQL required a pending insert. Create the pending plan, record every frozen zero share, and complete atomically. A zero share generates no FC transfer or synthetic payout timestamp. Source: `merchantsettlementuc/activation.go`, fee-aware activation and zero-amount integration tests. | Real PostgreSQL covered 100% commission, multiple shares, one minor unit, rollback, retry, duplicate activation and preservation of totals. This is BNPL local proof, not actual Financial Core acceptance [FC-001](../coordination/financial-core/README.md#fc-001). |
| P4-R03 · Critical | The prior total check ignored status-only obligation changes. Canonical deferred guards now reconcile final commercial totals, failed residual, completion, identity and recoverable amounts against financial evidence. The failed obligation's database-owned revision attribution prevents counting it twice after refund. Read-only API distinguishes scheduled, unresolved, authoritative paid and residual, using the same authorization and snapshot. Source: canonical schema, migration fingerprint, invariant/privilege registry, `merchantsettlementuc/reader.go`, REST serializers and generated Swagger. | Real restricted PostgreSQL Runtime-role and registry tests passed on targeted runs. Recovery finality and replacement acceptance remain [FC-004](../coordination/financial-core/README.md#fc-004) and [FC-005](../coordination/financial-core/README.md#fc-005). UI semantics are documented in [FRONTEND-002](../coordination/frontend/README.md#frontend-002). |
| P4-R04 · High | Refund processing inferred commercial cancellation from a financial plan status which legitimately remains completed after full payout. Separate contract disposition from the historical payout and preserve immutable success. Late confirmed refunds remain recorded and await economic coverage where no FC contract settles it. Source: cancellation/recovery/refund use cases and saga PostgreSQL test. | Real PostgreSQL and actual cancellation saga exercised external timeout in the substitute, exact replay after restart, duplicate cancellation and late confirmed refund without recreating financial operations. See [FC-008](../coordination/financial-core/README.md#fc-008), [MERCHANT-005](../coordination/merchant/README.md#merchant-005). |
| P4-R05 · High | Recovery worker and cancellation could start overlapping instructions. Both serialize on existing contract/settlement plan boundaries; persist an exact dispatch claim before RPC and do not resend an ambiguous recovery. Prevent a new overlap without rejecting authoritative results of earlier operations; explicit evidence is required for terminal failed/canceled. Accepted does not reduce the recovery balance. Source: recovery, cancellation, refund and adjustment persistence. | PostgreSQL tested both orderings and uncertain/late recovery. Provider agreement on reversal coverage, finality and no double recovery remains [FC-005](../coordination/financial-core/README.md#fc-005), [FC-008](../coordination/financial-core/README.md#fc-008); manual coverage stays [BNPL-OPS-004](../coordination/bnpl-operations/README.md#bnpl-ops-004). |

Refund Inbox keeps ordered authoritative events durable and logs unsuccessful work. Deployment-grade queue-age, gap, recovery-lag and manual-review alert/SLO acceptance has not been demonstrated. No production payment, reversal or refund was sent.

## Functional verification on `b5454657`

Immutable archive of `b5454657f9203d10aab79ee00d05de208eeea10e`; regression baseline `da149ab2`. Disposable PostgreSQL 18.7 and Gotenberg 8.20.1 bound to loopback, with image defaults. No production configuration or Financial Core connection was used.

| Check | Result |
| --- | --- |
| Development / Production builds | Both exit 0. |
| `make test-all` | Exit 0. Unit: 3,440 passed, 1 skipped (visual PDF). Integration: 3,717 passed, 6 skipped (4 PDF and 2 opt-in load tests). No failures. |
| Targeted PostgreSQL and bootstrap | Exit 0: 557 tests/subtests passed, 1 opt-in agreement load skip. Includes `TestRuntimePhase4FinancialIntegrity`, with a separate authenticated `bnpl` pool, plus the five findings' end-to-end local persistence scenarios. |
| Race detector | Exit 0: 604 tests/subtests passed, 1 opt-in agreement load skip, no race reported. |
| PDF | Three live renderer integration tests and the separate Persian agreement visual test (two subcases) passed and did not skip when given the actual local Gotenberg URL explicitly. They were skipped in `make test-all` because that invocation resolved the default loopback port, not the isolated service's port. |
| Microbenchmarks | Settlement arithmetic 82.25–86.93 ns/op, 24 B/op and 1 alloc/op; read projection 95.40–97.96 ns/op, 0 B/op and 0 alloc/op. Neither is production throughput evidence. |
| Lint | Whole committed candidate: 1,535 vs 1,534 on `da149ab2`, exit 1 on both. Exact path/check/message/source-line mapping isolated one new line-length finding. Split the string literal in `privilege_registry.go` without changing its value; the package unit test and changed-lines Lint reran with exit 0 and no findings. Existing full-repository debt remains. |
| Optional E2E | Compile-only exit 1 on both snapshots with byte-identical diagnostics from old Checkout and reconciliation fixtures. No E2E pass claimed. |

`TestRuntimePhase4FinancialIntegrity` verified the real Runtime privilege gate independently of administrator-backed fixture setup. Financial Core replay, reversal, recovery finality and production rollout are separate open gates; technical/local acceptance is not independent approval. The source-level fix beyond the tested commit is formatting only. No commit or push was made, and the index was kept untouched.

## Decisions and safeguards

- Merchant commission is mandatory at origination. Only an effective, accepted zero-rate policy generates a zero quote. Operational payout gates do not change the quote.
- Gross entitlement, customer financing fee, and net merchant settlement remain different amounts. Integer minor units, basis points, and half-up rounding apply. Option A is a proposed Financial Core contract; do not deduct commission twice or enable sending nonzero fees until the real provider confirms support.
- The accepted agreement, plan version and exact policy-selection evidence travel with the original contract. Historical servicing does not reselect current policy or revive expired credit. A transport acknowledgment or timeout never proves cash moved.
- No production refund allocation rule for customer principal or fees was inferred. The existing customer charge snapshot and BusinessPartner debtor/payer boundary are retained pending the relevant acceptance evidence.

## Finding-by-finding evidence

| Finding | Root cause, impact and local remediation | Evidence and remaining gate |
| --- | --- | --- |
| P4-01 · Critical | Assessment could be disabled before the first entitlement call. Remove the configuration bypass and require a valid quote in the actual origination path. Zero is a durable result, not a fallback. | `merchantsettlementuc/activation.go`, typed config, activation tests. FC Option A is still [FC-001](../coordination/financial-core/README.md#fc-001). |
| P4-02 · High | Lazy activation selection allowed identical purchases to acquire different economic terms on retry. Freeze the quote in the transaction that creates the contract, at both origination entry points; use the existing admission/policy fence. Replay exact historical evaluators. | `contractuc/create_active.go`, `create_payment_pending.go`, `agreement_terms.go`, quote repository and rollback/replay tests. Successful public origination across all three channels is not yet independently proven. [FC-001](../coordination/financial-core/README.md#fc-001). |
| P4-03 · Critical | Merchant funding used local receipt time. Use authoritative immutable `recognized_at` on merchant funding; preserve `PaidAt` on initial payment. Absent or malformed recognition remains unresolved. | Checkout payment port, entitlement proto and adapter, `contractuc/merchant_entitlement.go`, `create_active.go` and Tehran calendar/replay tests. Local gRPC transport test passed against the BNPL stubs; live FC verification open [FC-002](../coordination/financial-core/README.md#fc-002). |
| P4-04 · Critical | Matching only the amount did not bind the result to the original instruction. Validate instruction, attempt, source, key, entitlement, merchant, amount, currency and financial occurrence; keep uncorrelated results unresolved. | `merchantsettlementuc/process.go`, settlement port/adapter/Proto, result mismatch tests. Provider-side proof still [FC-003](../coordination/financial-core/README.md#fc-003), [FC-004](../coordination/financial-core/README.md#fc-004). |
| P4-05 · High | Same-worker re-claim reused process identity. Increment the lease generation and bind local changes to the exact claim; freeze dispatch identity before the external RPC without changing financial idempotency. | Installment SQL, repository, model and same-worker/timeout PostgreSQL scenarios. [FC-003](../coordination/financial-core/README.md#fc-003). |
| P4-06 · Critical | Crash could sever local adjustment from recovery, and acceptance had no durable exact binding. Persist immutable adjustment and recovery intent atomically, dispatch separately, store ACK identity and require exact result evidence before success. | `refund.go`, `recovery.go`, typed adjustment table and repository, recovery ambiguity/replay tests. External recovery status is unconfirmed [FC-005](../coordination/financial-core/README.md#fc-005). |
| P4-07 · Critical | No authoritative production refund ingress. Add versioned Financial Core Kafka adapter and durable deduplicated and ordered local intake. The topic must be explicitly configured and its producer/ACL confirmed. | Bootstrap consumer, `merchantrefund`, `refund_inbox.go`, real PostgreSQL fenced ordering test. No live subscription proved [FC-006](../coordination/financial-core/README.md#fc-006). |
| P4-08 · High | Stale business-update timestamps could keep returning the same first page. Use independent due reconciliation with row claiming and bounded delay; one bad result does not stop the rest. | Reconcile repository, status reader and multi-batch PostgreSQL test. [FC-004](../coordination/financial-core/README.md#fc-004). |
| P4-09 · High | Ambiguous and definitive failures were conflated, blocking refunds or enabling unsafe retry. Ambiguous instructions remain unresolved; only exact non-settlement evidence permits a definitive failure. Residual payable is recorded for review, not silently resent. | `process.go`, refund/cancel and transition tests. Safe new attempt/identity contract pending [FC-004](../coordination/financial-core/README.md#fc-004), [FC-008](../coordination/financial-core/README.md#fc-008). |
| P4-10 · High | Historical records lacked a durable chain from actual resolution to later action. Preserve reply-independent selectors, provenance, immutable financial identities and event/adjustment evidence, referenced by accepted contract association. | Quote/evidence models, typed adjustment storage, original/revised plan API. Test and provider evidence remain distinct [FC-002](../coordination/financial-core/README.md#fc-002), [FC-006](../coordination/financial-core/README.md#fc-006). |
| P4-11 · Critical | Runtime role could reach updates more broadly than the intended repository API. Canonical schema guards protect exact quote/contract/commission/plan links, immutable financial snapshots, allowed state changes and refund/recovery totals. Update schema and privilege/invariant registries together. | `000_schema.sql`, migration/privilege registries, direct Runtime-role integration tests with positive and rejected scenarios. The Runtime test passed on the verified candidate. |

## Additional findings and limits

- Date is a simulation/schedule input, not a settlement assignment condition. Zero-value shares do not generate transfer RPCs. Original and revised amounts, and requested versus authoritative recovery, are shown separately under one read-only database snapshot.
- Refund history is a typed durable record; no general-purpose event store or second ledger. Claim, plan, installment and recovery paths use their intended transaction boundaries. Deadlock absence and scale are not inferred from code inspection or an in-memory race run.
- External team decisions, owners, proposed and existing wire schemas are tracked in [coordination](../coordination/README.md). Live FC support and independent final sign-off are open. Known E2E fixture debt is not a pass.
- Local conventions: all 18 `.cursor/rules/` files and `AGENTS.md` inspected; Graphify used for discovery. Use typed IDs/configuration, constructor injection, exact repository transaction scopes, existing error semantics and generated artifacts from their actual generators. Whole-repo lint and effective source-mapped lint delta must be reported separately.

## Verification on the local candidate

The tracked file list and every tracked file byte matched commit **`83dd99a7`** before this report-only write. The working baseline for the fix and lint comparison was `90983b6c`. Both reports are updated locally; the verification did not change staging, create a commit, push or enter Phase 5.

| Check | Result |
| --- | --- |
| Development and Production builds | Both exit 0. |
| `make test-all` | Exit 0: 3,442 unit tests passed; the integration run counted 3,713 tests, with 3,711 passed and 2 skipped. The skips were the opt-in Phase 2 credit and Phase 3 agreement load tests. |
| Financial behaviors and Runtime privileges | PostgreSQL 18.7 on an isolated loopback container: 23 targeted tests and subtests passed; no failures or skips. This includes quote freeze/rollback, exact prior terms, paid activation, dispatch/lease fencing, 52-record reconciliation rotation, refund/recovery and authoritative result/privilege checks. |
| Go Race Detector | Exit 0 on settlement, contract, PostgreSQL invariants, BusinessPartner repayment and bootstrap: 592 tests/subtests passed, one opt-in load test skipped, no race reported. |
| PDF | Gotenberg 8.20.1 on loopback: all four top-level PDF tests passed, including both visual agreement subcases. |
| Lint | Changed-line development + integration lint exit 0 with zero findings. Full development lint exit 1 with 1,534 inherited findings versus 1,538 on the baseline, 4 removed, **zero new** by per-file, linter, message and mapped source-line comparison. The lint configuration and generated mocks were not manually altered to obtain this result. |
| Calculation benchmark | 102.2–123.1 ns/op, 24 B/op, one allocation per operation for gross/commission/net/share arithmetic on this host. This is not a request throughput or production capacity claim. |
| Optional E2E | Compile-only failed on both the candidate and the baseline with the same diagnostic lines (old checkout fixture API and constructor signatures). No E2E pass is claimed. |

The failed first-candidate dispatch and recovery SQL binds (`42P08`) were corrected and rerun. The runtime catalog test now verifies both named new tables and the exact 82-table count, rather than weakening privilege or integrity checks. The final routine PostgreSQL harness used the isolated image defaults and did not change the production I/O settings.

## Disposition

**Local implementation and verification are ready for independent review. Phase 4 is not approved for production.** Live Financial Core Option A, recognition timestamp, settlement outcome/finality, trusted refund event and authoritative recovery status still require provider confirmation and end-to-end testing. Customer-side refund allocation remains a business decision. Successful first public origination across all three channels was not independently exercised end to end. Per-run operational counters are logged; the full queue-age/recovery-lag monitoring set and the stated 10k/30k requests-per-minute targets were not demonstrated. See the [coordination register](../coordination/README.md) for owned external actions and release gates.
