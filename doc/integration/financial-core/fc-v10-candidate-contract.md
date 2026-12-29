# Financial Core V10 candidate contract

## Provenance and compatibility

The supplied FC-BNPL-contract-candidate-V10 handoff identifies FC PR #527,
source SHA `6a4c71003901ba6adcd8ac2d608049f814580cd0`. Its README and package
manifests describe candidates, not evidence of publication, LAN readiness or
authorized monetary operations. V9/V10 preserve the wire contract. The
Checkout manifest identifies 2.4.0; the Proto header still says 2.3.0. The
manifest and actual descriptor, including field 14, identify the imported
revision; the upstream comment is retained verbatim.

BNPL internal regression checkpoint:
`51f37bfd0fe79e2e07f7625fcce8e59436e96a05`. The package and nested checksums
were verified before import. The required contents are in the existing
`proto/financial` hierarchy; the supplied packet is not tracked. The only
source adaptations are removal of Java generation options, the existing Go
package mappings, and local import paths; Protobuf package names remain
unchanged. `make proto` ran twice with identical generated file SHA-256s.
Descriptor equality was checked against all eight packaged file descriptors
compiled from the supplied include tree, normalizing local file names/imports
and removing only language-generation options. No existing field, enum number,
service or method was removed or changed in the additive versions.

| Contract | Existing RPCs | Added RPCs | Additive wire changes |
| --- | --- | --- | --- |
| CheckoutPayment 2.0 to 2.4 | CreateCheckoutPayment, GetPaymentStatus | AdmitSepRetry, CreateSepReplacementCheckout | 4 messages, 4 enums, 33 fields including request field 3 and response fields 7–14 |
| CollectionPayment 1.0 to 1.1 | PrepareCollectionPayment, StartCollectionPayment, GetCollectionPayment | ReleaseUnstartedCollectionPayment, AdmitCollectionSepRetry, StartCollectionSepReplacement | 8 messages, 4 enums, 50 fields; RELEASED=10; response fields 16–18 |
| FinancingCancellation 1.0 | None | ApplyFinancingCancellation, GetFinancingCancellationStatus | 5 messages, 14 fields; committed receipt with debt adjustment and optional wallet refund |
| BusinessSettlement v1 | ActivateNewPosition, RequestSettlement, RequestApprovedSettlement | None | Identical |
| SettlementPositionLookup v1 | LookupSettlementPosition | None | Identical |
| SettlementPayoutStatus v1 | GetSettlementPayoutStatus | None | Identical |
| CollectionObligation v1 | PrepareCollectionObligation | None | Identical |
| Common v1 | No RPCs | None | Identical |

Counts include the fields of new messages. Other FC contracts already in the
BNPL repository but not supplied in this packet are left unchanged.

## Financial authority and presence

- Checkout status read has optional payment_attempt_id on the request (3).
  Response fields 7–10 and 12 are explicitly optional; field 11 is a
  Timestamp message with presence; admissions (13) and receipt-first
  accounting (14) are messages with presence. The absence of retry_allowed is
  not permission. Intent status, historical attempt status/finality and
  authoritative accounted receipt are separate. A successful attempt ID
  without accounted receipt does not establish receipt-first accounting.
- Collection adds reservation_released_at (16), sep_retry_lineage (17) and
  receipt_first_accounting (18). RELEASED means an unstarted reservation was
  released; it is not collection or repayment. A replacement does not change
  the stable item source or duplicate the economic debt. For posted success,
  apply the exact posted allocations once; preserve historical intent and
  attempt states, including an old attempt whose receipt arrives late.
- Financing cancellation accepts a stable operation source and entitlement
  reference for both Apply and Get. Only a committed, matching receipt
  evidences debt adjustment; a timeout or Get NOT_FOUND is not proof of no
  effect. Zero-upfront candidate is supported by the packet; refund to wallet
  is not approved for actual operation. No BNPL treasury restitution API is
  provided. No invented monetary effects are permissible.
- Payout status is read-only. REQUESTED, PROCESSING and UNKNOWN are not payout
  success; FAILED/CANCELLED and REVERSED retain their authoritative distinct
  meanings. An absent persisted timestamp is not replaced with local time.

## Commands, retries and structured errors

