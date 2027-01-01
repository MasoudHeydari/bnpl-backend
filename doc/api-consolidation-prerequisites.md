# Public API consolidation prerequisites

The target is to expose Checkout Session as the public purchase entry point and
Repayment Batch as the public repayment entry point. Decision, Contract,
PaymentAttempt, financial result processing, cancellation, and reconciliation
remain Core capabilities. Do not register replacement direct endpoints under
new names.

## Current HTTP status

| Operation | Status | Current entry point |
| --- | --- | --- |
| `POST /api/v1/checkout-decisions` | Removed in Phase 5 | Partner Checkout Session followed by Hosted selection |
| `POST /api/v1/checkout-decisions/{decision_id}/contracts` | Removed in Phase 5 | Hosted confirmation through the existing Saga |
| `POST /api/v1/contracts/{contract_id}/installments/{installment_id}/pay` | Retained as thin Collection adapter; no legacy initiation | Same durable Collection ownership, preparation, start, status and posting |

`POST /api/v1/contracts/{contract_id}/cancel` is explicitly retained.

## Physical purchase

Online and POS use the authenticated Partner Checkout Session. The terminal
supplies the trusted purchase channel; physical POS uses validated external
device-to-outlet mapping. Hosted selection and confirmation preserve customer
and Merchant ownership, Merchant Reference admission, credit selection,
idempotency, both activation modes and authoritative payment handling. A device
identifier alone is not authentication. The removed direct routes must not be
reintroduced.

## Repayment

The FC V10 agreement permits recognized principal based on the persisted
Merchant Entitlement with no funding share. Bootstrap now binds the production
resolver; unsupported economic components fail closed. The single repayment
route preserves the global next-payable policy and delegates to Collection;
batch preserves its all-overdue/consecutive policy. Both contend on the same
durable installment claim. Historical payment attempts and recovery remain
readable. The FC candidate's new Start readiness/accounting authority is not
yet operational; no legacy fallback is permitted.

## Routing and verification

Both checked-in Envoy configurations route the existing authenticated
`/api/v1/repayment-batches` family to BNPL. Only GET receives the existing
read-retry policy; POST receives no gateway retry policy. This routing does not
make new batch creation operational or change authentication.

Before removing a route, demonstrate the replacement end-to-end, remove only
exclusive Resource/wiring/permission dependencies, regenerate Swagger with
`make swagger`, update active documentation and collections, and add negative
route tests using valid authentication and permissions. Preserve the existing
financial history, cancellation, event processing and recovery paths.
