# Phase 6 Audit: Merchant Payment Links & Production Hardening

> Historical design and review baseline. For the current behavior and verification, use [Phase 6 independent remediation](../delivery/phase-6-independent-review.md) and [Payment Link architecture](payment-link.md).

**Status: COMPLETE** (engineering delivery). Locked answers Q1–Q4 below are
authoritative. Do **not** start Phase 7. No production release / dual-read /
backfill.

Delivery: [`../delivery/phase-6-payment-links.md`](../delivery/phase-6-payment-links.md).  
Architecture: [`payment-link.md`](payment-link.md).  
Production readiness: [`../delivery/production-readiness.md`](../delivery/production-readiness.md).

## Scope (locked from prior phases)

This audit covers **Merchant Payment Links (Phase 6)** and **Production Hardening**, with these constraints already locked:

- Payment Link is a **BNPL business domain** (not Merchant Service).
- **Reuse Phase 5 Checkout Session engine** (no parallel checkout flows).
- `purchase_channel = payment_link` is set from the **server/link** layer.
- Payment Links use **no Terminal / API key** and **no merchant phone**.
- Customer completes purchase via **normal BNPL login** (no checkout OTP).
- After authoritative **Financial Core (FC)** success, checkout **auto-completes** with **no fake merchant verify** call.
- `merchant_payment_links` uses **self-referencing versions** (no separate history table unless proven necessary).
- Rotation grace period comes from config (**suggested default: 3600s**).
- No dual-read/backfill and **no production release yet**.
- FC is the **sole financial truth**.

## What already exists and is reusable

### 1) Terminal rotation pattern (merchantterminal credential rotation)

The existing merchant terminal credential rotation (see `merchantterminaluc.UseCase.Rotate` and `pkg/core/model/merchant_terminal_credential.go`) already provides a hardened pattern we can reuse for Payment Link token rotation:

- **Idempotency by caller key** (`Idempotency-Key`) validated up-front.
- **Effective grace fingerprinting**: a request fingerprint depends on the supplied grace (or config default), so “same idempotency key + different grace” is a **409 conflict**.
- **Single transaction with row locks** over the parent outlet/terminal and the currently acceptable credential set.
- **Versioned history in the same table**: active credential becomes `retiring`, later becomes `retired` (or immediately `retired` when grace=0).
- **Show-once secrets via a replay delivery table**:
  - plaintext API key exists only in the response/active replay window
  - delivery rows are purged/scrubbed while idempotency history remains as a tombstone

This maps cleanly to Payment Link rotation needs:

- rotate generates a new `public_token` (show-once)
- previous versions remain valid for the grace window
- retries must be idempotent and concurrency-safe

### 2) Checkout Session engine (Phase 5)

Phase 5’s checkout engine is already parameterized for Phase 6:

- `model.PurchaseChannel` includes `payment_link`
- `model.CheckoutSession` already stores:
  - `purchase_channel` (trusted channel)
  - `merchant_terminal_id` is `NULL` for `payment_link` and internal sessions
- Hosted/partner boundaries already define:
  - FC success drives `verify_pending`
  - merchant verify drives `verified_by_merchant`

Key existing transitions:

- `checkoutsessionuc.ApplyPaymentSucceeded` (durable FC success) marks **`verify_pending`**.
- `checkoutsessionuc.VerifyByMerchant` transitions **`verify_pending` → `verified_by_merchant`**.
- A verification-expiry worker moves due `verify_pending` to **`cancellation_pending`**.

### 3) Presence model already stored (merchant_outlets.presences)

There is **no `merchant_presence` entity/table** in current BNPL domain code.

Instead, BNPL projects “presence/page capability” via:

- `merchant_outlets.presences` stored as a JSON array of enum values:
  - `PHYSICAL`
  - `VIRTUAL`

This matches Merchant Reference’s `OutletPresence` enum in:

- `doc/integration/merchant/contract/proto/parstis/merchant/reference/v1/merchant_reference.proto`

So Payment Links can likely bind to:

- `merchant_outlet_id` + `OutletPresence` (PHYSICAL/VIRTUAL),

rather than a separate stable `merchant_presence_id`.

### 4) Existing `verify_pending` “skip” behavior (only for idempotent retries)

There is already an **idempotency skip path** for merchant verification:

- `VerifyByMerchant` returns stored receipt when the checkout is already `verified_by_merchant`.

