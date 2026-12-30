# Public API consolidation prerequisites

The target is to expose Checkout Session as the public purchase entry point and
Repayment Batch as the public repayment entry point. Decision, Contract,
PaymentAttempt, financial result processing, cancellation, and reconciliation
remain Core capabilities. Do not register replacement direct endpoints under
new names.

## Current removal gates

| Operation | Current removal gate | Required replacement |
| --- | --- | --- |
| `POST /api/v1/checkout-decisions` | Direct Decision accepts POS purchase context; Checkout Session currently evaluates only the online channel. | An agreed, authenticated physical Checkout Session flow with validated device-to-outlet mapping. |
| `POST /api/v1/checkout-decisions/{decision_id}/contracts` | The direct POS Decision flow still requires a way to complete contract origination. | Physical Checkout Session confirmation must prepare and submit the Contract through the existing Saga. |
| `POST /api/v1/contracts/{contract_id}/installments/{installment_id}/pay` | Single endpoint retained as thin Collection adapter; no legacy initiation. | Same durable Collection ownership, preparation, start, status and posting; FC candidate Start readiness remains a deployment blocker. |

The three routes, their exclusive permissions, Swagger definitions and live
integration examples must remain until the respective removal gates are met.
`POST /api/v1/contracts/{contract_id}/cancel` is explicitly retained and is not
part of this cleanup.

## Physical purchase

- `pkg/core/usecase/decisionuc/purchase_context.go` distinguishes `pos` and
  `online`. POS requires `ExternalPosGpsID`, forbids the online outlet/order
  fields and resolves the physical outlet via the existing device mapping.
- `pkg/core/usecase/checkoutsessionuc/evaluate.go` always constructs a Decision
  with `OnlinePurchaseChannel`. The current Partner request does not carry a
  physical device identity.
- The replacement must preserve authenticated customer and Merchant ownership,
  validated POS device mapping, current Merchant Reference admission, credit
  selection, idempotency, both activation modes and authoritative payment
  handling. A device identifier alone is not authentication.
- The existing direct Contract origination path also needs current Merchant
  admission while it remains exposed; removing its HTTP entry point later does
  not remove the need for safe admission inside the confirmation flow.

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
