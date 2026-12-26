# Organizational guarantee capacity

The business partner row is the transaction-scoped capacity fence shared by
all owners, credit kinds and currencies of one sponsor. It is not a cache or a
lease. A new limit or a new checkout uses the existing transaction from the
credit request, decision or contract; the guarantee checker never leases a
second connection. Administrative views only read a consistent snapshot.

## Lock order

Take any existing allocation-configuration fence, then the legal credit owner.
Take the business partner fence before locking an Agreement, a managed policy
family, or the CreditAccount used for the origination. When a flow already
took the immutable-owner-scoped customer profile under its owner fence, it
does not wait on another owner's profile. Revalidation re-acquires the owner
before the profile. Agreement mutation takes the partner before the agreement.
Membership mutation takes the owner and partner before its generation changes
or account expirations. Read-only checks do not substitute for this lock
discipline. Identity preflight remains outside SQL transactions.

The final check re-reads owner membership, partner status and applicable
guarantee in the same transaction. The validator uses its clock after the
fence is acquired so time spent waiting cannot extend a guarantee's window.
Guarantees are selected within the **actual credit currency**; the smallest
effective fully accepted ceiling governs when there are overlapping guarantees
of that currency. An invalid scope, absent guarantee or measured exhaustion
cannot authorize new credit. Technical faults never turn into a business denial.

## What counts

Accounts belong to their immutable original membership, not to the customer's
current organization. A usable current account reserves the larger of its
nominal limit and attributable outstanding principal. A historical, expired or
revoked account reserves outstanding principal only; a closed account is not
reopened across scope generations. A temporary membership restriction blocks
new use without releasing the nominal commitment of an otherwise current
account.

Outstanding principal for this check is booked account exposure plus
unbooked principal on a durable payment-pending contract, not the shopping
cart amount or mere checkout claim. An initial-payment contract counts the
principal remaining after its first installment; merchant funding counts the
whole financed principal. The database query observes pending status and
booked exposure in one snapshot. Applying the authoritative Financial Core
success replaces the pending amount with booked exposure atomically; it does
not add another commitment. Releasing principal, expiration and an already
authorized pending-to-booked transition do not create new sponsor capacity
requirements or impose current-guarantee checks on payments.

For a proposed limit, capacity is checked by replacing that exact current
account commitment with its projected value. An independent new account adds
its full commitment. The same domain calculation serves limit admission,
checkout and credit summaries. A renewal with zero change in nominal limit
may still increase commitment; it always needs an effective guarantee.

## Scope of verification

Verify cross-owner and cross-credit-kind contention, rollback, currency
mismatch, pending-to-booked transition, membership termination and agreement
lifecycle with disposable PostgreSQL. The membership/currency index excludes
personal accounts; the existing partial contract index bounds one pending
contract per account. The same partner row fence serializes that partner's
new authorizations, so test sustained latency with realistic partner skew and
concurrency before choosing a production capacity target.