But there is **no payment-link-specific path** to auto-move `verify_pending` to `verified_by_merchant` without merchant verify.

Moreover, the DB schema enforces a strong invariant:

- when `checkout_sessions.status = verified_by_merchant`:
  - `merchant_verified_terminal_id IS NOT NULL`

So auto-completion for Payment Links is constrained by how we satisfy (or relax) this terminal-evidence requirement.

## Real gaps vs an assumed 12-step Payment Link flow

Below is a representative 12-step flow consistent with the locked constraints; the audit calls out what’s already present vs missing.

1. Merchant creates/rotates a Payment Link token
   - **Reusable**: rotation mechanics pattern exists (terminal credential rotation)
   - **Missing**: `merchant_payment_links` schema + issuance/rotation endpoints
2. Merchant selects a “presence/page” and binds the logical link identity
   - **Reusable**: `merchant_outlets.presences` exists
   - **Missing**: mapping from “page/presence” concept to a stable Payment Link identity (spec talks about `merchant_presence_id`, domain currently only has outlet presences enum)
3. Customer receives/opens the public token
   - **Missing**: server/link resolve flow to locate merchant/outlet/presence
4. Customer authenticates using BNPL login (no checkout OTP)
   - **Reusable**: internal checkout path `checkoutsessionuc.UseCase.Start` exists for authenticated customers
   - **Missing**: HTTP handlers/routes exposing internal checkout for payment-link context
5. BNPL creates/reuses an internal checkout session with `purchase_channel = payment_link`
   - **Reusable**: checkout session creation supports `purchase_channel` and `merchant_terminal_id=NULL`
   - **Missing**: “server/link” create-or-replay policy tied to Payment Link identity (also the “no parallel checkout” rules)
6. Hosted page loads options and allows credit-kind selection
   - **Reusable**: offer preparation/evaluation mechanisms exist (`Start`, evaluation, selection logic)
   - **Missing**: internal selection endpoint for authenticated customer tied to payment-link checkout session (current selection is wired to external partner-origin checkouts)
7. Customer confirms without OTP
   - **Reusable**: internal confirm exists (`checkoutsessionuc.UseCase.Confirm`)
   - **Missing**: confirm HTTP endpoint for authenticated payment-link checkouts
8. Confirmation starts the confirmation Saga + submits to FC
   - **Reusable**: FC integration and confirmation saga exist
   - **Missing**: payment-link-specific automation for post-FC state transition (auto-complete semantics)
9. FC authoritative success arrives
   - **Reusable**: FC success drives `ApplyPaymentSucceeded` → `verify_pending`
   - **Missing**: bypass/automation of `verify_pending → verified_by_merchant` without merchant verify
10. Checkout becomes “complete” and contract becomes active
   - **Reusable**: contract activation is already anchored to authoritative FC completion
   - **Missing**: ensure the checkout session lifecycle completes in a way compatible with existing invariants/events
11. Merchant fulfills order
   - **Reusable**: checkout lifecycle outbox events exist (`verify_pending`, `verified_by_merchant`, etc.)
   - **Missing**: contract/integration clarification for how merchants receive completion in the payment-link context (partner polling requires terminal credentials; payment links specify “no Terminal/API key” for the customer flow)
12. Token rotation and expiration window for old versions
   - **Reusable**: grace-period and idempotency patterns exist (terminal rotation)
   - **Missing**: payment-link token rotation and expiration job/workers for link tokens

## Model/table design aligned to project conventions

### 1) Proposed core table: `merchant_payment_links` (self-referencing versions)

The locked requirement (“self-referencing versions, no separate history table unless proven necessary”) is aligned with the way terminal credentials are versioned in-place.

Recommended columns (aligned with project naming/constraints patterns):

- `id` (uuid, typed as `model.MerchantPaymentLinkID`)
- `merchant_profile_id` (typed `model.MerchantProfileID`)
- `merchant_outlet_id` (typed `model.MerchantOutletID`)
- `presence` (enum or string constrained to Merchant Reference’s `OutletPresence` values: `PHYSICAL`/`VIRTUAL`)
- `public_token_hash` or `public_token_ciphertext` (show-once handling)
- `previous_link_id` (nullable self-FK to `merchant_payment_links.id`)
- `root_link_id` (nullable, or non-null for “root only”)
- `version` (monotonic integer)
- `status` (e.g. `active | retiring | retired | revoked`)
- `valid_from`, `valid_until` (or `retire_at` + `retired_at` depending on chosen lifecycle semantics)
- `created_at`, `updated_at`

