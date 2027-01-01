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
[`proto/financial`](../../../proto/financial) and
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
   A clean activation rejection is durable historical evidence, not the
   current result of that subsequent read. If the read is temporarily
   unavailable, its actionable failure is classified independently of the
   earlier rejection. The precise pre-dispatch Claim is released with durable
   backoff; the next eligible run looks up the Position again, without spending
   another activation dispatch token if a rejection is already journaled.
   ACTIVE with valid ID/version is required for payout; INELIGIBLE or a fresh
   NO_ACTIVE_POSITION after the rejection retains permanent review. A permanent
   lookup failure or financial evidence conflict remains a stop. A persistence
   failure joined to the original activation error is not presumed to be a
   clean FC rejection; the write budget limits activation, not eligible reads.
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
`payout_review_required` per installment; the plan payout summary distinguishes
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

## Persistent pre-dispatch retry and worker fairness

The installment's commercial `due_at` is immutable. A pre-dispatch dependency
failure releases the exact owned Claim and persists `pre_dispatch_attempt_count`
and `next_dispatch_at` in the same fenced UPDATE. The count is saturated at the
signed 64-bit maximum; no financial journal generation, command ID, receipt,
position ID, token, or immutable payload is reset. A retryable execution-in-progress
or classified concurrency outcome may defer the share without incrementing the
dependency-failure count. A worker canceled locally releases the owned Claim
without counting a new dependency failure; if the cleanup cannot commit, the
lease expiry permits recovery.

The nominal upper bounds for attempts 1 through 8+ are 30s, 60s, 120s, 240s,
480s, 960s, 1920s, and 3600s. Deterministic downward jitter derived from the
installment UUID and attempt count selects a whole-second delay in the range
80–100% of the nominal bound. This keeps the maximum delay at one hour,
including effective jitter at the cap. A scheduled worker, not a per-record
timer, retries eligible installments; the default worker interval is 10m.
The persisted timestamp is an earliest eligibility time, not a promise of
execution at that exact second.

Both claim and due-list selection use
`GREATEST(due_at, next_dispatch_at, claim_until)` (PostgreSQL ignores NULL
arguments) and a deterministic ID tie-breaker. A partial effective-eligibility
index covers auto-claimable pending/adjusted/claimed rows without a manual review
reason. Contract/plan eligibility, unapplied refunds, lease ownership and
`FOR UPDATE SKIP LOCKED` remain in force. Even if the worker interval exceeds
the retry delay, a repeatedly failed row has a fresh effective eligibility
time and therefore does not permanently displace older healthy due rows.
This does not promise a bounded wait when incoming eligible work exceeds the
worker's capacity.

Performance validation uses a disposable PostgreSQL 18.7 dataset with mixed
eligible, deferred, future, claimed, reviewed, sent, and terminal rows plus
plan/contract/refund joins. `EXPLAIN (ANALYZE, BUFFERS)` on the actual ClaimDue
CTE/UPDATE with batch size 100 and rollback verified use of the expression index
under a prepared generic plan. It replaces the existing due index rather than
adding another overlapping index. The test is a planner experiment with
representative row layout, not a production workload or end-to-end latency SLA.

The retry count remains diagnostic history; the pending retry date is cleared
when payout dispatch is durably authorized, the share is canceled, or it is
placed in permanent review. An adjustment retains the existing backoff for the
same share; backoff is not an in-flight financial instruction. Partial/full
refund and contract cancellation remain governed by their original locks and
financial evidence, not by the retry date. A permanent failure keeps its review
reason and excludes the installment from new automatic sends. On database
failure an uncommitted release or schedule rolls back together and the old lease
remains recoverable. A new owner/generation cannot be overwritten by an old
worker, and an already-authorized payout cannot be restored by this mechanism.

The worker logs the committed scheduled retry at DEBUG with contract, merchant
profile and installment IDs, failure class, attempt count, generation and next
eligibility timestamp, without exposing tokens or financial payloads. The
eighth dependency failure emits one WARN when the maximum backoff is reached;
subsequent retries do not continuously repeat this warning. Sustained transient
failure remains a retryable operational issue, not an inferred final financial
failure. The warning threshold is not the independent financial write budget.

## Automatic write budget and independent reconciliation

Each exact `ActivateNewPosition` and `RequestSettlement` command has a budget
of **eight total durable write authorizations**, including its first send,
not eight retries after the first. The count is the cardinality of the immutable
generation/token dispatch history under the existing execution-row lock. A
plain installment claim, a rolled-back binding/dispatch transaction and a
read-only RPC do not consume it. A committed authorization conservatively
consumes one even if the worker crashes or cancellation/circuit opening stops
transport before the provider handler is reached. The eighth failed attempt
persists `unresolved` and subsequent claims cannot authorize a ninth send.
The FC-specific gRPC Dial disables configured retries/service policy; the
local wire tests count actual generated service handler invocations rather
than assuming transport-level count equals application-level count.

A permanent pre-dispatch failure restores the exact former pending/adjusted
state and records a non-sensitive `manual_review_*` reason atomically under
the original claim and generation. The due queries exclude reviewed
installments. Permanent post-dispatch failures preserve the exact command and
reject automatic replays. A stale/duplicate review update does not increment
the count of newly recorded reviews. Neither review reason nor budget
exhaustion marks a payout failed, releases a debt or replaces a command.

