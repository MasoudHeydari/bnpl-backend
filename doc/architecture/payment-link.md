# Payment Link architecture

Payment Link is a reusable BNPL sales channel, not an invoice, payment gateway, store order, or credit product. By creating a link a merchant enables multiple independent authenticated customer purchases for the same Merchant Outlet or the exact activated outletless Acceptance Point. Each checkout owns its amount, terms, evaluation generation, and financial commitment. This document describes the current implementation. See [independent review evidence](../delivery/phase-6-independent-review.md) and [Persian](payment-link.fa.md).

## Locked decisions (Q1–Q4)

| # | Topic | Locked |
| --- | --- | --- |
| Q1 | Auto-complete after FC success | **B** — status `completed` + `completion_method=automatic`; no `verify_pending` / fake merchant verify |
| Q2 | Outlet binding | **A (Stage 2)**: a Payment Link belongs to a BNPL MerchantOutlet. Physical and virtual are capabilities of that outlet, not link kinds or separately identified entities. |
| Q3 | Merchant completion visibility | **A+B** — Kafka/outbox lifecycle events + `GET /merchant/sales?purchase_channel=payment_link` |
| Q4 | Customer API shape | **A** — `/api/v1/payment/links/{token}/...` with normal BNPL JWT; no checkout OTP |

## Issuance, lifecycle, and authorization

- The authoritative Merchant Service owns merchant, outlet capabilities and outlet scope. BNPL owns the local projection, version issuance and the checkout, offer, contract and settlement lifecycle. Financial Core alone owns monetary execution and outcomes.
- Current merchant permission and selected outlet scope apply to listing, issuance, read, history, rotation, revocation, and idempotent token replay. Empty selected scope lists nothing. An active link cannot override denial or unavailable mandatory facts.
- Versions are self-referencing: one active version and at most one retiring version per root. States are `active`, `retiring`, `expired`, and `revoked`. A positive grace keeps the previous token publicly usable while `valid_until > now`. Zero grace expires the old version immediately; prior grace is not resurrected by another rotation. Revoked/expired tokens cannot publicly resolve and never redirect to the new version.
- The high-entropy public token is intentionally shareable, stored **in plaintext** on the version row, and returned only from authorized issuance or eligible bounded replay. It is not an API key. List/read/history never expose the token. Logs and rate-limit keys must not contain raw tokens.
- Checkout creation uses an internally resolved customer, logical link root and a bounded digest of the client idempotency key. Replay additionally requires the same exact version, amount, currency and trusted channel, without a new commitment. No silent reassignment after rotation.

## Outlet identity in the API

`POST /api/v1/merchant/payment/links` takes `Idempotency-Key` and
`{"external_outlet_id":"<Merchant Service outlet UUID>"}`. Outlet Scope is
taken from authenticated Workspace, not the body. BNPL resolves this
reference to its own `merchant_outlet_id`; the database enforces the same
profile and outlet on every version. Management responses keep the external
outlet reference. Public resolve returns the outlet display name, not a
Presence identity, settlement information or internal profile IDs.

## Outletless Point publication is not a preview

An internal prepared Point link has no activation revision and cannot resolve publicly, create a public checkout, or authorize a financial confirmation. An explicitly published Point link instead pins the exact positive activation revision; its merchant management APIs require merchant-wide (`ALL_OUTLETS`) access and do not manufacture an outlet. Publication and rotation use current commercial and legal evidence; they do not depend on a live FC call. Point publication is currently wired only in Development.

Merchant issuance, rotation (including replay), list, get, history, public resolve, and checkout creation present a published link with `preview_only: false`. This describes publication kind, not current ability to purchase. Revocation, expiry, suspension and later activation revisions may make a version unusable, but do not turn it into a preview. Internal prepared links remain excluded from public resolution and merchant management. The read-only `new_commitment_allowed` is a provisional local and configured-capability signal; buyer-specific `purchase_allowed` further reflects the credit evaluation. Neither guarantees authoritative readiness. Before creating a new financial claim, confirmation must recheck the buyer, commercial/channel and legal evidence, exact active revision, offer, credit, and FC destination. A previously authorized claim uses the original pinned evidence for recovery.