Key uniqueness/constraints to enforce “one current active per logical link”:

- Define “logical link identity” as a root chain; then enforce uniqueness of:
  - `(root_link_id)` for exactly one `status=active` row (or enforce at creation with `uq_*_active` partial unique index like terminal credentials).
- Ensure `version > 0` and validate status deadlines similar to terminal credentials.

### 2) Show-once token delivery (reuse delivery-table pattern)

Terminal rotation uses a dedicated issuance delivery table to make idempotent replays safe.

Payment link rotation should reuse the same idea:

- Store the **token secret** (or enough verifier material) only in a temporary replay delivery record
- For the main links table:
  - store only irreversible verifier material or encrypted token ciphertext
- Provide a tombstone after replay window to prevent re-issuing on retries

This avoids:

- logging token material
- leaking token in DB backups
- replaying token secrets indefinitely

### 3) Idempotency and concurrency

We should mirror `merchantterminaluc` rotation semantics:

- Rotate endpoint must accept `Idempotency-Key`.
- Same key + different effective grace => conflict.
- Rotation must be concurrency-safe:
  - current active version is locked
  - previous version transitions to `retiring` (grace>0) or `retired` (grace=0)

### 4) Typed IDs and “strongly typed ID” rules

As in existing models:

- define each domain ID as a named type in the same model file (e.g. `merchant_terminal_credential.go` defines `MerchantTerminalCredentialID`)
- do not collapse all IDs into a shared `id.go`

Token boundary conversions should be explicit at adapters:

- parse string UUIDs into typed IDs via `Parse*`
- expose token fields on HTTP DTOs only as safe formats (or `uuid.UUID` only where the project already does so)

## API paths (hierarchical, project-style)

There are currently no payment-link routes registered (as of Phase 5 docs), so Phase 6 requires new routing choices.

### 1) Merchant management (gateway authenticated)

Recommended hierarchical paths (no “dashed resource names”):

- `POST /api/v1/merchant/payment-links` — create/issue a new logical link (or first version)
- `GET /api/v1/merchant/payment-links` — list links
- `GET /api/v1/merchant/payment-links/{link_id}` — details
- `POST /api/v1/merchant/payment-links/{link_id}/rotate` — rotate token (creates a new version row)
- `POST /api/v1/merchant/payment-links/{link_id}/revoke` — revoke/expire early
- `GET /api/v1/merchant/payment-links/{link_id}/history` — list versions (or “follow previous_link chain”)
- `GET /api/v1/merchant/payment-links/{link_id}/current` — optional convenience (if list/history is too chatty)

Non-blocking defaults:

- return show-once `public_token` only from `POST .../rotate` (and possibly `POST .../links` initial issuance)
- set `Cache-Control: no-store` for responses carrying token material
- require `Idempotency-Key` for create/rotate/revoke to make retries safe

### 2) Customer payment-link checkout (authenticated)

The existing checkout token routes are:

- unauthenticated token routes (`/api/v1/checkout-sessions/:token`) requiring OTP

Payment links require:

- normal BNPL login
- no checkout OTP

So we must introduce an authenticated route surface without conflicting with existing handlers.

Two viable patterns:

1) Add a dedicated authenticated namespace:
   - `GET /api/v1/customer/checkout-sessions/{checkout_session_token}`
   - `POST /api/v1/customer/checkout-sessions/{checkout_session_token}/selection`
   - `POST /api/v1/customer/checkout-sessions/{checkout_session_token}/confirm`
2) Keep payment-link namespace as the customer entry:
   - `GET /api/v1/payment-links/{public_token}` — resolve token and return checkout session token
   - `POST /api/v1/payment-links/{public_token}/selection`
   - `POST /api/v1/payment-links/{public_token}/confirm`

Blocking constraint:

- current selection/confirm implementations are tied to “external partner origin + OTP” flows.
- Phase 6 must connect authenticated BNPL login to the internal `Start` and `Confirm` use cases (or introduce new use-case adapters that apply the internal flow).

## Auto-verification design: verify_pending vs merchant verify

### Existing behavior (Phase 5)

1. Durable FC success transitions checkout to:
   - `verify_pending`
   - and enqueues `bnpl.checkout.verify_pending.v1`
