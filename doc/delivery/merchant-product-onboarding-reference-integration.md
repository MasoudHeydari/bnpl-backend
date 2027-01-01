# Merchant Product Onboarding, Stage 3: official Merchant and Outlet Reference

**Status:** Local BNPL consumer verification passed. Bilateral freeze,
provider runtime registration, live integration and independent acceptance
are not asserted. Stage 4 is not started.

**Change base:** `feat/person-shared-credit-v1-20261124`,
`f5c881ef7efbdc0004893a9c8866f55cdb749500` (Step 2).
The reviewed Stage 1 and 2 implementations and reports remain historical
evidence. Neither established production Workspace resolution, legal signing
authority, settlement readiness or Financial Core live operation.

## Delivered in the local candidate

- The [official package](../integration/merchant/official-reference-v1/README.fa.md)
  replaces the unpublished `proto/merchant/reference/v1` proposal and its
  generated artifacts. All 15 package checksums match. Seven exact source
  blobs match provider SHA `dd273a567b5735abc965449395cb92479fbd43f3`.
- Commercial client: `GetMerchant`, `GetOutlet`, `ListOutlets`.
  Separate read-only legal client: `GetMerchantLegalReference`. The clients
  use existing typed bootstrap, deadline and breaker wiring, without fallback
  RPC, new public gateway endpoints, or actor JWT substitution. Private mTLS
  and independent grants `merchant.reference.read` and
  `merchant.legal_reference.read` require provider configuration and live evidence.
- The authoritative contracting Subject updates the protected local projection.
  Merchant/Subject and internal Profile identity are typed, independent of the
  human actor. No current subject is inferred from a historical actor.
- Merchant and Outlet counters are independent; status denials are also
  observed. Same-version contradictory facts are rejected; `observed_at`
  is not part of the fact digest. Cursor expiry may restart once with no
  partial traversal retained. Legacy Kafka versions do not set official RPC
  floors. No distributed atomicity or new Kafka wire contract is claimed.
- Agreement uses typed protected legal evidence, equality-only legal revision,
  distinct commercial revision, and fresh Merchant and legal reads before
  issuance. A pending draft with changed evidence is not issued or silently
  rewritten; completed receipts replay without new legal issuance. REST
  list/detail preserves the response field shape without projecting new legal
  evidence. The authorized rendered legal document remains retrievable.
- Official ErrorInfo categories are mapped locally without retaining provider
  error text or metadata. Technical failures are not business denials.

## Evidence and bounds

- Contract generation: protoc 3.21.12, protoc-gen-go 1.36.11, and
  protoc-gen-go-grpc 1.6.2. The exact upstream wrapper could not finish:
  its dependency pins were absent offline and online checksum lookup returned
  unexpected EOF. All four generated Go outputs were independently reproduced directly from the official ZIP and its bundled imports. The unchanged upstream fixture test and all 12 examples
  passed using the project's pinned Go dependency set; all 12 also passed
  through BNPL adapters on actual loopback gRPC transport (bufconn). These
  do not prove provider implementation.
- Scoped Race passed for 11 packages including Agreement and REST privacy,
  plus the negative official fixtures and PostgreSQL runtime-role test for
  independent floors, equal-version conflict and authoritative Subject
  projection.
- The initial broad verification detected stale SQL fingerprint/privilege
  registries. The project baseline checksum and explicit reviewed column
  grants were synchronized; corresponding unit checks passed without
  weakening tests.
- Final `make test-all`: 3,679 unit and 3,994 integration tests passed;
  two opt-in load tests were skipped (agreement read and Phase 2 credit read).
  All 134 E2E tests passed on local PostgreSQL with test-only external
  providers. Development and production builds passed. Swagger output matched.
- Normalized repository-wide lint comparison: 1,617 baseline findings,
  1,616 final findings, zero additions. Inherited lint findings remain.
- SHA-256 of the verified regular non-document file manifest (the existing schema symlink was checked separately by link target):
  `d5b82b21b2d68bb30cbd4141690391d840d20f00c2b5ec83d2bc7af368fb9eb8`. The local transfer is working-tree only and leaves the Git index unchanged.

## Coordination still required

See the [contract register](../coordination/merchant/reference-v1-contract-register.md),
[Identity](../coordination/identity/README.md#identity-003), and
[Financial Core](../coordination/financial-core/README.md). The Product Owner's
temporary `merchant_version` assumption (including contracting Subject changes,
excluding observed time) still needs provider confirmation before production.
The obsolete presence and BNPL-proposed reference do not authorize any public
route or live RPC. Take no independent signing authority or settlement contract
from this package. The existing BNPL route, permission, and Outlet scope
boundaries remain; no routing bypass, schema reset, Stage 4, staging, commit,
push, or deployment is part of this verification.

[Follow-up to the independent internal review](merchant-product-onboarding-final-remediation.md).