Transport authentication determines the source service. The stable business
source and request payload, operation/admission identifiers and idempotency
keys must be preserved across replay; a timeout is never authorization for a
new command. Both SEP retry modes require FC admission and matching consent,
disclosure version, previous attempt/intent and operation identity. Local
elapsed time alone is not authorization. A recorded unconsumed grant can be
rejected when a positive receipt fence is committed before consumption.
A consumed grant replays the same result, never a second replacement.

For the Checkout and Collection retry RPCs the handoff specifies ErrorInfo
domain financial, with reason families `financial.sep_retry.*` and
`financial.collection_sep_retry.*`: INVALID_ARGUMENT invalid_request,
NOT_FOUND not_found, FAILED_PRECONDITION not_enabled/risk_policy_disabled/
not_eligible, ALREADY_EXISTS operation_conflict and UNAVAILABLE
outcome_unavailable (authoritative read/exact replay). Authentication and
permission errors do not disclose a foreign owner. Financing cancellation
documents receipt_not_found, repayment_activity_exists,
repayment_history_unknown and wallet_refund_not_supported in the
`financial.financing_cancellation.*` family. Do not parse error message text
as structured evidence.

Browser returns and Kafka events are reconciliation hints, not a substitute
for authoritative FC reads and durable financial evidence. The candidate
handoff expressly distinguishes positive evidence pending accounting from
committed economic allocation: both fence new retry/verify, only the latter
proves the financial application. Unresolved historical results remain
recoverable. Adapter and application lifecycle implementation must preserve
these distinctions; importing the generated messages does not implement the
runtime or prove LAN compatibility.

The descriptor-complete local fake configuration initially declares the new
methods error-only until their stateful runtime operations are implemented in
the subsequent integration phases. This is not a claim that the complete
runtime is ready. No static success is accepted for those financial commands.
Both development and production focused generated-client/adapter/config tests
and the explicit Proto presence regression pass.

## Checkout receipt-first application and recovery (phases 9–11)

- Each admitted SEP replacement retains the stable contract source, original
  collection obligation, amount/currency and immutable attempt lineage. The
  selected historical intent/attempt status is not the accounting result.
- A positive-but-unaccounted FC observation is retained as
  `financial_positive_observed_at` (BNPL observation time, not bank debit time).
  It fences new admission, consumption, customer action and local exposure
  release for that debt, without posting payment, recognition or settlement.
- The independent `receipt_first_accounting` proof identifies its actual
  applied intent/attempt and authoritative accounted amount/time. BNPL checks
  the original source, installment, collection obligation, chain of admitted
  predecessors, amount and currency under the existing customer/contract
  transaction locks. The original invoice can be shared across **linked SEP
  replacements only**, as required by the published replacement contract.
  A missing applied locator is retryable; the latest attempt is not a fallback.
- The exact primary receipt ID and accounting time are immutable on its actual
  PaymentAttempt; the database separately enforces one primary receipt and
  one successful application per installment. The normal activation,
  installment, credit, entitlement and outbox mechanisms are reused. Other
  historical attempts remain independently unresolved until FC evidence says
  otherwise. A conflicting receipt preserves the authoritative evidence and
  enters reconciliation; it never overwrites the first application.
- A receipt may be reported on either historical intent after the original
  Kafka wake-up. The Inbox preserves the original hint and authoritative
  receipt; financial application is idempotent by the actual receipt and stable
  debt. The existing checkout/allocation deadlines remain unchanged;
  out-of-window accounting evidence is retained for reconciliation, not used
  to fabricate a bank debit timestamp or release exposure.
- The existing payment-attempt reconciliation worker recovers only already
  dispatched ambiguous SEP commands and successful receipts needing local
  attachment. It reuses the exact journal command, payload and idempotency
  identity under the existing dispatch lease and attempt budget. A recovered
  unconsumed admission closes its predecessor but never automatically
  authorizes replacement. An expired or superseded replacement response may
  bind its exact historical handles for Get recovery, without exposing a
  customer-action URL or changing another attempt's outcome. No timer
  authorizes a new payment.
- Development-only fixture state distinguishes positive provider evidence from
  the single committed primary accounting receipt and keeps separate historical
  status for each intent. Additional bank-positive attempts do not generate
  another primary allocation. Treasury restitution of excess funds belongs
  to FC and is not simulated as BNPL money movement.

These local implementations and test fixtures are not evidence of live FC
candidate deployment, actual funds, or LAN interoperability.
