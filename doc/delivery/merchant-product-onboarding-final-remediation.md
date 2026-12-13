# Merchant Product Onboarding: stages 1–3 correctness remediation

**Base:** `feat/person-shared-credit-v1-20261124` at
`6c70acf760efb536ca996f7ceabbc61c67039893` (clean original working tree).
**Status:** Local internal verification complete; ready for final independent review; no independent approval or
production readiness is asserted.

| Finding | Defect | Correction and historical boundary | Local code and regression evidence | Status |
| --- | --- | --- | --- | --- |
| MO-R01 | New acceptance trusted a potentially stale local profile. | Refresh authoritative Merchant outside the transaction; persist its version observation and recheck under the locked party and Agreement. Same-party newer commercial versions are not automatic denials. Authorized completed receipts and exact previously recorded signatures do not need a fresh RPC. | `agreementuc/{accept,merchant_attribution}.go`; `TestMerchantAcceptanceRequiresCurrentAttribution`, `TestSigningAuthorityLifecycleAndAcceptanceFence`. | Verified locally. |
| MO-R02 | Missing or malformed attribution could authorize a new operation. | Require a valid frozen snapshot, independently typed nonzero exact Merchant/Subject and required legal provenance. Final origination fails closed for Online, POS and Payment Link. Historical retrieval and committed obligations are not screened with the new gate. | `model/agreement_terms.go`, `merchantadmission/guard.go`; PostgreSQL attribution and real `PrepareCheckoutContract` tests plus historical Collections. | Verified locally. |
| MO-R03 | Delayed governing cutover and Participation activation could use an Agreement for the wrong contracting party. | Use the same current reference and fence for automatic and explicit Agreement activation. Participation reuses its prepared Merchant and Outlet evidence. Org guarantees, predecessor rules and grant boundaries are unchanged. | `agreementuc/{lifecycle,accept}.go`, `merchantparticipationuc/activation.go`; delayed activation, real governing-head, and real Participation receipt/denial tests. | Verified locally. |
| MO-R04 | Legal evidence could expire while a required database lock was held. | Recheck the injected clock after receipt, party/version and draft locks, immediately before issuance. Exact expiry rejects without successful receipt or rewritten document; completed issuance replay remains historical. The schema accepts the official protected Merchant snapshot and preserves the organizational and historical shapes. | `agreementuc/{generate,generation_source}.go`, baseline schema/checksum; `TestPostgreSQLAgreementIssuanceRechecksLegalExpiryAfterLocks`. | Verified locally. |
| MO-R05 | Malformed successful provider payloads were reported as business denials. | Classify at the transport boundary; valid commercial denials remain business outcomes. Only technical failures affect the existing breaker. Consumers fail closed without leaking payloads or private error details. | Merchant gRPC decoder/client, tracking/admission and Participation/worker consumers; official fixtures, breaker tests and wire-backed consumer cases. | Verified locally. |
| MO-R06 | Local read projections treated an old or unverifiable Agreement as effective/signable. | Use the current local snapshot and independent blockers; disable invalid readiness/enablement, not initial discovery. No RPC, writes or implicit product/channel grant. Settlement remains unknown. | Catalog and Participation Status, `agreement_local_attribution.go`; focused read-only authorization, scope and projection tests. | Verified locally. |

## Boundaries and lock review

- Receipt → MerchantProfile → Agreement → durable Merchant version → signing
  authority for a new acceptance. Issuance takes the same party fence before
  its version/Agreement locks. Participation takes its request then party
  fence, holds independent Merchant/Outlet floors, and does not fetch again in
  the transaction. Origination protects the already existing party/outlet
  gates and defers external work until after local validation. No distributed
  atomicity or new cross-service lock is claimed.
- Actor authentication and signing authority are independent of Merchant's
  contracting Subject. No source substitutes one for the other. Issued legal
  revisions are opaque and equality-only. A later Subject change cannot
  rewrite historic documents, accepted signatures, financial results,
  repayment or settlements. There is no automatic novation.