2. Merchant calls:
   - `POST /api/v1/partner/checkout-sessions/{checkout_session_id}/verify`
3. Use case transitions:
   - `verify_pending → verified_by_merchant`
   - stamps `merchant_verified_terminal_id`
   - enqueues `bnpl.checkout.verified_by_merchant.v1`

### Payment link requirement (locked)

- After authoritative FC success, checkout auto-completes.
- No merchant verify call and no fake “merchant acceptance” action.

### Critical schema constraint (blocking)

The DB invariant for `checkout_sessions` is:

- `verified_by_merchant` requires `merchant_verified_terminal_id IS NOT NULL`.

But Payment Links are defined to have:

- no Terminal/API key in the customer flow
- no merchant terminal credential evidence

So direct reuse of `verified_by_merchant` as-is is impossible unless we pick one of the following:

1) **Provide terminal evidence anyway**
   - auto-fill `merchant_verified_terminal_id` from some known merchant terminal row
   - implies a dependency: Payment Link merchants likely need at least one terminal provisioned (or at least a known terminal record)
2) **Introduce a dedicated completion path/status**
   - add a new checkout status such as `verified_by_payment_link` (or `verified_by_bnpl`)
   - relax schema constraints accordingly
   - add lifecycle event type mapping for merchants
3) **Relax existing constraints for payment_link channel only**
   - allow `verified_by_merchant` without terminal id under `purchase_channel=payment_link`
   - still keep terminal-id required for partner verify paths

### Recommended audit conclusion

For correctness and minimal coupling, the most product-aligned option is (2):

- a payment-link-specific completion status that does not require terminal evidence

However, this requires schema + API + event contract changes (higher surface area).

If product accepts coupling to merchant terminals as internal audit evidence, option (1) can be a smaller change but still must be validated against the “no terminal/api key needed” intent.

## Presence: does BNPL store merchant_presence?

### What BNPL already stores

- BNPL has `merchant_outlets.presences` (JSON array of `PHYSICAL`/`VIRTUAL`).
- Merchant Reference provides `OutletPresence` in `OutletReference.presences`.

There is no dedicated `merchant_presence` entity/table with a stable `merchant_presence_id`.

### How to get public presence info

Recommended approach:

- Use BNPL’s existing projected merchant outlet endpoints to expose presences publicly:
  - BNPL is already synced with Merchant Reference; the outlet projection is the source of truth for public UI.

If the product truly needs a stable “page id” beyond outlet+presence enum:

- the required stable presence identity must come from Merchant Service via a field that is currently not present in `OutletReference` (it is currently only an enum).

This becomes a blocking requirement only if the Payment Link contract demands that stable id.

## Production hardening inventory

### What exists today (Phase 5)

- Unit/integration tests already cover:
  - `verify_pending` transitions
  - merchant verify behavior
  - expiration job behavior for pending verifications
  - merchant terminal rotation idempotency and grace period logic
- Scheduled worker exists for pending verification expiry:
  - `checkoutsession/verification_expiry` (moves due `verify_pending` → `cancellation_pending`)
- Outbox-based checkout lifecycle events exist:
  - `bnpl.checkout.verify_pending.v1`
  - `bnpl.checkout.verified_by_merchant.v1`

Smoke/test scripts exist:

- `scripts/test/checkout-flow/hosted_confirm_flow.py` (interactive happy-path smoke)
- `scripts/test/merchant-terminal/*` (merchant terminal lifecycle smoke)

Load testing exists but only for policy runtime:

- `scripts/test/policy-maker-load/*`

### What is missing for Payment Links

The new Phase 6 surface needs targeted concurrency + load coverage:

1. **Token rotation concurrency**
   - simultaneous rotate calls with same/different `Idempotency-Key`
   - grace window overlap validity
   - delayed/double rotate replay delivery behavior
2. **Token resolve under high traffic**
   - many concurrent customers hitting the same public token
   - verify “no parallel checkout” guarantees (idempotent create-or-replay semantics)
3. **FC late/duplicate/out-of-order reconciliation**
   - FC success arriving after session token expires
   - duplicate FC success causing idempotent state transitions
4. **Auto-complete performance**
   - throughput of auto-verification transitions and event emission under load
5. **Abuse protection / rate limiting**
   - repeated resolve attempts with invalid tokens
   - login-spam attempts on payment-link checkout entry

