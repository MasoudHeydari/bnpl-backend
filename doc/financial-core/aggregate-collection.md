# Aggregate cash collection and atomic installment settlement

[نسخهٔ فارسی](aggregate-collection.fa.md)

BNPL selects the customer's recognized obligations and freezes the exact
CollectionPayment V10 snapshot. FC is the authority for payment intent, provider
outcome, accounting, allocation and receipt. The official
`parstis.financial.collectionpayment.v1.CollectionPaymentService` accepts a
stable `bnpl_repayment_batch` source and explicit Item, Component and Allocation
identities. Purchase upfront remains a separate CheckoutPayment operation.

Unchanged principal debt uses deterministic, versioned UUIDv5 identities derived
from the installment UUID for the item, component and allocation
(`pkg/core/collectionpayment/economic_identity.go`). Regrouping after
authoritative release or a local rollback changes the collection root/key, not
these economic identities or the established source type/version. A changed
claim or amount does not authorize generating a replacement debt identity.

The normal principal-only rule is resolved by
`repaymentbatchuc.PrincipalFinancialInstructionsResolver` in actual bootstrap:
`bnpl.principal.receivable_recovery`, version `1`, using the recognized contract
entitlement as FinancialClaimID, EntitlementReference and RecognitionReference.
FundingShares are empty and FundingShareID is absent; no artificial funder is
invented. Customer-payable charges require their own approved financial allocation
authority; the principal resolver fails closed rather than ignoring them.

New payment admission uses the fixed typed policy `paymentlimits/v1`: cash payment ceiling 2,000,000,000 IRR (200 million tomans); Collection accepts 1–100 items, up to 8 components per item and 200 in total; up to 8 allocations per component and 400 total. The unified contract request ceiling is 256 KiB; FC estimated response ceiling is 512 KiB, not an invented local estimate. The policy applies to new payment commands, not historic recovery.

Single installment, chronological customer-wide installment selections (same-day subsets allowed), and Pay Next Month
use the same durable batch and claim pipeline. The single entry retains server
priority and channel; group selection retains the all-overdue rule. The browser
supplies installment IDs, not economic components. The claim transaction
revalidates ownership, exact economics, outstanding principal, charges and prior
unresolved payments; no external RPC runs inside it. The existing single API
returns a local collection ID, not a fabricated legacy attempt.

Prepare commits the immutable acceptance fingerprint, times and snapshot revision.
Get/Start observations must carry a positive monotonic aggregate revision distinct
from the snapshot. The first Start command revalidates the current customer and obligation under
the existing claim/customer/item locks before binding one immutable key,
provider and return URLs. An exact recovery of a previously bound command does
not reinterpret a newer local obligation as authority to create a new command. Unknown or rejected outcomes retain claims; only authoritative
never-bound evidence and FC release receipt authorize release. Exact recovery
preserves the original source and key; no automatic legacy fallback. A definite
operational refusal waits for repair and explicit exact retry; timeout is not
evidence of absence. FC candidate Start readiness remains an external gate.

## Recovery scheduling and customer action

Due work is reserved in a short PostgreSQL transaction ordered by
`(next_reconciliation_at, id)` with `FOR UPDATE SKIP LOCKED`. The generation
and reservation deadline fence only the scheduling update: two minutes of
reservation, bounded retry backoff (maximum five minutes). A failing old root
cannot monopolize a limited batch, and an expired worker cannot overwrite a
newer reservation. No remote call happens under the scheduling transaction.
The immutable financial command and authoritative posting guards remain separate
from this lease. Both API and worker Prepare and Start dispatch use the
existing durable financial-command execution journal: exact immutable identity,
lease and generation are committed before the RPC. A stale negative source
lookup cannot authorize a new Prepare after a definitive refusal. Definitive rejection is recorded
against the currently locked Batch and cannot be erased by a technical queue
claim or a later ambiguous result. A read-only worker must not dispatch while
a valid execution owns the command or automatically retry a definitive rejection.
Explicit exact retry still needs the existing authoritative never-bound evidence.

Claim generation is not a count of consecutive failures. A separate durable
failure count is incremented only by the exact outstanding claim's failure
schedule; a successful observation resets it. Normal polling and operational
review intervals stay distinct. The claimed reconciliation path leaves failure
schedule ownership to the outer worker, which applies the existing 30-second
base and five-minute cap. A CAS with a superseded generation, deadline or count
cannot overwrite newer work, including equal deadline values. Real database
errors are returned, not treated as benign supersession. Transient, ambiguous, definitive/configuration and conflicting
evidence failures retain the original claim unless the existing authoritative
release rules are satisfied; retry scheduling reasons are not financial outcome
codes. `NOT_FOUND` alone does not prove an operation was never dispatched.

One customer-action gate serves Get, Start and recovery/retry projections. It
requires the current, locally bound accepted snapshot and attempt, eligible
state and unexpired authoritative action. A positive predecessor receipt,
conflicting evidence, a superseded attempt, or an unavailable local fence
suppresses the redirect even on exact replay. Never reuse an old URL merely
because a prior response contained it.

## Accounting wake-up through Kafka

The existing financial events Kafka subscription accepts
`financial.collection-payment.accounted.v2` from `financial.events.v1`, with
`x-event-type`, `x-event-id` and the typed snapshot ID/revision, applied payment
intent/attempt, journal entry ID, amount and currency. `snapshot_id` denotes
FC's CollectionPayment ID, not BNPL's local root. A notification is a wake-up,
not proof of monetary success. Validate the event against authoritative Get and
local immutable economics, then call the same locked posting path as polling.
Journal ID is a locator, not a substitute for the allocation posting reference.
Neither notification nor acknowledgement authorizes a fresh financial command.

