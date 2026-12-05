# Credit architecture

## Credit owner, customer account, and scope

- **CreditOwner** is the Iranian legal person who owns credit exposure.
- **CustomerProfile** is the account identity used for permissions, installment
  reads, and authenticated APIs.
- **CreditScope** (`personal` vs `organizational`) describes which pool funds
  new originations; customers do not choose scope on public APIs.
- **BusinessPartner** represents a sponsoring organization (`external_organization_id`
  from Identity Service).

See also `doc/credit-allocation.md`, [`credit-scope-lifecycle.md`](credit-scope-lifecycle.md),
[`membership-lifecycle.md`](membership-lifecycle.md), and `pkg/core/model/credit_scope.go`.

## Debtor vs payer (installment repayment)

Phase 2 introduces explicit **payer** identity separate from **debtor**:

| Term | Definition |
| ---- | ---------- |
| **Debtor** | Contract obligor and customer credit owner. Exposure and collections cases key off this customer. Always derived from the contract / installment, not from who clicks pay. |
| **Payer** | Economic actor whose funds settle the FC payment session. Defaults to the debtor (`customer` payer). May become a **business partner** when organizational credit sponsorship includes pay-on-behalf (Phase 4). |
| **Operator** | Authenticated subject or admin performing the action. Never sent to FC as payer. |

Domain types live in `pkg/core/model/payment_party.go`:

- `PayerType`: `customer` | `business_partner`
- `PayerRef`: exactly one of `CustomerID` or `BusinessPartnerID`

Repayment initiation (`installmentrepaymentuc.CreatePaymentAttemptInput`) and
collection plans (`collectionpayment.Plan`) accept an optional `Payer`. When
omitted, BNPL resolves `CustomerPayerRef(debtorCustomerID)`.

**Financial Core** still authorizes money. BNPL does not maintain org wallets.
Business-partner payers are validated in BNPL but rejected at the FC boundary
until the proposed contract in
`doc/integration/financial-core/payer-debtor-contract.md` is implemented.

## Related ports

- Installment checkout repayment: `pkg/core/external/checkoutpayment`
- CollectionPayment batch: `pkg/core/external/collectionpayment`
- Phase-4 organizational payer stubs: `pkg/core/external/installmentpayment/payer.go`