Non-blocking recommendations (sensible defaults):

- start with a Go-based concurrency harness (reuse existing integration patterns) before adopting a full external tool
- add a load-test gate in CI only if stable infrastructure exists; otherwise run nightly against a disposable Postgres
- define SLO targets per endpoint (e.g. p99 < X ms at Y RPS) after first benchmark

## External service contract checklist

### Identity Service (customer)

- BNPL must rely on gateway-authenticated identity (no Identity verification inside BNPL).
- Resolve authenticated customer via:
  - `x-auth-subject-id` → `customer_profiles.external_subject_id`
- For payment-link checkout creation, ensure the bound customer is enforced (no “different person” token reuse).

### Merchant Service (merchant + outlets + presences)

- Payment Link issuance must validate:
  - outlet exists and is BNPL-admittable (from Merchant Reference projection)
  - presence is supported for the outlet
- Use the Merchant Reference API (`MerchantReferenceService.GetOutlet` / `ListMerchantOutlets`) and BNPL’s current projection sync to obtain `presences`.

### Financial Core (FC)

- FC is the sole financial truth.
- Payment Link flow must depend on durable FC results:
  - successful outcome drives checkout completion (no dependence on browser redirect outcomes)
- Late/duplicate FC results must be idempotent:
  - avoid double-contract creation
  - avoid regressing state

### Gateway (trusted auth boundary)

- Customer endpoints for payment links must:
  - accept only the already-authenticated customer identity
  - strip/ignore any untrusted client-supplied auth headers
- Merchant management endpoints for payment links must:
  - use gateway AuthContext + permission checks

### Frontend

- Payment link UX must:
  - show whether token is valid/current/expired/rotated
  - avoid any OTP entry for login flow
  - poll or consume checkout lifecycle status after FC result (depending on chosen integration path)

## LOCKED answers (Phase 6)

1. **Q1 = B (completed)** — Auto-completion uses checkout status `completed` with
   `completion_method = automatic` on durable FC success for
   `purchase_channel = payment_link`. Do **not** route payment-link sessions through
   `verify_pending` / `verified_by_merchant` or synthesize terminal evidence.
   `ApplyPaymentSucceeded` branches on `PaymentLinkPurchaseChannel` and calls
   `MarkCompletedAutomatic`.

2. **Q2 = B (presence)** — Payment Links bind to a stable Merchant Presence identity
   (`merchant_presence_id` / external presence id), not only outlet + PHYSICAL/VIRTUAL
   enum. BNPL projects presence locally and public resolve returns presence display
   fields without credit facts.

3. **Q3 = A+B** — Merchants learn payment-link purchase completion via:
   - **A**: existing Kafka / checkout lifecycle outbox events, and
   - **B**: gateway-auth merchant `list_sales` (and siblings) filtered/exposed with
     `purchase_channel = payment_link`, reusing contract listing (no parallel sales
     repo; no customer credit secrets).

4. **Q4 = A** — Customer payment-link APIs live under
   `/api/v1/payment-links/{token}/...` with normal BNPL JWT auth
   (`x-auth-subject-id`; see the current [identity flow](payment-link.md#new-commitment-versus-historical-continuation)). No JWT mobile claim, checkout OTP, merchant phone,
   no terminal. Nested JWT session steps reuse Checkout Session + Phase 5 UCs
   (Start / SelectSelection / Confirm internal paths) with
   `purchase_channel` frozen as `payment_link` from the resolved link.

## Previously blocking questions (resolved above)

The historical open-question text is retained only as context; treat the LOCKED
answers as authoritative for implementation and review.

## Delivery close verification

- `make test-all`: unit **3232** (3 skipped) + integration **3428** (6 skipped) — **PASS**
- Race (`go_json nomsgpack development`): `checkoutsessionuc`, `merchantpaymentlinkuc`,
  `merchantsettlementuc` — **PASS**
- `list_sales` `purchase_channel` filter is applied in SQL (list + count), not in-memory
- Docs: `doc/delivery/phase-6-payment-links.md` (+ `.fa.md`),
  `doc/delivery/production-readiness.md` (+ `.fa.md`),
  `doc/architecture/payment-link.md` (+ `.fa.md`),
  `doc/integration/external-services-checklist.md` (+ `.fa.md`)
- Phase 7 **not** started

