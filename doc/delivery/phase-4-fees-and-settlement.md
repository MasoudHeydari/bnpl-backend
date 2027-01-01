# Phase 4 delivery — Commission, Customer Fee & Settlement

> Historical checkpoint. For the revised Phase 4 semantics, current verification
> and remaining external dependencies, see the
> [Phase 4 independent review](phase-4-independent-review.md) and
> [coordination register](../coordination/README.md).

**Status:** BNPL-side responsibilities complete. Do **not** start Phase 5 without
an explicit instruction.

Architecture: [`doc/architecture/fees-and-settlement.md`](../architecture/fees-and-settlement.md)
(FA: [`fees-and-settlement.fa.md`](../architecture/fees-and-settlement.fa.md)).
FC settlement wire:
[`doc/integration/financial-core/merchant-settlement-contract.md`](../integration/financial-core/merchant-settlement-contract.md).

## Delivered

### Policies (Policy Maker)

| Family | Role |
| --- | --- |
| `merchant_commission` | Rate BPS by purchase channel / merchant scope |
| `customer_financing_fee` | Per-installment fee on financed principal |
| `merchant_settlement` | Jalali schedule: due day, month offsets, share BPS |

Registered in production bootstrap registry. Configuration lives in revision
JSON — no per-policy settings tables.

### Domain & persistence

- Models: `MerchantCommission`, `MerchantSettlementPlan`,
  `MerchantSettlementInstallment`, `RateBPS` / `ApplyBPS` (half-up)
- Tables: `merchant_commissions`, `merchant_settlement_plans`,
  `merchant_settlement_installments` (+ grants / privilege fingerprints)
- Repos + Postgres adapters with `ClaimDue` (`FOR UPDATE SKIP LOCKED`)

### Customer installment fee

- Schedule builders (v1/v2/v3/fastdev) take `BaseFee` from
  `customer_financing_fee` (principal-only; upfront excluded)
- `bnpl_fee` charges at decision time, including non-zero installment 1
- Activation replays quoted fees; first-installment fee snapshot validated
- Fee excluded from merchant entitlement / credit exposure

### Commission & entitlement (Option A — proposed)

```text
merchant_payable_amount_minor        = Gross purchase
merchant_transaction_fee_amount_minor = Commission
Net settlement                       = Gross − Commission
```

- Flags: `AssessmentEnabled`, `FinancialCoreFeeEnabled` (default **false**)
- Non-zero fee with assessment on and fee gate off → **fail closed**
  (no silent zero-commission bypass)
- Settlement plan built on **net** amount

### Settlement execution (BNPL-complete; FC pending)

- Port: `Execute` / `GetStatus` / `Adjust`
- Proto + gRPC adapter + noop + fake
- Task job `merchant_settlement_execution`: claim → FC outside TX → reconcile
- Idempotency key stable per installment; timeout ≠ terminal failure;
  RPC success ≠ money settled; `ErrNotSupported` never fabricates settled
- Cancel / refund adjust unpaid lines; succeeded amounts immutable;
  overpayment → `recoverable_amount_minor` for FC recovery

### Settlement calendar

- Anchor: FC-authoritative activation recognition time
- Jalali via `pkg/core/calendar/jalali`, `Asia/Tehran`, Clock abstraction
- Default: day 5 of next Jalali month; **no holiday adjustment** yet
  (policy left extensible for future `business_day_adjustment`)

### HTTP / permissions

| Surface | Routes | Permissions |
| --- | --- | --- |
| Admin commission/plan | `GET /api/v1/admin/contracts/{id}/merchant-commission`, `.../merchant-settlement-plan` | `bnpl:merchantcommissions:read:any`, `bnpl:merchantsettlements:read:any` |
| Merchant commission/plan | `GET /api/v1/merchant/contracts/{id}/commission`, `.../settlement-plan` | `...:read:merchant` |
| BP obligations | `GET .../admin/business-partners/{business_partner_id}/obligations`, `GET .../business-partners/{business_partner_id}/obligations` | `bnpl:businesspartners:read:any`, `bnpl:obligations:read:businesspartner` |
| BP pay | `POST .../business-partners/{business_partner_id}/contracts/{cid}/installments/{iid}/pay` | `bnpl:payments:start:businesspartner` |

Empty lists → HTTP 200 `[]`. Swagger / permission catalog / i18n updated.

### BusinessPartner repayment

- Debtor = customer; Payer = partner; Actor = org operator
- Historical Contract↔Partner link; expired membership/guarantee does not block
  prior obligations and does not revive expired credit
- Reuses `installmentrepaymentuc` / PaymentAttempt
- Until FC accepts org payer: attempt is persisted, then fail-closed
  (`error.financial_core_business_partner_payer_not_ready`) — no fake success

## Coordination blockers (external)

1. **FC Option A confirmation** for
   `merchant_payable` / `merchant_transaction_fee` semantics before enabling
   `FinancialCoreFeeEnabled` in production.
2. **FC merchant settlement RPCs** (Execute / GetStatus / Adjust) — BNPL adapter
   ready; capability remains noop/`ErrNotSupported` until FC ships.
3. **FC business-partner payer** on installment CreateCheckoutPayment /
   CollectionPrepare; then relax BNPL wire validator together with adapter map.
4. **Gateway / Identity** must mint the new permission codes and route
   `/api/v1/business-partners/**` (+ admin settlement reads).
5. **Default policy assignments** for the three new families (fees stay 0 until
   published).

## Verification

```bash
export GOMODCACHE="${GOMODCACHE:-$HOME/go/pkg/mod}"
make test-all
```

Observed in this delivery environment:

| Suite | Result |
| --- | --- |
| `make test` (unit) | **3232 passed**, 1 skipped (Gotenberg visual when service down) |
| `make test-integration` | Postgres harness green for Phase 4 packages; Gotenberg PDF tests **skip** when `PDF_GOTENBERG_BASE_URL` is set but unreachable (or when Docker cannot start the pinned image) |

Flags default off: `AssessmentEnabled=false`, `FinancialCoreFeeEnabled=false`.

## Explicitly out of scope

Phase 5 checkout redesign; Phase 6 payment links; holiday calendars;
automatic merchant clawback across purchases; BNPL parallel ledger.
