# Public API consolidation prerequisites

The target is to expose Checkout Session as the public purchase entry point and
the unified Repayments API as the public repayment entry point. Decision, Contract,
PaymentAttempt, financial result processing, cancellation, and reconciliation
remain Core capabilities. Do not register replacement direct endpoints under
new names.

## Current HTTP status

| Operation | Status | Current entry point |
| --- | --- | --- |
| `POST /api/v1/checkout-decisions` | Removed in Phase 5 | Partner Checkout Session followed by Hosted selection |
| `POST /api/v1/checkout-decisions/{decision_id}/contracts` | Removed in Phase 5 | Hosted confirmation through the existing Saga |
| Former single-installment and split repayment batch routes | Removed | `POST /api/v1/repayments`, `GET /api/v1/payments/{payment_id}`, `POST /api/v1/payments/{payment_id}/retry` |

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

The supplied FC CollectionPayment 2.0.0 candidate permits principal-only
repayment based on recognized Merchant Entitlement evidence. Unsupported
instructions fail closed. One Create command reserves the exact chronological
selection and sends one immutable command; single and multiple payments share
the same API. The limit is 100 installments and 2,000,000,000 IRR inclusive.
Same-day installments are independent, but any unselected earlier debt blocks
later days. Unknown outcome preserves the claim; only authoritative posting
or a valid FC release receipt can retire it. Historical attempts and recovery
remain readable. FC candidate deployment/enablement is an external acceptance
gate, not a reason to use the removed Legacy routes.

## Routing and verification

Both checked-in Envoy configurations route authenticated
`/api/v1/repayments` and `/api/v1/payments/{payment_id}` (including retry) to BNPL. Only GET receives the existing
read-retry policy; POST receives no gateway retry policy. This routing does not
make new FC Collection creation operational or change authentication.

Before removing a route, demonstrate the replacement end-to-end, remove only
exclusive Resource/wiring/permission dependencies, regenerate Swagger with
`make swagger`, update active documentation and collections, and add negative
route tests using valid authentication and permissions. Preserve the existing
financial history, cancellation, event processing and recovery paths.
