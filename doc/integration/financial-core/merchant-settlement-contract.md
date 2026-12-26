# Shared merchant financial lifecycle (BusinessSettlement v1)

**Scope:** POS, Website and Point Payment Link use one merchant entitlement and
settlement lifecycle. Business admission, agreement/commission selection,
customer repayment, and schedule calculation remain BNPL-owned. FC owns
financial recognition, scope/boundary of a Position, allocation, payout and
provider execution. No old `ExecuteMerchantSettlement`/`GetMerchantSettlement`
worker runs in the application. No public checkout endpoint was introduced.

## Official contracts and deployment evidence

The locally provided FC packages are the source of truth: the settlement
readiness and business-settlement contracts from FC `4d7696e64`, the entitlement
response containing `recognized_at`, and Position Lookup/Payout Status reads
from `fcc7cdc83`. See the exact tracked `.proto` files under
[`proto/parstis/financial`](../../../proto/parstis/financial) and
[`proto/financial/merchantentitlement/v1`](../../../proto/financial/merchantentitlement/v1).
They compile into generated clients. Importing the packages does not prove that
a listener registers those methods, a workload has permission, or a provider
can execute a live payout. The previously confirmed LAN readiness read is not
proof of a financial write. No real financial operations were used for this
implementation's tests.

| Operation | Input/authority | Result |
| --- | --- | --- |
| `GetMerchantSettlementReadiness` | Merchant UUID; read-only | `ready` with destination UUID/version and observed time, or normal `not_ready` |
| `RecordMerchantEntitlement` | Stable contract source/version, customer, merchant, currency, integer economics and pinned destination | Entitlement UUID and original immutable `recognized_at`; transport replay metadata is not financial identity |
| `LookupSettlementPosition` | Entitlement UUID only; read-only | Active eligible Position ID/current version; no active Position; or active ineligible |
| `ActivateNewPosition` | Explicit no-active evidence; separate stable request and proposed Position IDs; expected version 1 | Accepted matching Position/version 2 |
| `RequestSettlement` | One stable installment request; exact merchant/entitlement/source, amount, currency, Position/version, destination/version and approved provider | Allocation, payout and attempt UUIDs; acceptance is not final payment |
| `GetSettlementPayoutStatus` | Accepted payout UUID; read-only | Matched payout, allocation, optional attempt, status and optional authoritative transition timestamp |

## Identity and transaction boundaries

1. Merchant readiness is read outside SQL transactions. Point uses its pinned
   financial confirmation destination; POS and Website pin official readiness
   before first recognition. An existing command reuses its original destination,
   even if the current readiness or deployment routing code changes.
2. The financial execution table freezes the command fingerprint and payload,
   claims an exclusive generation/token, and commits before sending. Receipt
   conflicts retain evidence and fence dependent writes. The exact original
   `recognized_at` (including nanoseconds) is stored in the financial JSON
   journal; PostgreSQL activation columns use their native microsecond precision.
   No-upfront schedules use FC recognition time, upfront schedules use the
   confirmed payment time.
3. FC Position Lookup establishes eligibility and current version. An active
   remote-only Position is usable without a fabricated local activation receipt.
   No-active permits one explicit durable activation. Ineligible, malformed,
   unauthorized and unavailable are never treated as absence. An activation
   `FAILED_PRECONDITION` requires an authoritative subsequent lookup of the
   winner; BNPL cannot infer scope from Merchant or acceptance point.
4. The existing due-installment worker takes a short lease and checks the actual
   contract, plan, immutable recognized economics and installment. After FC
   Position resolution, the shared command claim transaction revalidates the
   lease, amount, plan and refund fence. It commits the installment's `sent`
   disposition, command journal and immutable installment binding atomically.
   A failed pre-dispatch validation rolls all these writes back. The network
   send always runs outside the transaction.
5. Request acceptance is durably journaled and projects the three identities
   onto the installment. After an ambiguous send, only the exact persisted
   request may be replayed. A valid acceptance is recovered without another
   financial write; reconciliation reads the accepted payout ID. Generic
   permanent rejection is retained for review, not reinterpreted as authority
   to substitute a destination, version, provider, or request ID.

## Payout state and recovery

`requested`, `processing`, `unknown` are not paid. `succeeded` requires valid
FC status. `failed`, `cancelled`, `reversed` never free the original entitlement
allocation or create a replacement payout. Only genuinely unallocated scheduled
shares can be used; refund revisions cannot increase a later installment to
absorb a failed share. DB guards enforce nonincreasing scheduled amounts and
immutable accepted allocation/payout/attempt identity.

The payout status observation and append-only history are stored alongside the
historical installment state. Correlation is checked against the exact durable
receipt. Duplicate or stale observations cannot repeat economic effects;
same-timestamp contradictions and changed attempt identity without a contracted
explanation are kept for review. A missing transition timestamp is legitimate
wire evidence but cannot establish a chronological local transition; no local
clock is substituted. Successful payouts remain eligible for periodic read-only
reversal checks; there is no invented final reversal window. Reversal preserves
historical `succeeded_at` and original amounts while the current payout
projection removes the reversed share from confirmed paid and includes the
outstanding obligation. Commercial refund/cancellation snapshots and historical
recovery evidence remain separate from this effective payout view. Automatic
replacement and unsupported recovery writes are not part of BusinessSettlement
v1. Previously dispatched historical recovery observations remain read-only.

The merchant API exposes `payout_status`, `payout_status_changed_at`,
`payout_needs_review` per installment; the plan payout summary distinguishes
`historical_paid_amount_minor`, `authoritatively_paid_amount_minor`,
`reversed_amount_minor`, `residual_payable_amount_minor`, and
`effective_recoverable_amount_minor`. Historical plan/contract lifecycle status
is not current payout finality. Admin can inspect status history and accepted
allocation ID; merchant responses omit internal financial IDs and worker data.
GETs never initiate financial operations and existing permissions remain.

## Configuration and limitations

- `EXTERNAL_FINANCIAL_CORE_SETTLEMENT_PROVIDER_CODE` is a real FC-approved
  payout routing code, not the checkout payment provider. No real default is
  fabricated. The Development fake's explicit local success scenario is
  `bnpl-local-settlement-success`.
- `TASK_MERCHANT_SETTLEMENT_EXECUTION_ENABLED` configures the existing task;
  the runtime job uses only the official shared path. Its absence is not a
  fallback to a legacy payout adapter. Missing real provider configuration
  prevents new Point financial confirmation and automatic payout dispatch.
- `MERCHANT_SETTLEMENT_SUCCESSFUL_PAYOUT_RECONCILE_DELAY` defaults to 24h
  between read-only success reviews, not the end of reversal eligibility.
- The fee policy gate remains independent; nonzero merchant commission requires
  the explicitly enabled Option A transport contract. BNPL never substitutes
  zero for a nonzero policy. No real FC integration/write is claimed here.
- Live FC listener registration of imported reads, workload permissions,
  provider routing code and operational semantics for recovery, attempt change,
  and reversal observation without timestamp still require FC confirmation.

## Evidence and operator trace

The relevant records are `financial_command_executions`, `command_receipts`,
`merchant_commission_quotes`, `merchant_settlement_plans`,
`merchant_settlement_installments` and immutable commercial adjustments. The
installment carries accepted allocation/payout/attempt IDs and chronological
payout evidence. Command journals carry the precise Position proof and request
identity. Structured task counts and receipt-linked logs identify operations,
without banking data, credentials or complete payloads. Metrics must not use
contract/payout ID labels.
