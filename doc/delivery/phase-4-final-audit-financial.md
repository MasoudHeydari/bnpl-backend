# Phase 4 Final Audit — Commission, Fees, Settlement, BP Repayment

> Historical checkpoint. For the revised Phase 4 semantics, current verification
> and remaining external dependencies, see the
> [Phase 4 independent review](phase-4-independent-review.md) and
> [coordination register](../coordination/README.md).

Scope: Final Audit sections 2–9 for the BNPL backend. Statuses:

- **PASS** — verified in code and tests; no change needed.
- **FIXED** — defect found and fixed in this audit, with tests.
- **GAP(FC-coordination)** — the BNPL side fails closed; closing it needs
  Financial Core (FC) work or a decision.
- **INCOMPLETE** — not verifiable here.

Related: [phase-4-fees-and-settlement.md](phase-4-fees-and-settlement.md),
[fees-and-settlement.md](../architecture/fees-and-settlement.md).

## Defects fixed

| # | Defect | Fix |
|---|--------|-----|
| F1 | `ClaimDue` SQL failed on real PostgreSQL (`column reference "id" is ambiguous`). The settlement worker could never claim a row in production; unit fakes hid it. | `merchantsettlementinstallmentrp/query.go`: the CTE projects `picked_id`. Covered by the new PostgreSQL tests. |
| F2 | The commission was re-resolved from the *current* policy on every entitlement retry. A policy change, removal, or fee-gate flip between the FC call and the bind transaction could send or record a fee that differs from the one FC recognized. | New insert-only table `merchant_commission_quotes`, pinned before the first FC call (first pin wins). Retries replay the pin, and the settlement schedule loads by exact historical version (`Runtime.HistoricalMerchantSettlement`). |
| F3 | `financing_plan_code` was never passed to the `merchant_commission` / `merchant_settlement` resolution, so plan-scoped rates and schedules never matched. | `model.FinancingPlanCodeForInstallmentCount` (shared with `decisionuc`) is used in `QuoteActivation` and pinned on the quote. |
| F4 | `AllocateNetByShareBPS` could underflow or misallocate small nets across many shares. | Delegates to floor-based `AllocateByShareBPS`, with the remainder on the last share; rejects empty or zero shares. |
| F5 | A payout that FC confirmed after the contract was canceled was not counted as recoverable. | `process.go` `recordLateSuccessAfterCancel`: adds the amount to `recoverable_amount_minor` and appends a `late_success_after_cancel` history entry. The plan stays canceled. |
| F6 | A BusinessPartner payer with an un-ready FC payer path persisted an orphan payment attempt that blocked the debtor's single in-flight slot. | `installmentrepaymentuc/create_payment_attempt.go` validates the FC payer *before* persisting. It fails closed with `ServiceUnavailable`, and nothing is written. |

Schema change: `merchant_commission_quotes`, with `GRANT SELECT, INSERT`
only, a privilege-registry entry, and all four baseline checksum constants
updated to `fede4340…1f73` (privilege count 75 → 76).

## §2 Merchant Commission

| Item | Status | Evidence |
|------|--------|----------|
| Commission on Gross (includes upfront) | PASS | `activation.go` uses `contract.RequestedAmountMinor`. The E2E test asserts gross 210 = upfront 10 + financed 200 and commission 21. |
| Rate by merchant + plan + channel | FIXED (F3) | `TestQuoteActivation_PassesFinancingPlanCodeToBothPolicies` |
| Never in customer payable; deducted once | PASS | Commission exists only as `merchant_transaction_fee` and in `net = gross − commission` (DB CHECK on plans). The E2E test shows the customer paying 115 with no commission component. |
| Gross / Commission / Net distinct | PASS | Separate bigint columns plus a CHECK; `TestActivation_AbanPurchaseSettlesNetOnAzarFifth` |
| Policy version frozen; later change does not affect prior purchases | FIXED (F2) | `TestQuoteActivation_PolicyChangeBetweenEntitlementRetriesKeepsPinnedFee`, `TestQuoteActivation_WithdrawnCurrentPolicyDoesNotBreakPinnedActivation`, `TestPostgreSQLCommissionQuote_PolicyChangeBetweenRetriesKeepsPinnedActivation`, `TestPostgreSQLCommissionQuote_ConcurrentPinFirstWins` |
| Agreement version | PASS (N/A) | Agreements carry no commission terms. `agreement_id` stays nil, and the frozen policy id/version is the commercial snapshot. |
| `FinancialCoreFeeEnabled` gate; no zeroing bypass | PASS | A non-zero fee with the gate closed returns `ServiceUnavailable` before the FC call. A pinned non-zero fee is never zeroed, even after assessment is disabled. `TestQuoteActivation_FailsClosedWhenFinancialCoreFeeIsNotEnabled`, `TestQuoteActivation_PinnedFeeSurvivesAssessmentDisableButRespectsFeeGate` |