- Provisional Decisions/offers are not signed Agreements or booked exposure.
  Checkout's final new-contract gate must pass before new commitment. Existing
  authoritative payment results and historical continuation retain their
  original rules.
- Official Merchant Reference and its committed generated outputs are
  unchanged from provider source `dd273a567b5735abc965449395cb92479fbd43f3`.
  Provisional interpretation of `merchant_version` remains distinct from
  bilateral freeze. Provider implementation, live verification, Workspace,
  Signing Authority, Settlement Readiness and Payout Destination are not
  verified. No additional stage, deployment or outreach was performed.

## Exact verification

- **Candidate fingerprint:** SHA-256 `83a0986419b8a1321b9643cfd36776f25d42c9a59be3a19c1a3f86c3c1f49f95` over sorted changed non-document paths and bytes. Reproduce each row as `<SHA-256 of file bytes>  <relative path>` (two spaces), sort by path and append one LF per row. No scoped code deletion is present.
- **Full regression:** `make test-all` exit 0. Unit: 3,722 passed (196.482s). Integration: 4,063 passed, 2 optional load cases skipped (601.278s), zero failures. Skipped opt-in workloads: effective Agreement reads and Phase 2 credit reads. PostgreSQL 18.7 and Gotenberg ran in disposable containers. Runtime privileges and the base schema registry were exercised.
- **Race:** exit 0 for nine changed-scope Go packages, and for PostgreSQL acceptance/signing authority, governing cutover, Participation, issuance expiry, final Contract origination and historical Collections. R01 observed the actual PostgreSQL waiter, advanced the version from a different transaction and rejected the new signature. Concurrent exact acceptance wrote one signature and one receipt. R04 used a controlled clock and observed the two lock types, including exact expiry. No local test touches a shared DB.
- **E2E and builds:** `make test-e2e` exit 0, 134 passed (76.755s), with local runtime, isolated PostgreSQL and test external services. Development and production build targets exit 0. Official Merchant fixtures and the consumer transport checks passed.
- **Formatting, API and lint:** Go formatting/import grouping and whitespace checks passed. `make swagger` output matched all committed files byte-for-byte; official Proto and all checked-in generated files match the baseline. Both comparable full lint scans used the same project config/build tags and path: 1,529 original findings, 1,529 final, **0 unmatched, 0 new on changed lines**. Raw lint code 1 on each is inherited debt, not a clean global lint. The earlier timed-out lint output was discarded. No lint config/suppressions changed.
- **Superseded attempts:** The first full run detected two schema-registry checksum mismatches and one malformed fixture presented as a business denial. Those causes were corrected. The initial lock-wait test also used the holder's connection as a monitor; the final test uses a separate PostgreSQL connection. An intermediate integration run mixed the new zero-version Catalog assertion with the earlier projection compiled before that change; its failed assertion was confirmed green in an isolated current-version run. Previous results were not counted as current passes.
- **Tools:** Go 1.26.2, gotestsum 1.13.0, golangci-lint 2.12.2, Git 2.43.0. No stage, commit, push or live integration is part of this delivery.

## MO-R06-A follow-up: durable official floor in local readiness

