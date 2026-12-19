# Agreement governance and legal lineage

One previously activated and not superseded Agreement is the governing **head**
for each merchant cooperation scope and for each organizational sponsor/currency
scope. A head can be active, suspended, expired, or terminated. Only an active
head within its legal interval `[valid_from, valid_to)` authorizes new work. An
expired or terminated head still occupies the lineage slot; current resolution
never searches for an older usable row.

* An **initial** agreement has no predecessor, and can become governing only
  where no prior governing head exists.
* A **renewal** names the current predecessor and starts at or after its
  contractual end. An open-ended agreement has to be replaced or amended,
  not described as an automatic renewal.
* A **replacement** explicitly names the governing predecessor, fixes new
  accepted terms, and cuts it over only when the successor is activated.
* An **addendum** names the governing instrument or preceding signed addendum.
  It is an independently signed document with restated typed terms; following
  predecessor links identifies the original agreement. Runtime does not merge
  arbitrary fragments or guess the effect of an amendment.

Issuance and acceptance never overwrite a predecessor's PDF, accepted terms,
signed evidence, or original validity window. Signers can accept an issued
document before its effective start; the existing head wins until an accepted
successor is activated. A future-start instrument that already has the required
signatures can be activated by the authorized administrator via
`POST /admin/agreements/{agreement_id}/activate` when its start arrives. A
failed early call saves no successful command receipt. Replaying a successful
activation returns that original output without modifying current status.

Cutover first locks the appropriate existing party row, then the Agreement.
It validates the intended predecessor and historical/current commitments, sets
the predecessor's `superseded_at`, and sets the successor's `governing_since`
at the same instant in one transaction. Merchant admission uses the same
merchant-profile row. Organizational credit uses the Phase 2 partner row
after the credit-owner lock; replacement does not acquire credit-owner rows.
Configuration/decision/admission callers preserve their established upstream
locks. No external service executes under these locks.

PostgreSQL requires one head per scoped type/currency, at most one activated
successor per predecessor, same-party/same-currency predecessor, immutable
lineage/cutover values, and a deferred same-transaction handoff. A terminal head
cannot resurrect a predecessor. Historical lookups use explicitly pinned
Agreement IDs, not current resolution evaluated with an old timestamp.

## Guarantee obligations

The checkout allocation freezes the controlling sponsor Agreement ID when
organizational spend is admitted, and Contract creation compares it to the
same currently effective instrument under the owner and partner fences. The
Contract stores the frozen original ID. New applications and checkouts account
for booked exposure and payment-pending principal using the existing Phase 2
commitment projection. One pending-to-booked transition counts principal only
once. Replacement never modifies the Contract, exposure, or allocation rows.

A lower newly accepted ceiling can leave the sponsor overcommitted. Do not
transfer prior liabilities to the successor by inference; continue accounting
for them against the sponsor's safe aggregate capacity and block new credit
until the projected amount fits. Historical Contract/credit account IDs remain
usable for repayment independently of the current guarantee. A distinct legal
novation requires an explicit future workflow and is not implied by this
replacement command.