The existing integration Inbox records the canonical event identity. A replay
of the same event cannot reapply effects; a different payload using the same
ID is recorded as an identity conflict. Distinct events still share the same
financial allocation and settlement guards. Malformed or conflicting evidence
is quarantined by the existing consumer; missing visibility, dependency or
transaction failures remain retryable. Acknowledge only after successful
handling or durable quarantine. A lost commit acknowledgement and a delayed
notification are safe because polling and Kafka converge on the same local
transaction. Polling remains independent of broker availability.

## Concurrent local lifecycle and contract boundaries

An active Collection claim prevents contract cancellation from marking the
contract canceled or releasing its exposure before the claim is resolved.
Cancellation that has already won the local ordering prevents a new claim.
A merchant commercial refund is not proof of buyer repayment; actual changes
in recognized obligation are independently checked before the first Start.
Previously authorized commands retain their recovery identity. No unsupported
buyer write-off, compensation, or substitute payment is introduced.

The supplied SEP V10 candidate documents controlled `NEVER_DISPATCHED` and
`UNRESOLVED_AFTER_WINDOW` admission, an immutable operation identity, and the
primary receipt-first response. Retry does not extend expiry. The current BNPL
snapshot TTL is ten minutes; whether FC permits replacement after local expiry,
and the authoritative provider window, need explicit external confirmation.
Identity stability across retry is not a claim that two independently captured
bank payments can be attributed or compensated: the supplied contract does not
provide a second authoritative collection allocation/compensation mechanism.
Do not design one from fake-provider behavior.

FC's SUCCEEDED + POSTED and exact receipt/allocations are required for local
success. Validate every allocation and posting reference; provider payment alone
does not mark Paid. A historical primary receipt can win after a technical
replacement without falsely marking the replacement successful. BNPL commits
the verified settlement, per-installment financial effects, exposure release and
claim release atomically. Conflicting definitive receipts are retained as
`financial_evidence_conflict`, never silently applied again. Only principal
changes financed exposure.

### Reversal observations and historical posting

The versioned Collection status response carries independent bank reversal
evidence and original posting facts. A provider reversal is not proof of
accounting reversal. The gRPC adapter retains the authoritative reversal
identity, original attempt (including an earlier applied SEP attempt), money,
observation time and independent posting outcome. A canonical reversal status
without detail is recorded as aggregate evidence, never assigned a fabricated
reversal ID.

A verified observation is recorded under the existing batch lock in the same
transaction as its monotonic aggregate revision and review marker. The
insert-only `repayment_batch_reversal_observations` table deduplicates exact
observations by batch/revision/evidence fingerprint; conflicting identities and
valid late observations do not erase previous evidence or lower the aggregate
revision. A posted batch remains Posted; original settlement/allocations,
installment Paid, claims and exposure effects are unchanged. Original
accounting evidence is independently checked against the durable settlement.
A pre-posting reversal preserves outstanding claims and enters review; same
or older contradictory success cannot authorize posting. A genuinely newer,
unambiguous and fully verified SUCCEEDED + POSTED may still be applied once
under the existing posting contract, retaining reversal review evidence.
A nondefinitive response, timeout, replay or later clean result does not clear
the previously recorded incident.

The existing accounted notification is only a wake-up to canonical Get. It
can safely record reversal evidence when that authoritative response arrives;
mismatched event identity does not become successful processing. In the
accounted notification path, an immutable reversal identity/money conflict
or contradictory historical posting evidence is terminal only after both
the new evidence and the exact event's failed Inbox disposition commit in the
same local transaction. The normal posting or exposure effects remain
unchanged. A rollback, a lost commit acknowledgement, an Inbox finalization
failure or a transient FC/DB error does not authorize an early offset ACK.
A later retry discovers the committed failed Inbox even if FC now reports a
clean result. A stale aggregate revision alone is not a durable contradiction
and remains retryable; a general conflict code is not a quarantine classifier.
The subscriber uses the existing quarantine publisher and acknowledges the
source offset only after successful publication. If publication succeeds but
the acknowledgement is lost, a repeated quarantine has the same deterministic
source group/topic/partition/offset identity. This is at-least-once delivery,
not a distributed exactly-once claim.

The official contract defines response evidence but does not demonstrate a
dedicated post-posting reversal notification or guaranteed runtime delivery.
No new event type, financial compensation, debt reopening, refund, collection
replacement, or polling of all historical Posted batches is introduced.
Guaranteed production discovery of a new reversal remains an FC integration
question, not a reason to manufacture a financial or notification contract.

Customer GET /installments exposes unresolved claims; GET /payments returns
finalized legacy attempts and actual committed Collection allocations with local
receipt/collection IDs. Neither exposes provider identities. See the existing
[English](../frontend/bnpl-frontend.en.md) and
[Persian](../frontend/bnpl-frontend.fa.md) frontend documentation.

Paid is permanently closed. No residual-charge/charge-only repayment is supported.
Historical paid-with-outstanding-charge records are integrity findings, reported
read-only and requiring explicit reconciliation; no second payment or silent
historical rewrite is manufactured. Full rule, migration, locking and verification
contracts are in [database-invariants.md](../architecture/database-invariants.md).

Zero, negative and invalid economics have explicit safe lifecycle handling. New
incompatible issuance is blocked, existing obligations retain history/exposure,
automatic wrongful default/communication is suppressed, and precise reconciliation
blockers are exposed. The existing generic ReverseMerchantEntitlement RPC has
reversal economics; a safe funded noncash write-off/application contract preserving
merchant economics is not confirmed by the current BNPL integration. No unsupported
RPC or guessed financial success is introduced.