## §3 Customer Installment Fee

| Item | Status | Evidence |
|------|--------|----------|
| Principal-only base; upfront excluded | PASS | `customerfinancingfee` policy plus `decisionuc/installments.go` |
| Installment 1 fee may be 0 or non-zero, without inflating exposure or entitlement | PASS | `checkout/v1/contract_plan.go` excludes `InitialPaymentFeeAmountMinor`. **New E2E:** `TestPostgreSQLFirstInstallment_NonZeroFeeActivationKeepsFeeOutOfExposureEntitlementAndCommission` covers payment-result activation, `EnsureMerchantEntitlement`, and real settlement with a fee of 20 and a discount of 15. It asserts exposure 100, collected cash 110, receivable 100, payable 210, FC fee 21, net 189, and payment attempt items summing to 115. |
| `PaymentAttemptItem` compatible; totals reconcile | PASS | Same test (signed item sum equals attempt amount), plus the existing `TestPostgreSQLFirstInstallment_AtomicActivationWithFeesAndDiscount` |
| Policy change does not rewrite past installments | PASS | Fees are persisted as `installment_charges` rows with policy id/version and never re-evaluated. |
| Missing fee policy | PASS (fail closed) | `CurrentCustomerFinancingFees` returns `ErrNotConfigured` when no assignment matches. Zero fee requires an explicit effective policy rate. Historical repayment uses persisted `installment_charges`, not live policy resolution. |

## §4–5 Merchant Settlement and Concurrency

| Item | Status | Evidence |
|------|--------|----------|
| Anchor = FC-authoritative activation; Jalali / Asia/Tehran | PASS | `RecordActivationTx(..., bound.ActivatedAt)` with `jalali.SettlementDueAt` clamping; `TestActivation_AbanPurchaseSettlesNetOnAzarFifth` |
| Late events do not rewrite due dates | PASS | `due_at` has no UPDATE grant. |
| Shares sum to net, deterministic rounding, edge cases | FIXED (F4) | `TestAllocateNetByShareBPS_SmallNetManySharesNeverUnderflows`, `TestAllocateNetByShareBPS_RejectsZeroShare`; the Jalali clamping tests already existed. |
| Incomplete purchases not settleable | PASS | A plan exists only after activation and entitlement bind. `prepareExecution` releases the row unless the plan/contract allows payout and an entitlement exists (`TestProcessDue_CancelingContractReleasesClaimWithoutExecute`). |
| Policy change does not rewrite plans | PASS / FIXED (F2) | Plans are frozen; the pin covers the pre-bind window. |
| Success only on an authoritative FC result | PASS | Only `GetStatus = succeeded` marks a row succeeded. `TestProcessDue_NotSupportedNeverMarksSettled`, `TestPostgreSQLSettlement_ReconcileRecoversInFlightAndSentInstallments` |
| **PG:** replicas cannot double-claim | PASS | `TestPostgreSQLSettlement_ConcurrentReplicasExecuteEachInstallmentOnce`: 3 replicas, 12 installments, each key executed exactly once. |
| **PG:** lease expiry does not double-pay; key reused | PASS | `TestPostgreSQLSettlement_LeaseExpiryReclaimsWithSameKeyAndFencesStaleWorker` |
| **PG:** timeout is not a terminal failure | PASS | `TestPostgreSQLSettlement_TimeoutIsNotTerminalAndRetryReusesKey` |
| **PG:** manual retry cannot re-execute a succeeded row | PASS | `TestPostgreSQLSettlement_SucceededInstallmentCannotBeReexecutedOrRewritten`: `UpdateStatus`, `MarkCanceled`, `AdjustAmount`, and `MarkSent` are all refused by SQL. |
| **PG:** reconcile recovers in-flight / sent rows | PASS | `TestPostgreSQLSettlement_ReconcileRecoversInFlightAndSentInstallments` |
| Retry of an FC-failed payout | GAP(FC-coordination) | `failed` is terminal for the worker (`TestPostgreSQLSettlement_AuthoritativeFailureIsTerminalAndNeverReclaimed`). A retry needs FC semantics: same key versus a new attempt key. |
| Business-day / holiday calendar | GAP(FC-coordination) | Only `business_day_adjustment = "none"` is accepted. |

