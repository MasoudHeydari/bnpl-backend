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

## Official Merchant & Outlet Reference v1

The commercial Merchant and Outlet versions come from two separate official
reads. No Merchant counter is inferred from an Outlet response. Runtime records
positive and negative status observations, checks both independent floors under
the transaction fence, and rejects same-version contradictory facts; a new
observation time alone does not change the facts. The legacy event counter is
recorded in a separate namespace and is not promoted to an official RPC floor.
Legacy events trigger a fresh reference read. No new Kafka contract is implied.

The authoritative contracting Subject is separate from the actor and internal
MerchantProfile. A known mismatch with the governing Agreement stops new
origination; existing obligations and completed replays keep immutable historical
attribution. See the [provider handoff](../coordination/merchant/reference-v1-contract-register.md)
for the provisional version assumption and live acceptance boundary.

## Local readiness reads (MO-R06-A)

Catalog and Participation Status read the profile, Agreement and latest durable official Merchant floor in the same read-only PostgreSQL snapshot. Only `reference_version` for the scoped Merchant counts; an event, Outlet or Participation counter is not that floor. A missing official observation preserves local validation without implying live verification. A newer floor distinguishes stale local facts from a confirmed Subject mismatch; it does not revoke authority, change an Agreement or affect obligations. After reconciliation, local attribution may recover for the same Subject without requiring issuance-time and current Merchant versions to match.
