# Financial Core — Merchant Settlement (proposed)

Status: **proposed by BNPL**. Financial Core does **not** implement these RPCs
yet. BNPL completes domain, task, adapters, and mocks; production must not mark
settlement installments as financially settled without authoritative FC results.

## Official BusinessSettlement v1 contract source

Financial Core supplied the additive read contracts from source commit `fcc7cdc83`.
The original `business_settlement.proto` and `common.proto` are byte-identical
to the existing tracked copies. The new official files are
`proto/parstis/financial/businesssettlement/v1/settlement_position_lookup.proto`
and `settlement_payout_status.proto` in the same directory; `make proto` generates
their Go clients using the existing package and Google well-known types.
The supplied package states that these read RPCs are not yet registered on a
runtime listener. Generated contracts do not prove LAN access or payout
execution. The legacy proposal below remains a description of the old path
until its callers are migrated to official BusinessSettlement v1.

Related entitlement semantics (also proposed): Option A in
[`fees-and-settlement.md`](../../architecture/fees-and-settlement.md).

## Concepts

| BNPL | Meaning |
| --- | --- |
| Gross merchant entitlement | Full purchase amount recognized at activation |
| Merchant commission | BNPL fee on gross; sent as `merchant_transaction_fee_amount_minor` |
| Net settlement amount | Gross − commission; amount FC should pay the merchant |

Settlement Execute carries **net only**. FC must not subtract commission again.

## Proposed service

Package path mirrors existing financial protos:

`proto/financial/merchantsettlement/v1/merchant_settlement.proto`

```protobuf
service MerchantSettlementService {
  rpc ExecuteMerchantSettlement(ExecuteMerchantSettlementRequest)
      returns (ExecuteMerchantSettlementResponse);
  rpc GetMerchantSettlement(GetMerchantSettlementRequest)
      returns (GetMerchantSettlementResponse);
  rpc AdjustMerchantSettlement(AdjustMerchantSettlementRequest)
      returns (AdjustMerchantSettlementResponse);
}
```

### ExecuteMerchantSettlementRequest (sketch)

| Field | Notes |
| --- | --- |
| `source` | `BusinessSourceReference` (type/id/version) |
| `idempotency_key` | Stable per BNPL settlement installment |
| `merchant_id` | External merchant id |
| `merchant_entitlement_id` | Recognition binding |
| `currency` | IRR |
| `net_amount_minor` | Payout amount (commission already removed) |
| `due_at` | Informational schedule instant |

### ExecuteMerchantSettlementResponse

| Field | Notes |
| --- | --- |
| `settlement_instruction_id` | FC durable id |
| `settlement_attempt_id` | Optional attempt id |
| `accepted` | Transport acceptance, **not** money success |
| `reused_idempotent_result` | Retry safety |

### GetMerchantSettlement

Lookup by `settlement_instruction_id` or `idempotency_key`. Status enum:
`unknown` | `accepted` | `succeeded` | `failed` | `canceled`.

Timeout on Execute ⇒ **not** terminal failure; BNPL reconciles via Get.

### AdjustMerchantSettlement

Used after refund when prior successful payouts exceed revised net. Carries
`recoverable_amount_minor`. Actual clawback is FC-owned; BNPL only records the
obligation and tracks FC outcome. No cross-purchase offset inside BNPL.

## Sample economics (activation entitlement, Option A)

Purchase 100_000_000, financed 80_000_000, upfront 20_000_000, commission 10%:

```json
{
  "collected_cash_amount_minor": 20000000,
  "receivable_amount_minor": 80000000,
  "merchant_payable_amount_minor": 100000000,
  "merchant_transaction_fee_amount_minor": 10000000
}
```

Net settlement installment (single 100% share): `net_amount_minor = 90000000`.

## BNPL production gate

Until FC confirms Option A + settlement RPCs:

1. Non-zero `merchant_transaction_fee_amount_minor` must not be sent on the live
   entitlement adapter (feature flag / unsupported error).
2. Settlement Execute against live FC returns `ErrNotSupported`; installments
   stay `pending`/`failed` with reconcile — never fake `succeeded`.
3. Mocks/fakes cover BNPL tests end-to-end.

### How the gate is implemented

| Setting | Default | Effect |
| --- | --- | --- |
| `usecases.merchant_settlement.assessment_enabled` | `false` | Off: activation sends fee `0` and creates no commission/plan (legacy). |
| `usecases.merchant_settlement.financial_core_fee_enabled` | `false` | Off with assessment on: an activation whose assessed commission is non-zero fails with `service_unavailable` **before** `RecordMerchantEntitlement`. A zero-rate commission still activates. There is no zero-fee fallback. Startup rejects `true` without assessment. |
| `external.financial_core.merchant_settlement.provider` | `noop` | `noop` returns `ErrNotSupported` for Execute/Get/Adjust. `grpc` requires `financial_core.provider=grpc`. |
| `infrastructure.task.scheduled.merchant_settlement_execution` | disabled | Handler `merchant_settlement_execution` runs `ProcessDue`. |

While the transport is unsupported the worker releases every claim back to
`pending`, records nothing as sent or succeeded, and reports `NotSupported`.

### Activation hooks

Both activation paths in `contractuc` call
`merchantsettlementuc.QuoteActivation` before the Financial Core entitlement
call (no DB transaction is held across the call), send the quoted commission
as `merchant_transaction_fee_amount_minor` with `merchant_payable` left gross,
and then call `RecordActivationTx` inside the transaction that binds the
entitlement. The schedule anchor is `contracts.activated_at` (FC-authoritative
paid time) on the payment path, and the local finalize instant on the
merchant-funding path.

### Open Financial Core blockers

1. Confirm Option A: `merchant_payable` = gross and
   `merchant_transaction_fee` = commission, net payout = gross − fee.
2. Ship `MerchantSettlementService` (Execute / Get / Adjust) with idempotency
   by `idempotency_key`, and `AlreadyExists`/`FailedPrecondition` semantics for
   in-flight and already-succeeded keys.
3. Confirm that the contract cancellation FC accepts also reverses the
   merchant entitlement; BNPL does not send a separate reversal.
4. Define clawback/recovery semantics for `AdjustMerchantSettlement` (BNPL
   records `recoverable_amount_minor` and does not offset across purchases).

### Known BNPL gaps

- No producer calls `AdjustForRefund` yet (refund flow is not wired), and a
  failed Adjust is resubmitted only by replaying the same adjustment key.
- `failed` installments are not retried automatically; an operator resets
  them to `pending`.
- `FinancingPlanCode` is not yet available on the contract, so commission and
  settlement policy facts omit it.
- Contracts recognized before assessment was enabled have no plan.
- Refunds fail closed with a conflict while any installment is `claimed`,
  `sent`, or `failed`; the caller retries after the outcome resolves.
- The domain transition table lists `adjusted → canceled/adjusted` only, while
  `ClaimDue` (SQL) also claims `adjusted` rows. The SQL behavior is the
  intended one; the table should add `adjusted → claimed`.
