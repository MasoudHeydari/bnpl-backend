# Checkout payment retry invariants

The public Checkout confirm endpoint is the same for the initial payment and
every explicit buyer retry. These rules apply to POS, Website, hosted checkout,
Outlet Payment Link, Point Payment Link, and authenticated continuation. The
backend owns financial identity and predecessor selection.

## Public transport and authorization

- The client MUST generate the HTTP `Idempotency-Key` for the first confirm and
  each distinct explicit retry. The key must be 1–256 bytes after trimming;
  missing, empty, repeated and comma-joined ambiguous headers are rejected.
  The server MUST NOT issue a retry-specific key, token, or extra public
  version. The former `retry_payment_token` is not part
  of the request/response contract; clients MUST NOT send an internal PaymentAttemptID.
- For a network replay the client MUST keep the same key and business payload.
  OTP is transient authentication evidence, not the financial identity. All
  existing OTP, authentication, permissions, ownership and generation checks
  MUST remain. Only OTP-required channels include an OTP in the existing body.
- GET/status MAY report `retry_payment_available` and/or `next_action=retry_payment`.
  This is observational, not final admission. The server MUST revalidate
  the purchase before authorizing a replacement. Use the existing status/poll
  endpoint after a lost response or consumed OTP; a consumed OTP MUST NOT
  authorize another public operation. Unknown financial results require recovery
  and reconciliation, not a new key.

Example request to the existing hosted confirm endpoint:
```http
POST /api/v1/checkout-sessions/{token}/confirm
Idempotency-Key: 550e8400-e29b-41d4-a716-446655440001
Content-Type: application/json

{"evaluation_generation":1,"otp":"123456"}
```

Authenticated Payment Link confirm uses the same header and generation without
the purchase OTP. Neither response nor request contains a replacement credential.

## Command identity, predecessor, and concurrency

- A known command MUST resolve its original durable PaymentAttempt under
  `checkoutPaymentIdempotencyKey` and the installment-scoped unique index,
  never the latest row just because the original failed. An original Confirm
  remains bound to its original confirmation Saga/Point claim; it is not a
  replacement. An unseen command MAY target the current eligible failed
  attempt. New attempts MUST retain `retry_of_attempt_id`, not create a new
  contract or duplicate exposure.
- At most one active/unresolved initial payment attempt, at most one replacement
  per predecessor, and at most one succeeded attempt per installment are
  mandatory. Retry MUST NOT proceed after success, paid/applied evidence,
  unknown result, unresolved failure/cancellation, reconciliation or manual
  review. The previous terminal failure/cancellation MUST be definitive.
- Keep the immutable payment snapshot, financial idempotency key and command
  receipt for infrastructure recovery. New buyer retry is distinct from
  infrastructure retry; it MUST NOT reset existing infrastructure retry
  budgets. Do not invent a retry count cap for explicit buyer retries.
- Internal fencing MUST survive removal of public fields: generic retry holds
  the selected attempt locally and rechecks `current.ID` under contract and
  attempt locks. Point retry captures the current ID in its first server read
  (including the GET used internally to classify the Point HTTP confirmation),
  carries that observation through subsequent ownership/offer reads, resolves
  known commands first, and rechecks the ID after external admission under
  its transaction locks. OTP continuation carries the attempt observed
  under OTP locks internally. An initial command waiting for an existing Saga
  or claim MUST NOT turn into a replacement without a new admission.
- New retry admission MUST revalidate contract deadline/state, session,
  customer/credit-owner binding, credit and guarantee, merchant/source,
  current legal agreement and applicable Point/channel/settlement evidence.
  It MUST NOT change amount, currency, installments, frozen destination or
  policy. Preserve the existing lock order and transaction boundaries. No
  external calls inside database transactions. A correct OTP for an unseen
  replacement MUST NOT be consumed if the already-visible local credit state
  fails admission (including revoked/expired account or insufficient credit).
  Read the current account and frozen allocation without new row locks in the
  OTP transaction, after code verification and known-command classification.
  The later financial transaction MUST repeat the authoritative locked check;
  a state change after OTP consumption is still rejected at that boundary.
