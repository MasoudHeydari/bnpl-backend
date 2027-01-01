# Historical credit accounts

A credit owner has one effective allocation period. Its identity advances on
personal-to-organizational transitions, organizational membership changes,
and a return to personal. Suspend and reactivate change authorization
without rolling the period. Pending personal memberships block purchase
without silently converting the owner to organizational scope.

Each credit account is bound to an immutable tuple (owner, generation,
currency, kind), with its effective scope and optional organizational
membership. PostgreSQL determines the tuple from the locked owner at insert.
A current account lookup also requires a matching owner generation. Same-
period renewal writes the existing account; a previous period requires a
new credit decision and a new account. No existing enrollment crosses this
boundary. Historical contracts, installments and exposure continue to use
explicit account IDs; an authoritative settlement does not replenish the
current account.

To read current state for a write, lock the owner alone first and query the
membership in the next statement in the same READ COMMITTED transaction.
The membership writer acquires the same owner fence. A joined FOR UPDATE
query cannot substitute for these two statements: the joined membership
snapshot may have been taken before the owner lock was acquired.

Scope transfer counts unpaid installments, open contracts, unresolved payment
attempts, batch repayments and active claims, checkout claims and exposure.
No payment network call may run inside the source transaction.
