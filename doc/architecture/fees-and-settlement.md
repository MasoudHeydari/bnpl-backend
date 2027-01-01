# Phase 4 — Merchant Commission, Customer Fee & Settlement

**Phase 4: APPROVED IN REDUCED SCOPE.** The purchase, commission, financing fee and normal settlement flow are in scope. Financial Core contracts and real integration remain release gates. New active contract cancellation, standalone Refund, new recovery dispatch and entitlement reversal are deferred. Historical results and exact cancellation replay remain supported. The scheduled settlement job continues processing payouts and authoritative existing results but only observes recovery attempts with durable dispatch authorization; a claim alone does not establish a send. Descriptions of deferred flows below are retained design history, not enabled capabilities. See the [closure decision](../delivery/phase-4-independent-review.md#closure-decision).

English architecture. Persian summary:
[`fees-and-settlement.fa.md`](fees-and-settlement.fa.md).

Phase brief: `tmp/05_PHASE_4_FEES_AND_SETTLEMENT.fa.md`. Cross-cutting:
`tmp/08_CROSS_CUTTING_RULES.fa.md`.

## Governed Point-plan selection

For outletless Points, merchant commission and settlement policy selection use
Point > merchant profile > channel type > global; the exact financing plan code
participates in existing policy predicates. The governed global provisioning
limits cap buyer offers and agreement terms. Annex consent freezes each plan's
commercial terms independently. A changed policy or plan contract requires new
valid commercial/legal authority for that plan; siblings remain available.
The selected version and quote are pinned before FC commitment; historical
recovery and payout execution do not reprice from today's policies.
The sales report distinguishes original purchase and actual applied upfront,
financed amount, revised contractual net and observed payout evidence.
No new FC contract, arithmetic, or settlement dispatch semantics are implied.


## Independence

| Concern | Payer | Base | Policy family |
| --- | --- | --- | --- |
| Merchant Commission | Merchant → BNPL | **Gross purchase** (`RequestedAmountMinor`), including upfront cash | `merchant_commission` |
| Customer Installment Fee | Customer → BNPL | **Financed principal of that installment** only | `customer_financing_fee` (missing assignment fails closed on new purchase; zero rate only when an effective policy explicitly configures it; repayment uses persisted `installment_charges`) |
| Merchant Settlement | BNPL schedule → FC payout | **Net** = Gross − Commission | `merchant_settlement` |

Do not merge these into one ambiguous “fee” model. Customer fee must never inflate
credit exposure or merchant entitlement. Merchant commission must never enter
customer `PaymentAttempt` items (`payer_type=merchant` if stored as a charge;
prefer `merchant_commissions` table).

Purchase channel wire values match code: `online`, `pos` (product brief
`in_person`), `payment_link`.

## Gross / Commission / Net (Option A — proposed FC contract)

```text
GrossMerchantEntitlement  = GrossPurchaseAmount
MerchantCommission        = ApplyBPS(GrossPurchaseAmount, rate_bps)
NetSettlementAmount       = GrossPurchaseAmount − MerchantCommission
```

RecordMerchantEntitlement fields (proposed semantics):

| Field | Value |
| --- | --- |
| `merchant_payable_amount_minor` | Gross purchase |
| `merchant_transaction_fee_amount_minor` | Merchant commission |
| collected cash / receivable | unchanged principal/cash split |

FC must **not** subtract commission again when executing a settlement
instruction that already carries the net amount.

**Production gate:** until FC confirms Option A, BNPL must not send a non-zero
merchant fee to the live adapter. The execution gate does not change or remove
the mandatory frozen quote. A zero commission must come from an effective,
explicit zero-rate policy. FC owns accounting and money movement.

## Settlement schedule

- **Anchor:** the original FC payment `PaidAt` for initial-payment purchases;
  FC’s immutable `recognized_at` on merchant-funding purchases. Missing or
  invalid recognition evidence leaves merchant funding unresolved. Never
  substitute response, retry, Kafka delivery, or local time.
- **Calendar:** Jalali day-of-month via `pkg/core/calendar/jalali`, business
  location `Asia/Tehran`, Clock abstraction.
- **Current default policy:** due on day **5** of Jalali month
  `activation_month + month_offset` (offset 1 = next month).
- **Holidays:** not applied. Due date stays on the 5th even if that day is a
  holiday; execution may retry later. Policy config may later grow a
  `business_day_adjustment` enum (`none` | `next` | `previous`); only `none`
  is implemented.
- Settlement must not execute until purchase/admission/entitlement preconditions
  are met. Late events must not silently rewrite the initial due date.

## Tables

- `merchant_commission_quotes` — original selected commission, schedule and policy evidence
- `merchant_commissions` — recognized commission snapshot per contract
- `merchant_settlement_plans` — gross/commission/net + policy/agreement refs
- `merchant_settlement_installments` — shares, due_at, claim lease, FC ids,
  idempotency key

Customer fees continue to use `installment_charges` (`bnpl_fee`).

## Lifecycle

1. Decision freezes the customer financing fees on the installment snapshots.
2. Contract origination selects and freezes merchant commission and settlement
   terms atomically with the contract. Missing policies fail closed. Record a
   zero quote too when explicitly authorized by policy.
3. At authoritative activation, use the frozen terms to derive actual due
   dates; activation never reselects an assignment. A zero-value share is not
   an instruction to transfer money.
4. A worker claims due installments with a lease generation. Persist the
   external payload identity before RPC. Read acknowledged or unresolved
   results on a separately scheduled, bounded reconciliation queue. Transport
   acceptance, timeout, and unknown outcomes are not financial success.
5. A confirmed refund revision uses the original rate and durable immutable
   history. Previously successful payouts are not edited. A recovery claim is
   not proof of recovery; only an authoritative FC result confirms it.

The latest binding and outstanding cross-team checks are in the
[Financial Core coordination register](../coordination/financial-core/README.md).
The proposed wire changes are not evidence of live service support.

### Shared financial execution and economic disposition

- POS, Website and Point share one durable merchant-entitlement and payout worker. Pin FC readiness on the first entitlement, resolve Position through the official entitlement-keyed lookup, activate only with explicit no-active evidence, and bind the actual installment to its immutable `RequestSettlement` command in the same transaction as the execution claim. Acceptance is not payment.
- A Refund recorded before the atomic payout dispatch commit blocks that old amount. Claim cleanup verifies the exact owner/generation, restores the database-managed prior pending/adjusted state only when payout execution, receipt and binding evidence are absent, and preserves earlier adjustments. Expired claims are recovered under the existing Plan/Installment fence by refund or cancellation; a committed `sent` command is never reset. The same due query excludes unapplied refunds and commercially ineligible contracts.
- Each exact `ActivateNewPosition` and `RequestSettlement` command permits at most eight committed write authorizations (first send included). This budget is counted from immutable dispatch generations, not claims or status lookups. Permanent pre-dispatch failure restores the editable state with a durable `manual_review_*` reason and is excluded from new due claims; ambiguous or rejected sent commands retain their evidence. Known payouts continue status-only reconciliation and successful payouts continue scheduled reversal checks. A compatible late accepted result is projected from the local immutable command and receipt without another write; contradictory evidence remains fenced.
- A transient dependency failure before payout dispatch atomically restores the owned pending/adjusted claim and saves the independent pre-dispatch attempt count/next eligibility timestamp. The commercial due date and lease expiry remain separate. Nominal exponential delays are 30s, 60s, 120s, 240s, 480s, 960s, 1920s and 1h thereafter, with deterministic 80–100% downward jitter even at the cap. Due selection ranks by the greatest of due, retry and lease timestamps, so older failing records cannot indefinitely occupy a limited batch ahead of healthy work. The retry timestamp does not block refund/cancellation; after durable payout dispatch or cancellation it is cleared. Neither this retry nor read-only reconciliation resets the separate eight-write budget for activation and payout.
- Worker counters describe committed new authoritative payout status transitions. Failed is exclusive to FC FAILED, Cancelled to CANCELLED, Reversed to REVERSED; historical installment status and accounting remain unchanged. Identical/stale/conflicting observations do not inflate outcome counts, and reconciliation/review counts are separate operational dimensions.
- Exact replay retains the original request, provider and destination. Known payout IDs use `GetSettlementPayoutStatus` only. No replacement is made for unknown, failed, cancelled or reversed allocations. Subsequent independent tranches cannot consume an earlier failed allocation via refund redistribution.
- Preserve historical success and its original instant. Current payout status and outstanding liability come from authoritative FC observations; a reversal subtracts the formerly paid share from effective paid without deleting historical evidence. Subsequent successful-payout reviews are scheduled with a configurable delay, not an invented reversal cutoff.
- Recovery and reversal share a current economic projection. If a valid 100m IRR payout is reversed and the purchase is subsequently reduced to 80m IRR net, historical paid is 100m, effective paid and recoverable are zero, allocated is still 100m, and outstanding obligation is 80m IRR for review. A full refund leaves zero outstanding. Earlier concluded recoveries are counted separately and increase the outstanding obligation if the underlying payout later reverses; they never reopen allocation capacity.
- A refund only shrinks genuinely undispatched future shares, never increases an individual share. The database pins a historical-success reversal to the then-current commercial revision, preserving exact schedule conservation while permitting later immutable revisions to absorb the residual. A completed plan remains historical; the current outstanding and needs-review indicators are authoritative for current economics.
- Recovery claims are leases, not dispatch authorization. Before possible dispatch, while holding contract and plan locks, the worker must durably record `dispatch_authorized_at` on the same immutable adjustment and recheck all pending and potentially dispatched exposure against the current gross overpayment. Reversal or conflicting evidence suppresses invalid pending recovery without deleting its adjustment or history. After authorization only read reconciliation is allowed; accepted/ambiguous results remain possible exposure, succeeded recovery remains money recovered. This does not enable any new FC recovery contract or automated compensation. The new invariants are in the unpublished baseline schema; no working database migration is performed.
- A net-zero plan records its schedule/commission in the activation transaction and never sends a zero payout. Refund and cancellation preserve immutable commercial revision and historical recovery evidence, separate from the current effective payout view. No unsupported recovery write runs in the scheduled worker.
- See [the official shared financial contract](../integration/financial-core/merchant-settlement-contract.md) for precise receipt correlation, retry, configuration and outstanding live FC dependencies.

## HTTP API (read-only)

Package `pkg/adapter/restful/gin/merchantsettlementrs`, backed by
`merchantsettlementuc.Reader`. Authorization, plan, installments, and refund
summary are read in one read-only database snapshot. Original monetary
amounts remain in their original fields. `revised_financial_terms` is present
when a revision exists; `recovery` separately reports requested, accepted,
authoritatively succeeded, and outstanding amounts. Acceptance can overlap
success; it is not an amount to add to success. Each installment also exposes `payout_status`, `payout_status_changed_at` and `payout_review_required`. The payout summary separates historical paid, reversed, current confirmed paid, effective recoverable and outstanding payable. `allocated_amount_minor` is receipt-proven FC capacity; `allocation_uncertainty_amount_minor` is possible allocation without a receipt; `unallocated_amount_minor` is the frozen entitlement net minus both and is not fresh payout authorization. `outstanding_merchant_obligation_amount_minor` includes the effect of confirmed recovery; `residual_payable_amount_minor` additionally excludes still-scheduled or unresolved payout shares. `gross_overpayment_amount_minor` and the existing plan `recoverable_amount_minor` report the gross basis before recovery; `effective_recoverable_amount_minor` and recovery outstanding subtract only authoritative recovered amounts. A commercial adjustment's paid/overpayment snapshot remains unchanged by later evidence.

| Surface | Route | Permission |
| --- | --- | --- |
| Admin | `GET /api/v1/admin/contracts/{contract_id}/merchant-commission` | `bnpl:merchantcommissions:read:any` |
| Admin | `GET /api/v1/admin/contracts/{contract_id}/merchant-settlement-plan` | `bnpl:merchantsettlements:read:any` |
| Merchant | `GET /api/v1/merchant/contracts/{contract_id}/commission` | `bnpl:merchantcommissions:read:merchant` |
| Merchant | `GET /api/v1/merchant/contracts/{contract_id}/settlement-plan` | `bnpl:merchantsettlements:read:merchant` |

- Not found: unknown contract → `CONTRACT_NOT_FOUND` (404); valid contract
  without a commission/plan → `RESOURCE_NOT_FOUND` (404, keys
  `error.merchant_commission_not_found` / `error.merchant_settlement_plan_not_found`).
  A plan without installments returns 200 with `installments: []`.
- Merchant routes require the Gateway merchant workspace with `ALL_OUTLETS`
  scope. A contract owned by another merchant is `CONTRACT_NOT_FOUND`.
- Admin responses include policy identity, evidence metadata, installment claim
  state, idempotency key, and Financial Core instruction/attempt ids. Merchant
  responses omit those fields.
- Amounts are integer minor units; `due_at` is a UTC instant computed once at
  planning time on the Jalali calendar in Asia/Tehran.
- These endpoints only read; there are no write endpoints for commission or
  settlement. Changes go through activation, cancel, refund, and the settlement
  task.

The same settlement plan response now includes `contract_status` and a `payout`
object: authoritative paid, scheduled, unresolved, and residual payable
amounts. `status` remains the settlement plan state; a completed plan may
belong to a canceled contract and still show its payments. A recovery intent
without a dispatch claim is not a requested transfer; a requested transfer
is not an accepted or confirmed one. Accepted amounts never reduce
outstanding recovery by themselves.

## BusinessPartner repayment

Debtor remains the customer. Payer may be the guaranteeing BusinessPartner.
Org operator is Actor only. Historical guarantee/membership linkage authorizes
which debts are payable; expired membership must not block paying prior valid
obligations and must not revive expired credit. Reuse
`installmentrepaymentuc` / PaymentAttempt; FC org-payer wire remains proposed.

| Method | Path | Permission |
| --- | --- | --- |
| GET | `/api/v1/admin/business-partners/{business_partner_id}/obligations` | `bnpl:businesspartners:read:any` |
| GET | `/api/v1/business-partners/{business_partner_id}/obligations` | `bnpl:obligations:read:businesspartner` |
| POST | `/api/v1/business-partners/{business_partner_id}/contracts/{contract_id}/installments/{installment_id}/pay` | `bnpl:payments:start:businesspartner` |

Empty obligation lists return HTTP 200 with `[]`. Until FC accepts
`payer_type=business_partner`, pay persists the attempt then fails closed
(no fabricated financial success).

## Decision architecture

Do not create Decisions for job runs, FC sends, retries, or payment results.
Use domain status, audit/outbox, and integration evidence.

## Out of scope

Phase 5 checkout redesign; Phase 6 payment links.
