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