## §6 Refund and Cancellation

| Item | Status | Evidence |
|------|--------|----------|
| Cancel before settlement | PASS | `TestCancelForContract_BlockedWhileClaimedThenCancelsUnpaid` |
| Cancel with a payout in flight, then late success | FIXED (F5) | `TestReconcile_LateSuccessAfterCancelIsRecordedAsRecoverable`, `TestPostgreSQLSettlement_CancelThenLateSuccessIsRecoverable` |
| Full or partial refund before settlement | PASS | `TestAdjustForRefund_BeforePayoutRedistributesUnpaidNet` |
| Refund after partial or full settlement | PASS | `TestAdjustForRefund_FailsClosedWhileExecutionInFlight` (partial), `TestPostgreSQLSettlement_RefundsAfterPartialPayoutAreCumulativeAndNeverRewriteHistory` |
| Multiple refunds are cumulative; historical rate | PASS (new tests) | `TestAdjustForRefund_MultipleRefundsAfterFullSettlementAreCumulative`: it publishes a new 9% policy between refunds, and the refund still uses 3%. |
| Unpaid adjusted; overpayment recorded as recoverable | PASS | Same tests |
| Concurrent refund vs settlement execution | PASS | `TestPostgreSQLSettlement_RefundDuringClaimFailsClosed` (conflict `ErrSettlementInFlight`, nothing written) |
| Succeeded history never rewritten; no cross-purchase clawback | PASS | Recovery is scoped to the plan and the entitlement of that contract; SQL guards are in place. |
| FC Adjust unsupported | PASS (fail closed) | `TestAdjustForRefund_RecoveryNotSupportedIsRecordedLocallyOnly`: recorded locally, never reported as submitted. |
| Refund event source | GAP(FC-coordination) | `AdjustForRefund` has **no production caller**. It needs an FC/merchant refund event (contract plus remaining gross plus a stable adjustment key). |

## §7 BusinessPartner Repayment

| Item | Status | Evidence |
|------|--------|----------|
| Auth / scope | PASS | `businesspartnerobligationuc/access.go` requires an approved signing authority that is valid now; otherwise Forbidden. |
| Historical link | PASS | `payment_party.go` checks `GetContractLink` and the credit-owner match; candidates are restricted to linked contracts. |
| No credit revive | PASS | Exposure decreases only on success; no status revive path exists. |
| No double pay with the customer | PASS | One active attempt per installment, under the debtor lock. |
| No fake FC success | FIXED (F6) | `TestCreatePaymentAttempt_BusinessPartnerHistoricalLinkFailsClosedWithoutPersisting`, `TestRepaymentParty_BusinessPartnerAttribution` |
| FC BP payer support | GAP(FC-coordination) | Fails closed with `error.financial_core_business_partner_payer_not_ready`. |

## §8 Policy Maker

