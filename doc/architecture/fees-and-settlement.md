# Phase 4 — Merchant Commission, Customer Fee & Settlement

English architecture. Persian summary:
[`fees-and-settlement.fa.md`](fees-and-settlement.fa.md).

Phase brief: `tmp/05_PHASE_4_FEES_AND_SETTLEMENT.fa.md`. Cross-cutting:
`tmp/08_CROSS_CUTTING_RULES.fa.md`.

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

**Production gate:** until FC confirms Option A, BNPL must not send non-zero
`merchant_transaction_fee_amount_minor` on the live adapter. Do not silently
zero commission to bypass the gate — fail closed or keep the feature flag off.
Accounting of commission in FC ledgers is FC’s responsibility.

## Settlement schedule

- **Anchor:** authoritative Contract activation instant (FC-confirmed recognition),
  not checkout create and not Kafka/retry wall clock for rewriting the month.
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

- `merchant_commissions` — assessed commission snapshot per contract
- `merchant_settlement_plans` — gross/commission/net + policy/agreement refs
- `merchant_settlement_installments` — shares, due_at, claim lease, FC ids,
  idempotency key

Customer fees continue to use `installment_charges` (`bnpl_fee`).

## Lifecycle

1. Offer/decision may stamp customer fee rates into installment drafts.
2. On FC-authoritative activation: assess commission, create settlement plan +
   installments, record entitlement (gated fee field).
3. Settlement task claims due installments (`SKIP LOCKED`), calls FC outside TX,
   reconciles authoritative results. Success of RPC ≠ settled money.
4. Cancel before any successful/in-flight settlement: reverse entitlement per FC,
   cancel plan/unpaid installments; keep history.
5. Refund: recompute using **original** rates; adjust unpaid lines; never rewrite
   successful installment amounts; overpayment → recoverable obligation recorded
   for FC recovery (no parallel BNPL ledger, no silent cross-purchase offset).

## HTTP API (read-only)

Package `pkg/adapter/restful/gin/merchantsettlementrs`, backed by
`merchantsettlementuc.Reader`. The reader works regardless of
`merchant_settlement.assessment_enabled`: while assessment is off no commission
or plan exists, so these routes return 404 for the missing resource.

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

## BusinessPartner repayment

Debtor remains the customer. Payer may be the guaranteeing BusinessPartner.
Org operator is Actor only. Historical guarantee/membership linkage authorizes
which debts are payable; expired membership must not block paying prior valid
obligations and must not revive expired credit. Reuse
`installmentrepaymentuc` / PaymentAttempt; FC org-payer wire remains proposed.

| Method | Path | Permission |
| --- | --- | --- |
| GET | `/api/v1/admin/business/partners/{id}/obligations` | `bnpl:businesspartners:read:any` |
| GET | `/api/v1/business/partners/{id}/obligations` | `bnpl:obligations:read:businesspartner` |
| POST | `/api/v1/business/partners/{id}/contracts/{contract_id}/installments/{installment_id}/pay` | `bnpl:payments:start:businesspartner` |

Empty obligation lists return HTTP 200 with `[]`. Until FC accepts
`payer_type=business_partner`, pay persists the attempt then fails closed
(no fabricated financial success).

## Decision architecture

Do not create Decisions for job runs, FC sends, retries, or payment results.
Use domain status, audit/outbox, and integration evidence.

## Out of scope

Phase 5 checkout redesign; Phase 6 payment links.
