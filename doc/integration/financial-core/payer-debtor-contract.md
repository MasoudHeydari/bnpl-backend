# Financial Core payer / debtor contract (proposed)

Status: **proposed**. Financial Core does **not** implement this extension yet.
BNPL Phase 2 models payer identity in `pkg/core/model/payment_party.go` and
validates requests locally, but production repayment paths still send
`party_type=customer` with the debtor's CRS customer id. Phase 4 will map
`business_partner` payers after FC publishes the wire contract below.

## Concepts

| Role | Meaning in BNPL | FC ownership |
| ---- | --------------- | ------------ |
| **Debtor** | Contract obligor; customer credit owner whose exposure is reduced after authoritative settlement | Obligor on the receivable / collection obligation (unchanged) |
| **Payer** | Party whose wallet or payment instrument funds the session | FC resolves wallet, ledger, and provider routing |
| **Operator** | Panel user, agent, or authenticated subject initiating the API call | Not a payer; never substituted for payer fields |

BNPL does **not** own organization wallets, org ledgers, or inferred payment success.
Settlement remains valid only on authoritative FC results (provider + posting),
matching [ADR 0016](../adr/0016-bnpl-payment-attempt-ownership.md).

## Proposed request fields (checkout payment v2 + CollectionPayment v1)

These fields extend existing payer party metadata without redefining debtor /
obligor identity on the collection obligation.

### Checkout payment (`CreateCheckoutPayment`)

| Field | Type | Notes |
| ----- | ---- | ----- |
| `payer.party_type` | `customer` \| `business_partner` | Today only `customer` is accepted in production |
| `payer.party_id` | string | CRS `customer_id` when type is `customer` |
| `payer.business_partner_external_org_id` | string (UUID) | Identity organization id when type is `business_partner`; BNPL maps internal `BusinessPartnerID` → `ExternalOrganizationID` before calling FC |
| `debtor.customer_id` | string | CRS customer id of the obligor (may equal payer for self-pay) |

BNPL continues to bind debtor to the immutable collection obligation prepared
for the installment(s). Changing payer must not mint a new obligation source.

### CollectionPayment v1 `Prepare`

| Field | Type | Notes |
| ----- | ---- | ----- |
| `payer_type` | `customer` \| `business_partner` | Optional on plan snapshot; omitted means debtor self-pay |
| `payer_business_partner_external_org_id` | string | Required when `payer_type=business_partner` |
| `debtor_external_customer_id` | string | Existing customer identity on the plan |

Posted allocations must still reference the same installment items and amounts;
only funding source routing changes.

## BNPL mapping (internal)

| BNPL | FC wire |
| ---- | ------- |
| `model.PayerRef` with `CustomerPayerType` | `payer_type=customer`, `party_id=external_customer_id` |
| `model.PayerRef` with `BusinessPartnerPayerType` | `payer_type=business_partner`, `payer_business_partner_external_org_id` from `business_partners.external_organization_id` |
| `Plan.CustomerID` / contract `customer_id` | debtor / obligor |

## Fail-closed semantics

- Until FC ships the extension, BNPL returns `INVALID_ARGUMENT` /
  `error.business_partner_payer_not_supported` when a caller supplies
  `business_partner` payer.
- Adapters implement `pkg/core/external/installmentpayment.ValidateFinancialCoreRepaymentPayer`
  and `pkg/core/external/collectionpayment.ValidateFinancialCoreCollectionPayer`
  before any network call.
- Partial browser success, webhook hints, or local state must not mark
  installments paid without FC `Posted` evidence.

## Coordination checklist (FC team)

1. Agree enum values and field names on checkout payment v2 and CollectionPayment Prepare.
2. Define wallet / mandate rules for organizational payers (limits, consent, audit).
3. Confirm debtor remains on obligation; payer only affects funding rail.
4. Publish proto or OpenAPI revision and notify BNPL to regenerate adapters (Phase 4).