- Merchant funding without upfront payment MUST NOT fabricate an initial
  PaymentAttempt or duplicate entitlement. Preserve late or contradictory FC
  evidence and defensive reconciliation even though the business assumption
  supplied by the owner is that FC never confirms financial success after an
  authoritative terminal failure/cancellation. Tests with Fake FC do not prove
  that assumption for the real service.

### Three distinct scenarios

1. K1 was recorded as B after A failed. Replaying K1 after B fails accesses B;
   it MUST NOT create C, even if a fresh OTP is presented.
2. A new K2 has never been recorded and first enters processing after B
   definitively fails. If current admission succeeds, C may be created with
   B as its persisted predecessor. The browser need not identify B.
3. Two overlapping new commands K1 and K2 both observe failed A. K1 commits B.
   Even if B fails before K2 resumes, K2 MUST NOT be retargeted to C.
   A known command is checked before the stale-predecessor conflict, so
   simultaneous replay of K1 still converges on B.


## Transaction failure and recovery

Local rollback and ambiguous commit are different outcomes. A rejected
transaction MUST NOT leave a partial Attempt, item snapshot, key/lineage,
Contract change, released Credit Owner Claim or outbox event. The same buyer
key can be retried after rollback. A committed Attempt whose acknowledgement
was lost MUST remain addressable by the original key, even across a new
connection pool or UseCase. Do not select another predecessor or regenerate
its financial identity, request fingerprint or payload.

FC submission and PostgreSQL commitment are not one distributed transaction.
When FC commits its PaymentSession but BNPL cannot persist the response, the
existing durable reservation/lease and recovery rules MUST retry only the same
FC identity and payload; no new Attempt or financial operation is authorized.
After a lost acknowledgement of a successful result commit, replay MUST use
the stored Attempt and Contract payment metadata without another FC Create.
Distinguish RPC attempts from unique committed FC PaymentSessions; resending
an identical idempotent RPC is not a second payment. Do not restore or mutate
previously persisted successful evidence based only on a transport error.

Regression evidence in `test/e2e/checkout_commit_fault_test.go`:

- `TestE2E_CheckoutReplacementTransactionFaults` exercises the real generic
  Checkout UseCase, actual authenticated Outlet HTTP and published Point HTTP
  paths, each with a resolved failed predecessor and five separate faults:
  ordinary pre-COMMIT SQL rejection, deferred-constraint COMMIT rejection,
  successful Attempt commit with lost acknowledgement, deferred result COMMIT
  rejection after Fake FC success, and committed result with lost
  acknowledgement. An isolated PostgreSQL AFTER INSERT trigger rejects the
  attempt item write; a deferred constraint trigger rejects the real COMMIT.
  A test-only pgx QueryTracer confirms whether the failed SQL is the item
  INSERT or COMMIT before adapter error mapping. Independent PostgreSQL
  connections assert the persisted state. The lost-ack test Pool decorator
  lets the real transaction commit, independently observes the committed row,
  and returns a synthetic error to the application; it does not simulate actual
  lost network packets. No production fault hook is added.
- Each channel starts with one failed Attempt and ends with six unique Attempt
  identities and six Fake FC PaymentSessions across the five replacement
  commands, with seven CreateCheckoutPayment RPCs in total (one identical
  replay after FC result rollback; the initial link RPC is counted separately
  from the instrumented replacement calls). Neither local rollback nor the
  local lost-ack boundary sends a new payment write before commitment. The
  same command never creates another Attempt on replay. The Contract count,
  existing Credit Owner Claim ID and exposure stay unchanged, no entitlement
  is created, and rejected Attempt transactions do not persist new outbox
  events. Generic recovery uses a fresh physical PostgreSQL pool; the link
  tests rebuild UseCases and HTTP routing and retain only the original Fake
  FC provider receipts. These are isolated recovery tests, not a real FC or
  production-service restart.