## New commitment versus historical continuation

Merchant admission refresh is outside the write transaction. Local checks validate the effective Merchant and Outlet against their independent known version floors. An inconsistent version is a technical failure, not consent to originate. Public resolve checks local commercial facts and rejects projections behind known version floors without a Merchant RPC. The final first Contract rechecks commercial and credit gates and the exact source after acquiring fences. It requires the currently bound confirmation attempt. Merchant, outlet and applicable reference version locks precede the stable root lock; lifecycle mutations acquire that same root before touching versions. The current clock is read after the potentially blocking root acquisition. A local transaction does not make Merchant Service and BNPL atomic.

- Public: `GET /api/v1/payment/links/{token}` (display information only).
- Create: `POST /api/v1/payment/links/{token}/checkout/sessions` (JWT, customer amount, idempotency key). Resolve the verified gateway Subject through Customer Reference `ResolveBySubject`; require an active Customer and current verified identity evidence. No JWT mobile claim, mobile header, or checkout OTP is used.
- An existing checkout can be read via its original nested route or via `GET /api/v1/payment/links/checkout/sessions/{session_token}` with normal customer JWT. Add `/selection` (PUT), `/confirm` (POST) or `/cancel` (POST) to continue or safely abandon a purchase; no checkout OTP. An old nested token matches its exact historical version even when no longer usable. All routes require session ownership and trusted `payment_link` channel.
- Offer fields project the actual frozen FinancingPlan identity/version and schedule. `new_commitment_allowed` reports provisional local source availability; sufficient credit or final commercial approval is not implied. The persisted offer can remain visible after revocation. `retry_payment_available=true` and `next_action=retry_payment` indicate a definitively unsuccessful payment that can be retried on the same contract before its effective deadline. This is separate from permission to create a new commitment. Every Confirm requires a buyer Idempotency-Key. A fresh retry uses a distinct client-generated key for both Point and Outlet. The backend selects and fences the predecessor; reusing the original command or a prior retry key never creates a replacement. A never-before-seen key arriving after a subsequent definitive failure can authorize the next attempt, but overlapping commands cannot retarget. The current payment action, not the initial activation mode, controls payment_required.
- New Payment Link payment attempts freeze the server-built `/checkout/{session_token}` callback on success/failure/cancel. Previously stored attempt addresses are not rewritten. That page must reauthenticate and load the same checkout after refresh; redirects are not monetary evidence. Hosted frontend and real FC behavior require independent verification.
- A confirmation Saga without a committed Contract must revalidate current Customer evidence against the bound account and legal person before first origination. The Customer call is outside the database transaction. A newer link, outlet closure or identity-link revocation cannot cancel a committed obligation or block authoritative reconciliation, repayment and settlement.

## Completion, Sales and operational controls

Authoritative FC success completes Payment Link using `completion_method=automatic` and the existing transactional outbox. Online/POS retain `verify_pending` and `merchant_verified`. Historical Merchant Sales requires durable successful completion plus a financially activated contract; status of outstanding debt does not remove a completed sale. The current merchant/outlet scope still applies. Authenticated cancellation of a definitively unsuccessful purchase is supported; an unresolved or successful financial effect must never be treated as a local cancellation. There is no fabricated active-contract refund or FC reversal.

Public resolve uses a verified client bucket at the gateway boundary, followed by a hashed token bucket only for recognized usable links. Production requires Redis and verified gateway proof; missing proof or unavailable required cache fails closed. Test-only cache results, offline gateway configuration checks, and microbenchmarks do not establish production source-IP correctness, Redis capacity or HTTP throughput. See [coordination](../coordination/README.md).
