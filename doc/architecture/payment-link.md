# Payment Link architecture

Payment Link is a reusable BNPL sales channel, not an invoice, payment gateway, store order, or credit product. By creating a link a merchant enables multiple independent authenticated customer purchases for the same Merchant Outlet or the exact activated outletless Acceptance Point. Each checkout owns its amount, terms, evaluation generation, and financial commitment. This document describes the current implementation. See [independent review evidence](../delivery/phase-6-independent-review.md) and [Persian](payment-link.fa.md).

## Locked decisions (Q1–Q4)

| # | Topic | Locked |
| --- | --- | --- |
| Q1 | Auto-complete after FC success | **B** — status `completed` + `completion_method=automatic`; no `verify_pending` / fake merchant verify |
| Q2 | Outlet binding | **Extended for Point**: each root belongs to exactly one MerchantOutlet or outletless Acceptance Point, never a financing plan. Physical and virtual remain outlet capabilities. |
| Q3 | Merchant completion visibility | **A+B** — Kafka/outbox lifecycle events + `GET /merchant/sales?purchase_channel=payment_link` |
| Q4 | Customer API shape | **A** — `/api/v1/payment-links/{payment_link_token}/...` with normal BNPL JWT; no checkout OTP |

## Issuance, lifecycle, and authorization

- The authoritative Merchant Service owns merchant, outlet capabilities and outlet scope. BNPL owns the local projection, version issuance and the checkout, offer, contract and settlement lifecycle. Financial Core alone owns monetary execution and outcomes.
- Current merchant permission and selected outlet scope apply to listing, issuance, read, history, rotation, revocation, and idempotent token replay. Empty selected scope lists nothing. An active link cannot override denial or unavailable mandatory facts.
- Versions are self-referencing: one active version and at most one retiring version per root. States are `active`, `retiring`, `expired`, and `revoked`. A positive grace keeps the previous token publicly usable while `valid_until > now`. Zero grace expires the old version immediately; prior grace is not resurrected by another rotation. Revoked/expired tokens cannot publicly resolve and never redirect to the new version.
- The high-entropy public token is intentionally shareable, stored **in plaintext** on the version row, and returned only from authorized issuance or eligible bounded replay. It is not an API key. List/read/history never expose the token. Logs and rate-limit keys must not contain raw tokens.
- Checkout creation uses an internally resolved customer, logical link root and a bounded digest of the client idempotency key. Replay additionally requires the same exact version, amount, currency, optional Point description and trusted channel, without a new commitment. No silent reassignment after rotation.

## Outlet identity in the API

`POST /api/v1/merchant/payment-links` takes `Idempotency-Key` and
`{"external_outlet_id":"<Merchant Service outlet UUID>"}`. Outlet Scope is
taken from authenticated Workspace, not the body. BNPL resolves this
reference to its own `merchant_outlet_id`; the database enforces the same
profile and outlet on every version. Management responses keep the external
outlet reference. Public resolve returns the outlet display name, not a
Presence identity, settlement information or internal profile IDs.

## Outletless Point publication is not a preview

An internal prepared Point link has no activation revision and cannot resolve publicly, create a public checkout, or authorize a financial confirmation. An explicitly published Point link instead pins the exact positive activation revision; its merchant management APIs require merchant-wide (`ALL_OUTLETS`) access and do not manufacture an outlet. Publication and rotation use current commercial and legal evidence; they do not depend on a live FC call. Point publication is wired in both build profiles. An activated Point can publish a shared link without naming a plan; the link retains only its source and security revision.

Merchant issuance, rotation (including replay), list, get, history, public resolve, and checkout creation present a published link with `preview_only: false`. This describes publication kind, not current ability to purchase. Revocation, expiry, suspension and later activation revisions may make a version unusable, but do not turn it into a preview. Internal prepared links remain excluded from public resolution and merchant management. The read-only `new_commitment_allowed` is a provisional local and configured-capability signal. For a Point with a stored offer it additionally requires the exact selected plan to remain available in the current commercial and customer credit assessment and the immutable offer to remain approved and unexpired. A historical offer remains readable after its plan becomes unavailable; a healthy sibling remains selectable before commitment and does not authorize the selected offer. Before selection, the signal requires at least one currently available option. `purchase_allowed` identifies currently selectable individual options. Neither guarantees authoritative readiness. Before creating a new financial claim, confirmation must recheck the buyer, commercial/channel and legal evidence, exact active revision, offer, credit, and FC destination. A previously authorized claim uses the original pinned evidence for recovery.

## Point links and exact customer selection

A published Point link can serve every currently valid governed plan for its
Point. A new or renewed plan with independent effective eligibility and Annex
consent becomes available through the same token. A merchant pause or admin
suspension affects only that stable plan; all plans unavailable makes the token
temporarily unavailable without revoking it. Revoked or expired versions do not
revive. Whole-Point security revision changes still fence old publications.

