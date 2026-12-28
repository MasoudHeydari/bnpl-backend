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
| `POST /api/v1/contracts/{contract_id}/installments/{installment_id}/pay` | New Repayment Batch creation fails closed without an authoritative FC financial-instructions resolver. | Authoritative FC provisioning contract, adapter and wiring; verified batch creation, start and settlement for one or more eligible installments. |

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

`cmd/bnpl/bootstrap/usecase.go` intentionally leaves
`FinancialInstructionsResolver` unset. The current FC entitlement reference
alone does not establish funding shares, financial relationship, recognition
reference or distribution-rule reference/version for CollectionPayment.
`pkg/core/usecase/repaymentbatchuc/create_for_customer.go` fails with `ServiceUnavailable`
for a valid new batch before reserving installments or preparing a payment.
Existing exact batch replay is evaluated before that guard.

Financial Core must provide an authoritative provisioning contract. Do not
fabricate financial identifiers, fall back to unverified allocation data, or
weaken the resolver guard. Confirm single-item batch support, all-overdue
selection across products, consecutive unpaid installments, ownership,
idempotency, concurrent claims, posted settlement and reconciliation. Also
resolve the transport limit of 50 installment IDs versus the Core requirement
that all overdue installments be included; no limit change is made here.

The current single-payment path and historical payment-result/reconciliation
handlers stay intact. `bnpl:payments:start:self` is shared with Batch Create
and Start, so it must not be removed when the single-payment route is removed.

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