| Item | Status | Evidence |
|------|--------|----------|
| Typed config, schema, validation | PASS | `dynamicpolicy/{merchantcommission,merchantsettlement,customerfinancingfee}/configuration.go` (decode plus validate; shares sum to 10000; IRR) |
| Evaluation and simulation | PASS | `simulation.go` modes `merchant_commission_evaluation`, `merchant_settlement_evaluation`, `customer_financing_fee_evaluation` |
| Versioning, scope/priority, revision fencing | PASS | Shared managed-policy runtime (`runtime.go`, `usecase.go`); scopes are global and merchant_profile. |
| Historical resolution | FIXED (F2) | `Runtime.HistoricalMerchantSettlement` resolves by exact version and never consults assignments. |
| Missing required policy fails closed | PASS | `CurrentMerchantCommission` / `CurrentMerchantSettlement` return errors, with no default rate; `TestQuoteActivation_MissingCurrentPolicyFailsClosedWithoutPin` |
| Missing current policy does not break historical obligations | PASS / FIXED | Settlement processing and refunds read frozen rows only; pinned activation survives withdrawal (`TestQuoteActivation_WithdrawnCurrentPolicyDoesNotBreakPinnedActivation`). |
| `activation_at` condition fact | Note | Declared in the settlement schema but not supplied as a fact, so conditions on it never match. Remove it or supply it in a later phase. |

## §9 DB and Decision Architecture

| Item | Status | Evidence |
|------|--------|----------|
| Unique commission / plan per contract | PASS | `uq_merchant_commissions_contract`; plan UNIQUE on `contract_id` and `merchant_commission_id`; installment UNIQUE on `(plan_id, sequence)` and `idempotency_key`; quote PK `contract_id` |
| Immutability | PASS | Column-level UPDATE grants; quotes are SELECT/INSERT only. |
| No floats | PASS | All amounts are bigint minor units; rates are integer bps. |
| No network inside transactions | PASS | Quote/pin happens in its own short transaction before the FC call; Execute, GetStatus, and Adjust run outside transactions. |
| Settlement job creates no Decisions | PASS | `merchantsettlementuc` has no Decision repository dependency. |
| Privileges / fingerprints | FIXED | Registry entry, checksum constants, and the count test were updated. |

## Remaining FC coordination items

1. Confirm the Option A semantics of `merchant_transaction_fee` (gross payable plus fee) before enabling `FinancialCoreFeeEnabled`.
2. Settlement `Execute` / `GetStatus` / `Adjust` RPCs (currently `ErrNotSupported`, handled fail-closed).
3. BusinessPartner payer support for repayment.
4. A refund event source to drive `AdjustForRefund`.
5. Retry semantics after an authoritative FC payout failure.
6. A holiday / business-day calendar for settlement due dates.
7. Edge case: assessment is disabled at the first entitlement attempt and enabled before the retry. Without a pin, the retry would assess a fee. Do not flip the setting while activations are in flight.

## Test results

Focused unit tests (`go test -tags="go_json nomsgpack development"`): `merchantsettlementuc`, `contractuc`, `decisionuc`, `policymanagementuc`, `installmentrepaymentuc`, `businesspartnerobligationuc`, `model`, `invariants`, `migrationsrp`, `merchantcommissionrp` — all `ok`.

PostgreSQL integration (`-tags="go_json nomsgpack development integration"`, via `scripts/test/testing/run-integration-tests.sh`):

- `merchantsettlementuc`: 11/11 PASS
- `contractuc` `PostgreSQLFirstInstallment*`: 2/2 PASS

Full `make test-all` (2026-12-06): **exit 0**.

- `make test`: 3243 tests, 1 skipped.
- `make test-integration` (isolated PostgreSQL 18 container): 3439 tests, 4 skipped.

All skips are Gotenberg PDF rendering tests (`pdf/gotenberg`, `agreementuc` visual PDF), which need a running Gotenberg service. They are outside this audit's scope (PDF is owned separately). No PostgreSQL integration test was skipped.