`POST /api/v1/merchant/payment-links` accepts Point ID and expected activation
revision, not a plan ID. Public Resolve has no buyer/credit or settlement data.
The buyer authenticates via the existing Identity flow; Customer Reference
resolves the verified gateway Subject. Checkout creation accepts amount,
currency and optional `description` (512 characters, no control characters).
The authenticated GET returns each valid exact plan version and preview,
without creating a Decision or Contract. Selection PUT for Point uses
`financing_plan_version_id` and `expected_evaluation_generation` (omit `credit_kind`); Outlet selection instead supplies `credit_kind` and `expected_evaluation_generation` (omit `financing_plan_version_id`). Both endpoints reject mixed or missing choices, unknown fields and trailing JSON; two plans of the same
credit kind are distinct. Every explicit Point choice consumes the observed generation. A lost-response replay supplies the consumed predecessor generation and the same exact version; it returns the stored Offer unchanged. A fresh selection supplies the current observed generation and re-evaluates even the same exact version before commitment (including after a denial or Offer expiry while the session is open). Older generations conflict. The new Decision supersedes the session binding, never rewrites historical Decision evidence, and is not a financial claim. An initiated commitment,
its selected version, accepted Annex, commission and settlement quote are
immutable for retry and recovery. Legacy Outlet credit-kind selection remains.

A completed automatic Point checkout GET returns `receipt`; its `receipt_id`
is the original Contract ID, also searchable by `GET /api/v1/merchant/sales?receipt_id=...`.
The opaque buyer reference, display merchant, exact plan version, amount,
currency, purchase/completion time and optional description aid reconciliation.
The merchant's `point_purchase` projection distinguishes actual upfront
receipt (null for missing/ambiguous evidence), financed principal, net
settlement obligation, schedule state and per-installment FC observations.
Neither the purchase nor FC command acceptance is evidence of full payout.
The buyer receives no merchant commission or payout details. No new order
management or manual Verify is introduced.

## New commitment versus historical continuation

Merchant admission refresh is outside the write transaction. Local checks validate the effective Merchant and Outlet against their independent known version floors. An inconsistent version is a technical failure, not consent to originate. Public resolve checks local commercial facts and rejects projections behind known version floors without a Merchant RPC. The final first Contract rechecks commercial and credit gates and the exact source after acquiring fences. It requires the currently bound confirmation attempt. Merchant, outlet and applicable reference version locks precede the stable root lock; lifecycle mutations acquire that same root before touching versions. The current clock is read after the potentially blocking root acquisition. A local transaction does not make Merchant Service and BNPL atomic.

- Public: `GET /api/v1/payment-links/{payment_link_token}` (display information only).
- Create: `POST /api/v1/payment-links/{payment_link_token}/checkout-sessions` (JWT, customer amount, idempotency key). Resolve the verified gateway Subject through Customer Reference `ResolveBySubject`; require an active Customer and current verified identity evidence. No JWT mobile claim, mobile header, or checkout OTP is used.
- An existing checkout can be read via its original nested route or via `GET /api/v1/payment-links/checkout-sessions/{checkout_session_token}` with normal customer JWT. Add `/selection` (PUT), `/confirm` (POST) or `/cancel` (POST) to continue or safely abandon a purchase; no checkout OTP. An old nested token matches its exact historical version even when no longer usable. All routes require session ownership and trusted `payment_link` channel.
- Offer fields project the actual frozen FinancingPlan identity/version and schedule. `new_commitment_allowed` reports provisional source and exact selected-plan readiness (or at least one available plan before selection); a current observation never substitutes for the authoritative confirmation guard. The persisted offer can remain visible after revocation. `payment_retry_available=true` and `next_action=retry_payment` indicate a definitively unsuccessful payment that can be retried on the same contract before its effective deadline. This is separate from permission to create a new commitment. Every Confirm requires a buyer Idempotency-Key. A fresh retry uses a distinct client-generated key for both Point and Outlet. The backend selects and fences the predecessor; reusing the original command or a prior retry key never creates a replacement. A never-before-seen key arriving after a subsequent definitive failure can authorize the next attempt, but overlapping commands cannot retarget. The current payment action, not the initial activation mode, controls payment_required.
- New Payment Link payment attempts freeze the server-built `/checkout/{checkout_session_token}` callback on success/failure/cancel. Previously stored attempt addresses are not rewritten. That page must reauthenticate and load the same checkout after refresh; redirects are not monetary evidence. Hosted frontend and real FC behavior require independent verification.
- A confirmation Saga without a committed Contract must revalidate current Customer evidence against the bound account and legal person before first origination. The Customer call is outside the database transaction. A newer link, outlet closure or identity-link revocation cannot cancel a committed obligation or block authoritative reconciliation, repayment and settlement.

## Completion, Sales and operational controls

Authoritative FC success completes Payment Link using `completion_method=automatic` and the existing transactional outbox. Online/POS retain `verify_pending` and `merchant_verified`. Historical Merchant Sales requires durable successful completion plus a financially activated contract; status of outstanding debt does not remove a completed sale. The current merchant/outlet scope still applies. Authenticated cancellation of a definitively unsuccessful purchase is supported; an unresolved or successful financial effect must never be treated as a local cancellation. There is no fabricated active-contract refund or FC reversal.

Public resolve uses a verified client bucket at the gateway boundary, followed by a hashed token bucket only for recognized usable links. Production requires Redis and verified gateway proof; missing proof or unavailable required cache fails closed. Test-only cache results, offline gateway configuration checks, and microbenchmarks do not establish production source-IP correctness, Redis capacity or HTTP throughput. See [coordination](../coordination/README.md).