- `TestE2E_InitialCheckoutAttemptPreCommitRollback` uses a transient PostgreSQL
  SQLSTATE 40001 rejection in the first Attempt item transaction: no Contract
  or Attempt or FC payment exists afterward, and the original confirmation
  Saga and Credit Owner Claim survive. A new worker and PostgreSQL pool resume
  the same Saga and key to exactly one Contract, Attempt and FC PaymentSession.


## OTP consumption and authoritative payment results

For linked Hosted checkout, an active submitted payment can coexist with a
fresh OTP. A known command may resume it; an unseen key cannot authorize a
replacement. An authoritative success committed before OTP authorization must
block the command without consuming a correct challenge. Pending/unknown
financial evidence similarly cannot authorize a new payment. A duplicate
resolved failure is not a new financial result and does not invalidate an
otherwise eligible replacement. A success after authoritative terminal
failure is contradictory evidence, not an ordinary retry transition.

The linked OTP transaction takes Saga, Contract, PaymentAttempt,
CheckoutSession and OTPChallenge locks in that order. Checkout payment result
processing with Collections coordination takes CustomerProfile, Contract,
Installments, PaymentAttempt and CheckoutSession. Linked continuation MUST
NOT acquire CustomerProfile row locks after those application locks. The
locked session association, immutable profile identity enforced by
`customer_profiles_identity_immutable`, and existing foreign key allow an
ordinary profile read under that transaction. Compare both customer IDs with
CRS preflight; this does not remove identity, phone, generation, eligibility,
financial or ownership checks. Initial unlinked purchase keeps its existing
customer lock. Linked `beginConfirm` also reads the immutable profile without
acquiring the reverse-order lock; it is a replay/continuation, not fresh
admission. Final financial admission retains its authoritative locks.

OTP consumption and confirmation are separate committed local transactions.
If the OTP commits and a result wins before confirmation continues, status
polling is the recovery path; never restore a consumed OTP or initiate an
additional payment to compensate for a lost response. An eligible later
attempt requires a fresh OTP and an unseen client key, whereas replay of a
known key preserves its financial identity. A committed payment cannot be
replaced merely to recover a response. Wrong codes consume the verification
attempt budget; a correct code rejected by an already-visible local blocker
does not. No external financial RPC belongs in the OTP transaction. These
properties do not imply distributed atomicity between BNPL and FC.

`TestE2E_HostedOTPPaymentResultRace` in
`test/e2e/otp_payment_result_race_test.go` exercises real PostgreSQL locking,
actual Hosted HTTP confirmation, Fake FC and production-order Collections
coordination. Before the fix, deterministic gates reproduced two SQLSTATE
40P01 deadlocks: around MarkVerified and after the OTP transaction committed.
The regression covers result-first, OTP-first, simultaneous, unknown command,
after-commit, duplicate failure and reconciliation cases, with independent
row-state assertions and bounded barriers rather than sleeps. Website uses the
normal fixture; POS exercises the same Hosted path with a test-only identical
SQL/typed scan for GPS lookup because the unrelated original repository scalar
scan panics before selection. That workaround is not a production GPS fix or
proof that the complete unmodified POS creation flow passes. Preserve this
separation when evaluating the scope of the regression.


## Verification

Key implementation: `contractuc/checkout_payment_attempt.go`,
`contractuc/point_payment_retry.go`, `checkoutsessionuc/external_confirm.go`,
`checkoutsessionuc/confirm.go`, `checkoutsessionuc/point_confirmation.go`,
and `checkoutsessionrp/point_buyer_session.go`. Preserve the existing
PostgreSQL constraints and triggers in `000_schema.sql`. Test with isolated
PostgreSQL and Fake FC, never a working database or live financial operation.
Run focused tests for changed packages and E2E retry/recovery/concurrency;
run the full suite once at final HEAD. Check REST architecture rules in
[rest-resource-architecture.md](rest-resource-architecture.md).