- **Starting HEAD:** `0929a20d1a061ee8e9579d705b70a786632d81e7`. The MO-R01–MO-R06 results above are historical; the following evidence is for this follow-up.
- **Correction:** A prior Agreement and its stale MerchantProfile could agree after a newer official Merchant observation had already committed. Catalog and Participation Status now read the scoped Merchant `reference_version` in the same PostgreSQL read-only repeatable snapshot as the profile and Agreement. Absence of an official observation is distinct from version equality and never implies live verification. Legacy events, Outlet and Participation counters do not affect this query.
- **Behavior:** A stale profile cannot enable approved financing or show its Agreement effective or pending acceptance as signable; Participation Status reuses `MERCHANT_LEGAL_ATTRIBUTION_REFERENCE_STALE`. No RPC, lock for writing, update, reclassification of approvals, or settlement assertion occurs. Same-Subject reconciliation can restore readiness; a new Subject keeps the mismatch blocker. Existing legal evidence checks, authorization, initial catalog discovery, historical agreements and financial obligations are unchanged.
- **Files:** Changes cover the model rule, Merchant version repository and PostgreSQL reader, both read use cases, eligibility constructor/wiring, focused tests and one Mockery-generated Go mock. Documentation updates are in the Merchant, Identity and Frontend coordination records, the Merchant admission architecture and both frontend guides. No official Proto, generated Proto client or Swagger contract changed; the regenerated Swagger matched byte-for-byte.
- **Exact executable/test candidate:** SHA-256 `1c98c67939bac6d40293c69516219f7b0ba515af4fe23bbabf0fc317e571d5c3` over sorted changed Go files, one row per file as documented above.
- **Verification:** `make test-all` exit 0: 3,726 unit passed (12.923s), 4,069 integration passed (630.202s), 2 optional load tests skipped; no failures. `make test-e2e` exit 0: 134 passed (99.186s). Development and production builds, formatting/whitespace, targeted Go Race and real PostgreSQL Race passed. PostgreSQL verified the Runtime role, a committed newer Merchant observation with unchanged profile, scoped repeatable reads, and stale/caught-up/mismatch behavior across both projections.
- **Lint:** Equivalent full scans found 1,501 baseline findings and 1,501 candidate findings. No unmatched/new findings; the independent changed-line lint command exited 0. Inherited lint debt remains; no rule, config or suppression changed.
- **Boundary:** Ready for final independent review of the internal scope only. Provider confirmation of the provisional version semantics, bilateral Contract Freeze, provider implementation/runtime checks, authoritative Signing Authority tied to the legal Subject, settlement, payout and live integration remain open. No Stage 4, staging, commit, push, deployment or provider/team contact.

### Changed paths

- `cmd/bnpl/bootstrap/usecase.go`
- `doc/architecture/merchant-admission-fence.fa.md`
- `doc/architecture/merchant-admission-fence.md`
- `doc/coordination/frontend/README.md`
- `doc/coordination/identity/README.md`
- `doc/coordination/merchant/README.md`
- `doc/delivery/merchant-product-onboarding-final-remediation.fa.md`
- `doc/delivery/merchant-product-onboarding-final-remediation.md`
- `doc/frontend/bnpl-frontend.en.md`
- `doc/frontend/bnpl-frontend.fa.md`
- `pkg/adapter/db/postgres/commandreceiptrp/phase3_merchant_integration_test.go`
- `pkg/adapter/db/postgres/merchantreferenceversionrp/official_reference_integration_test.go`
- `pkg/adapter/db/postgres/merchantreferenceversionrp/repo.go`
- `pkg/core/mock/mock_repo_MerchantReferenceVersionTxQueryer.go`
- `pkg/core/model/agreement_local_attribution.go`
- `pkg/core/model/agreement_local_attribution_test.go`
- `pkg/core/repo/merchant_reference_versions.go`
- `pkg/core/usecase/merchanteligibilityuc/catalog.go`
- `pkg/core/usecase/merchanteligibilityuc/financing_version_integration_test.go`
- `pkg/core/usecase/merchanteligibilityuc/harness_test.go`
- `pkg/core/usecase/merchanteligibilityuc/usecase.go`
- `pkg/core/usecase/merchanteligibilityuc/usecase_test.go`
- `pkg/core/usecase/merchantparticipationuc/harness_test.go`
- `pkg/core/usecase/merchantparticipationuc/status.go`
- `pkg/core/usecase/merchantparticipationuc/status_projection_test.go`
- `test/support/merchantversions/merchantversions.go`
