# BNPL Merchant reference consistency

Merchant, Outlet and BNPL Participation aggregate versions are independent of each other and of `owner_version`. BNPL records durable version floors in `merchant_reference_versions` before processing lifecycle references. Observed floors never decrease, even when an account is absent or a projection transaction fails. Admission carries the identity and version tuple of a positive `GetOutlet` response; the local write transaction checks the tuple against durable floors. This prevents authorization from known stale data, not revocation racing across the service boundary before BNPL observes it.

New Partner checkout, Decision, confirmation claim and Terminal provisioning use this guard. Existing financial recovery and exact replays do not perform new admission. Direct Contract origination remains an explicitly deferred review item. Physical and virtual channels require their corresponding Reference presence.

The `merchant_reference_reconciliation` scheduled job is registered alongside enabled Merchant progress delivery, using the same configured execution backend. It runs on startup and every minute, claims up to eight accounts per execution with a five-minute durable lease, and limits each account's network operation to 30 seconds. Lifecycle and reconciliation share projection application. The scan is bounded to 1,000 pages of 100 outlets and rejects repeated tokens and duplicate IDs. Failed synchronization is retried after the lease; no absent outlet is deleted based on an incomplete list.

Progress delivery records `delivered` only for an exact matching successful snapshot. A later snapshot is not a receipt for an older payload. Ambiguous outcomes remain blocked pending controlled recovery or an explicit Merchant receipt contract. The existing revision-zero supersession contract is unchanged.

Deferred: BNPL-owned suspension/reactivation reporting (`TODO(MERCHANT_SUSPENSION_REPORTING)`) and authoritative FC repayment instructions (`TODO(FC_REPAYMENT_BATCH)`). Do not bypass the existing local guards.