For an already dispatched share with no acceptance, the existing capped
backoff scheduler may check local durable evidence; after review it cannot
send another financial write. A compatible generation-authenticated late
success can restore the exact receipt and project payout IDs locally; budget
review clears on accepted projection, not on a mere attempt. Real financial
conflict remains durable and fences dependent projection. Known payout IDs
use only the read-only status RPC; scheduled checks of successful payouts
remain independent and continue until an authoritative reversal or other
contracted final disposition. No read count converts a processing/unknown
payout into failure or adds to the write budget.

| Failure/evidence | Automatic retry and reconciliation | Review and financial meaning |
| --- | --- | --- |
| Local worker shutdown/cancellation before committed payout dispatch | Release owned claim with bounded cleanup where possible; lease expiry recovers failed cleanup; do not increment dependency-failure count | No new payout authorization; any prior activation write remains governed by its own journal |
| Dependency timeout, unavailable or temporary DB failure before committed payout dispatch | Atomically restore owned claim and persist retry eligibility/count when the database is writable | No new payout write authorization; an activation already authorized still consumes its own budget |
| Context cancellation/deadline after durable dispatch; remote Canceled, Unknown, Internal | Exact replay within budget when acceptance missing; known payout uses read-only status | Outcome may already exist; exhausted budget requires review |
| Unavailable, ResourceExhausted, circuit open/half-open refusal | Backoff and exact replay within budget; read-only queries remain independently scheduled | No authoritative proof of failure; authorization already committed counts conservatively |
| Aborted / retryable concurrency | Same immutable identity within budget; retry lookup as appropriate | No authoritative payment conclusion |
| PermissionDenied, Unauthenticated, InvalidArgument/OutOfRange, NotFound | Do not automatically replay immutable rejected write; known payout may be checked read-only | Distinct permanent review reason; absence/rejection is not proof no prior financial operation committed |
| FailedPrecondition | Do not replay generic rejected command; for activation only, a fresh eligible official lookup may establish the winning concurrent Position | Review if no winner; no destination/position substitution |
| Active Position ineligible, absent pinned destination, invalid local ID/amount, missing authoritative dependency | No new payout authorization; local validation review where permanent, transient prerequisite unavailability remains retryable | Preserve contract and obligation; no inferred replacement |
| Malformed write acceptance | Keep individually valid partial facts, replay exact command within budget | Ambiguous remote effect; exhaustion is not financial failure |
| Malformed read outcome / temporary status read failure | Safe read-only retry; cannot authorize a payout | No inferred status or absence |
| Idempotency mismatch, contradictory financial evidence | Never replay or consume conflicting result; preserve incident | Distinct integrity review, not budget exhaustion |

The write-budget check adds no claim-time query: it uses the execution row
already locked by the command runner. For a failed opted-in write the same
locked row is inspected before recording the result/releasing its lease. The
local late-acceptance path reads the immutable journal, locks the execution,
and creates the acceptance receipt only if there is valid full result
evidence. Projection and status application acquire the execution lock before
domain locks; this closes a race with late contradictory observations.
No network call occurs inside these transactions. An unsuccessful review
UPDATE inspects the current row only on the exceptional zero-row path.

## Worker financial outcome counters

`ProcessResult` distinguishes the seven authoritative financial outcomes:
Requested, Processing, Unknown, Succeeded, Failed, Cancelled, Reversed. A new
accepted status is counted once, and only after its transaction commits. For
example, a first FC REVERSED observation and a later SUCCEEDED → REVERSED
transition each increment only Reversed, while a first CANCELLED increments only
Cancelled. Duplicate or same-status observations, older or unorderable
observations, identity mismatch, and conflicting evidence do not increment a new
financial outcome. Conflict/review and reconciliation counts are independent
dimensions. Reconciled counts installments leased for reconciliation; Claimed,
Sent, Released, Unresolved, Mismatched and ManualReview describe worker
activity, not financial outcome totals. Structured task logs include each
outcome (including `cancelled_count`) even when another batch record fails.
The local historical installment status and economic accounting are unchanged.

## V10 candidate: settlement and payout evidence

The candidate BusinessSettlement, SettlementPositionLookup and
SettlementPayoutStatus protos match the imported BNPL contracts after
normalizing source paths, comments and language-specific code generation
options. The existing settlement lifecycle uses the same committed entitlement,
authoritative position scope, pinned destination, immutable per-share command
and receipt for POS, Online and Point Payment Link. Lookup is a read, not
authorization to create a position; a conflicting activation cannot be treated
as the winning receipt.

Financial Core may return a payout status without a transition timestamp.
Such observations, including UNKNOWN, remain in the payout history with a
null timestamp. They cannot replace ordered authoritative evidence, mark a
payout paid or failed, release allocated capacity or authorize another payout.
The accepted allocation remains unresolved until an orderable authoritative
observation establishes its disposition. Reconciliation resumes with the
original payout ID, and a subsequently confirmed success advances accounting
once. The PostgreSQL regression
`TestPostgreSQLSettlement_PayoutOutcomeCounterNullableUnknown` exercises
repeated timestamp-less reads followed by an exact successful observation and
its duplicate, using the real durable journal and settlement projection.

This establishes local contract and persistence behavior, not deployment or
live Financial Core registration of the candidate RPCs.
