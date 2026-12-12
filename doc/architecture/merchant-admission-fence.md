# Merchant admission at first checkout obligation

An offer, Payment Link, or `confirming` checkout claim does not authorize future
creation of a Contract. Both merchant-funding and first-installment paths perform
the same final admission before their first durable Contract insert. Existing
contracts replay and accept authoritative Financial Core results using immutable
financial identities and terms; those paths do not call the new admission gate.

- Outside a transaction or checked-out database connection, the candidate
  first-contract path resolves the authenticated customer and offer merchant/
  outlet binding, then obtains current Merchant and Outlet commercial facts.
  Identity, active commercial status, required sales surface and reference
  version consistency are required. A failed lookup is not a credit denial.
- Inside the same transaction that creates the Contract, the application first
  acquires the legal credit owner and (when organizational) sponsor fences.
  Within the merchant aggregate the order is MerchantProfile, MerchantOutlet,
  Merchant Reference version floors, then the exact financing plan parent.
  The PostgreSQL plan fence uses `FOR SHARE`, which blocks lifecycle writers but
  allows concurrent use by different merchants.
- The MerchantProfile row is the common fence for participation lifecycle,
  financing/channel eligibility and Agreement activation/replacement. Version
  floor observations before asynchronous projection still make older evidence
  unusable. Acquisition order within reference projection is merchant then
  outlet then version floors. Observation-only transactions do not request a
  merchant lock afterward.
- Under the fence, verify exact local merchant/outlet status and ownership;
  current published financing plan version and its approval; requested channel
  approval; the exact governing contract document identity and template
  revision; and present commission/settlement policies against the signed
  agreement's terms. Organizational commitments record the governing guarantee
  from the separately held sponsor fence.
- A deterministic restriction before the first Contract compensates the
  confirming claim. A technical/reference uncertainty receives bounded Saga
  retry; it does not fabricate transaction or payment failure. An existing
  commitment is never cancelled merely because later admission changes.

The system does not claim atomicity with the external Merchant service. It
fences every durable local observation and rechecks the Reference before new
commitments. External changes not yet visible to the Reference RPC or event
ingestion cannot be enforced locally.

The PostgreSQL suite detects actual waiters using `pg_blocking_pids` for
participation suspension, financing/channel revocation, same-template agreement
replacement, and separate plan activation. A delayed authoritative payment
activation after merchant suspension tests the historical boundary separately.
