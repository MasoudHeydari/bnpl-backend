# Checkout architecture (Phase 5)

> Phase 6 adds an authenticated token-only Payment Link continuation; Online/POS OTP and merchant verification are unchanged. See [Payment Link architecture](payment-link.md).

**Status:** Phase 5 implementation **COMPLETE**.

Persian summary: [`checkout-architecture.fa.md`](checkout-architecture.fa.md).

Audit (locked decisions + closed gaps): [`checkout-phase5-audit.md`](checkout-phase5-audit.md).

Delivery report: [`../delivery/phase-5-checkout.md`](../delivery/phase-5-checkout.md).

Partner integration: [`../integration/partner-checkout.en.md`](../integration/partner-checkout.en.md).

## Locked decisions (Q1–Q4)

| # | Decision | Locked answer |
| --- | --- | --- |
| Q1 | Several FinancingPlans for one CreditKind | **C** — ordered `financing_plan_codes` in checkout policy; first ACTIVE, merchant/channel-eligible, amount-fit plan wins |
| Q2 | Merchant gate source of truth | **yes** — Phase 3 plan + channel eligibilities; legacy `merchant_credit_kind_eligibilities` deleted |
| Q3 | Customer auth for online/POS | **B** — phone + checkout OTP; normal login only for `payment_link` (Phase 6) |
| Q4 | Trusted channel + POS scope | **A** — `merchant_terminals.channel`; Partner Create derives channel; POS uses Checkout Session + `external_pos_gps_id` |

`payment_link` issuance and automatic completion are **Phase 6 COMPLETE** — see
[`payment-link.md`](payment-link.md). Online/POS remain OTP + merchant-verify paths.

## Target flow (online + POS)

1. Partner Create (`POST /api/v1/partner/checkout-sessions`) with terminal auth.
   `purchase_channel` is derived from `merchant_terminals.channel` (`online`|`pos`);
   POS also carries `external_pos_gps_id` → PHYSICAL outlet mapping.
2. Optional Partner `PUT .../credit-kind` stores **preferred** credit kind only
   (UI default). No Decision, no Offer, no generation bump.
3. Customer opens Hosted Checkout (`/api/v1/checkout-sessions/{token}`), binds
   identity (phone + OTP for online/POS).
4. Hosted GET lists **credit options** (registry-backed) with remaining/spendable
   amounts; preference is pre-selected only if still available
   (`default_credit_kind`).
5. Customer `PUT .../selection` chooses a credit kind → BNPL resolves checkout
   policy + ordered `financing_plan_codes`, Phase 3 plan/channel eligibility,
   and an effective `merchant_cooperation` agreement; creates Decision + Offer
   freezing plan version/code, channel, and fee rates.
6. Customer requests OTP, then Confirm. Confirm re-checks purchase gate, Merchant
   Reference admission, and Phase 3 frozen plan + channel + agreement honorability
   (`RevalidateCheckoutOffer`), then claims confirming and starts the
   confirmation saga.
7. Contract is created `payment_pending`; FC CreatePayment; activation only on
   authoritative FC result. Merchant commission/settlement quote uses the
   **frozen** `financing_plan_code` from contract/allocation (never count-derived).

## Lifecycle & state transitions

Session statuses (common happy path):

```text
open → confirming → processing → verify_pending → completed
```

Also terminal: `canceled`, `expired`, `unavailable`. Merchant-funding policies may
complete without a PSP redirect; failed payment initiation can return the session
to `open`. Cancellation/expiration is not legal in every in-progress state —
always follow server status.

Evaluation generation:

- Starts at 1 on Create.
- Customer **re-selection** of a different kind bumps generation (prior Decision
  stays immutable). Same-kind selection is idempotent.
- Partner preference PUT does **not** bump generation.
- Confirm and OTP are fenced to the generation the customer saw.

Contract path after Confirm:

```text
payment_pending → (authoritative FC result) → active
```

Browser return and PSP redirects are informational only. Merchant fulfillment
requires Partner Inquiry `verify_pending` then idempotent `POST .../verify`.

## Shared financial admission and completion (POS, Website, Payment Link)

Opening, binding a customer, obtaining a Decision/Offer and selecting terms do not acquire a financial Checkout Claim or reserve exposure. Financial confirmation admission is serialized in PostgreSQL for the legal Credit Owner (including accounts and credit products), not just Customer or Merchant. A conflict rejects a second purchase before a new contract, attempt or financial write can start. The original, financially admitted checkout owns its durable claim across restart, ambiguous outcome and safe retry. Successful recognition, active contract and persisted credit exposure release only that claim; a prior checkout awaiting merchant verification/cancellation can coexist with a new purchase using remaining credit. Authoritative evidence is never inferred from browser redirects or wall-clock expiry.

Published Point Payment Links persist an actual checkout state and exact Point/link revision, with no synthetic Outlet. Successful automatic completion is written durably with contract activation/recognized entitlement; merchant Sales uses completed checkout evidence and existing access scope. POS/Website require timely `merchant_verified`, while Payment Link uses `automatic`. A missed deadline produces durable `cancellation_pending`: no new Position or payout is authorized; exact previously authorized financial commands remain recoverable. Until the deferred financial cancellation integration establishes authoritative committed effects, retain previous financial evidence and exposure; do not claim refund/cancellation success. See the [verification timeout decision](#verification-timeout-and-deferred-financial-cancellation).

A definitively unsuccessful initial payment can return to `open` with the same contract and decision, until the effective payment deadline. A distinct authorized retry has a new client-generated Idempotency-Key; the backend selects and fences the current definitively failed predecessor; it rechecks credit, source, terms and deadline. The new attempt persists an immutable retry_of_attempt_id; uniqueness ensures only one replacement for each predecessor. A replay resolves the command-bound attempt instead of choosing the latest; recovery never authorizes a new attempt. An unseen key arriving after another replacement has definitively failed can authorize the next replacement, but an overlapping request that previously observed an older predecessor must not retarget. See [Checkout payment retry rules](../ai/checkout-payment-retry.md). The original command is bound to the initial Saga identity. The public payment_required is a current action projection, distinct from frozen activation mode. Unknown or contradictory results retain the existing command and require reconciliation. A safe owner-authorized cancellation fences the original purchase; never free credit solely on an expired Checkout TTL. Payment Link uses authenticated continuation, POS/Website retain fresh OTP where required.

## Credit-kind preference vs selection

| Concept | Writer | Effect |
| --- | --- | --- |
| `preferred_credit_kind` | Partner `PUT .../credit-kind` | Hosted UI default only, if still available |
| `selected_credit_kind` | Customer `PUT .../selection` | Creates Decision/Offer; freezes financing plan |
| `default_credit_kind` | Derived on Hosted GET | Preference when that option is currently available; else omitted |

Preference never restricts the customer's options and never builds an Offer.

## Financing-plan resolution

1. Customer selects a CreditKind.
2. Checkout policy (first-match) supplies ordered `financing_plan_codes`.
3. BNPL walks the list and picks the first plan that is ACTIVE, merchant-approved
   for the session channel, and within amount bounds.
4. Exact plan **version** id/code and fee rates freeze on
   `checkout_decision_allocations` (and denormalize onto `contracts`).
5. Customer financing fee, merchant commission, and settlement facts use that
   frozen code — never `FinancingPlanCodeForInstallmentCount` (removed from
   origination).

Wire `financing_plan` objects replace legacy `repayment_plan` (`pay_in_N`) labels
on checkout surfaces. Older customer-facing responses may still expose
`repayment_plan` until fully migrated.

## Merchant integration

- Auth: `X-Terminal-Id` + `X-API-Key` on `/api/v1/partner/**` only (backend, never browser).
- Create derives `purchase_channel` from the authenticated terminal.
- Optional preference via `PUT .../credit-kind`.
- Inquiry + `POST .../verify` remain the fulfillment authority.
- Direct `POST /api/v1/checkout-decisions` and
  `POST /api/v1/checkout-decisions/{id}/contracts` are **deleted** in Phase 5.
  Online and POS both use Partner Checkout Session.
- Legacy admin merchant credit-kind toggle routes are **deleted** (Q2).

Details: [`../integration/partner-checkout.en.md`](../integration/partner-checkout.en.md).

## Frontend (Hosted) integration

Hosted surface uses the public `cs_…` token only — no gateway JWT, no terminal key.

| Step | Method | Path |
| --- | --- | --- |
| Render options | `GET` | `/api/v1/checkout-sessions/{token}` |
| Select kind / build Offer | `PUT` | `.../{token}/selection` |
| Request OTP | `POST` | `.../{token}/otp` |
| Confirm | `POST` | `.../{token}/confirm` |
| Recover ambiguity | `GET` | `.../{token}/confirmation-status` |
| Navigate back | `GET` | `.../{token}/return` (`302`) |
| Cancel | `POST` | `.../{token}/cancel` |

`POST .../start` is removed (Offer preparation moved to selection).

Frontend guide: [`../frontend/bnpl-frontend.en.md`](../frontend/bnpl-frontend.en.md).

## Financial Core (FC) integration

- Contract is created `payment_pending` before any PSP redirect.
- BNPL calls FC CreatePayment; redirect URL is opaque.
- Activation, commission pinning, and settlement planning run only on an
  **authoritative** FC result (Kafka / reconciliation) — never on browser return.
- Existing event consumer, reconciliation, expiry, and recovery paths are kept.
- `payment_link` channel issuance / FC payment-link product is **Phase 6**.

## API examples (Hosted)

### GET (options)

```http
GET /api/v1/checkout-sessions/{token}
```

Returns `credit_options[]` (amounts, `purchase_allowed`, optional `financing_plan`
preview), optional `preferred_credit_kind` / `default_credit_kind` /
`selected_credit_kind`, and `offer` only after selection. Verification is
`sms_otp` with a masked destination.

### Selection

```http
PUT /api/v1/checkout-sessions/{token}/selection
Content-Type: application/json

{"credit_kind":"pay_in_installments","expected_evaluation_generation":1}
```

Creates Decision/Offer when the kind is available. Response includes
`selected_credit_kind`, `evaluation_generation`, and privacy-safe `offer`.

### OTP + Confirm

```http
POST /api/v1/checkout-sessions/{token}/otp
{"evaluation_generation":1}

POST /api/v1/checkout-sessions/{token}/confirm
{"evaluation_generation":1,"otp":"123456"}
```

If `reconfirm_required=true`, show refreshed terms and obtain a new OTP for the
new generation. `payment_required` + `redirect_url` are not proof of payment.

## Plan identity

- Source of truth: Financing Plan code/version frozen on
  `checkout_decision_allocations` and denormalized on `contracts`.
- Customer financing fee, merchant commission, and merchant settlement policy
  facts use that frozen code.
- `FinancingPlanCodeForInstallmentCount` is removed from origination.

## Obsolete / deleted in Phase 5

- `OfferPreparationMode` and pre-selection Offer building.
- `POST /api/v1/checkout-sessions/{token}/start`.
- Direct `POST /api/v1/checkout-decisions` and
  `POST /api/v1/checkout-decisions/{id}/contracts`.
- Admin `GET|PUT /api/v1/admin/merchants/{id}/credit-kinds…`.
- Legacy `merchant_credit_kind_eligibilities` gate.
- Count-derived financing plan identity at origination.

## Related docs

- Partner integration: [`../integration/partner-checkout.en.md`](../integration/partner-checkout.en.md) /
  [`../integration/partner-checkout.md`](../integration/partner-checkout.md)
- Financing plan: [`financing-plan.md`](financing-plan.md)
- Fees and settlement: [`fees-and-settlement.md`](fees-and-settlement.md)
- Frontend: [`../frontend/bnpl-frontend.en.md`](../frontend/bnpl-frontend.en.md)
- Delivery: [`../delivery/phase-5-checkout.md`](../delivery/phase-5-checkout.md)

## Independent review scope and product decisions

P5-01 is **ACCEPTED_RISK**: after Customer Reference binding, the existing pre-OTP Hosted projection still includes limited balances; the merchant receives the checkout token and can read the same existing surface. Binding is not OTP authorization, and accepted exposure is not permission to add customer data. Payment Link retains authenticated customer login.

P5-07 is **DEFERRED by the Product Owner**: see the current [verification timeout and deferred financial cancellation](#verification-timeout-and-deferred-financial-cancellation) decision. Phase 4 Cancellation, standalone Refund and new Recovery remain deferred.

Managed Preview, Selection and historical Offer identity are resolved or frozen plan code, version, installment count and initial-payment requirement. The historical contract view references the exact immutable version. Product-specific rejection leaves selection open when no global restriction applies. The Preview is advisory; final commitment and provider authority remain separate gates.

<a id="verification-timeout-and-deferred-financial-cancellation"></a>

## Verification timeout and deferred financial cancellation

**Current owner decision:** the merchant is responsible for submitting Verify on
time for purchases requiring manual merchant verification (Online/Website and
POS). Automatic financial cancellation after a missed Verify deadline is
intentionally deferred; it is not a blocker to continued development of other
BNPL capabilities. This decision does not waive Verify, establish financial
success, or certify end-to-end live financial cancellation readiness. Payment
Links, including Acceptance Point Payment Links, retain their existing automatic
commercial completion path after authoritative financial success.

### Current behavior and safety boundary

- After durable financial success, the session enters `verify_pending`. The
  verification policy v1 stores `verification_deadline_at` as verification
  pending time plus **30 minutes**; Verify is permitted strictly before that
  stored deadline. Merchant/outlet ownership, order identity, linked active
  contract and idempotent replay of a previously accepted Verify remain required.
  A new Verify at or after the deadline is rejected, even before the expiry job
  runs. Merchant responsibility does not permit BNPL to verify on its behalf.
- `checkout_verification_expiry` locks due `verify_pending` rows (batch and
  `FOR UPDATE SKIP LOCKED`), marks them `cancellation_pending` and enqueues
  `bnpl.checkout.cancellation_pending.v1` in the same local transaction as the
  transition. It does **not** start `contract_cancellation_request`, call FC,
  cancel the linked contract, reverse an entitlement, refund money, or release
  financial exposure. The event is lifecycle evidence, not a financial receipt.
- `cancellation_pending` is non-fulfillable, not a completed financial
  cancellation; neither timeout nor an operational action alone can mark it
  `completed`/`canceled`. The linked contract's valid prior financial evidence
  and exposure remain until a valid financial resolution. This pending case
  may persist indefinitely and reduce remaining spendable credit; it requires
  operational follow-up as an unresolved obligation, not a manual alteration of
  financial truth. A previously activated purchase does not bar another purchase
  using genuinely remaining credit under the existing credit-owner rules.
- Settlement due-selection and the final dispatch authorization require the
  exact linked `completed` Checkout with positive commercial completion evidence
  (`merchant_verified` before the deadline for Online/POS, `automatic` for Payment
  Link). No new Position activation or settlement payout is authorized for an
  unverified/pending purchase. Recovery of previously authorized operations and
  application of authoritative historical results remain distinct, preserved
  paths. See `merchantsettlementinstallmentrp.commercialCheckoutMatch` and
  `merchantsettlementuc.loadSharedClaim`.
- The current `contractuc.Cancel` initiation gate remains disabled in runtime
  composition; existing cancellation replay/recovery and authoritative evidence
  handling remain intact. The cancellation saga is separate, not wired to the
  timeout transition. The cancellation integration selected for Noop/real gRPC
  providers currently returns unsupported rather than declaring success. A
  customer-owned cancellation command, transport ACK, and elapsed time are not
  evidence of committed financial compensation.

Implementation sites: [`ExpirePendingMerchantVerifications`](../../pkg/core/usecase/checkoutsessionuc/expire_pending_verifications.go),
[`VerifyByMerchant`](../../pkg/core/usecase/checkoutsessionuc/verify_by_merchant.go),
[`checkoutverification/v1`](../../pkg/core/policy/staticpolicy/checkoutverification/v1/policy.go),
[`Cancel`](../../pkg/core/usecase/contractuc/cancel.go),
[`cancellation saga`](../../pkg/core/usecase/contractuc/cancellation_saga.go) and
[`cancellation Noop`](../../pkg/adapter/external/services/financialcore/contractcancellation/noop/client.go).
Operational tracking: [BNPL-OPS-004](../coordination/bnpl-operations/README.md#bnpl-ops-004).

### Agreed future Financial Core boundary (not implemented)

The Product Owner's coordination with FC records the following future contract:
package `parstis.financial.financingcancellation.v1`, service
`FinancingCancellationService`, RPCs `ApplyFinancingCancellation` and
`GetFinancingCancellationStatus`. This identifies the intended integration;
there is no new BNPL Proto, client, configured RPC, feature flag or executable
cancellation flow. Wire details and committed-result semantics must be available
before implementation. See [FC-008](../coordination/financial-core/README.md#fc-008).

FC owns the complete cancellation of financial effects: reversal of the merchant
entitlement, correction of receivable, payable and fee, refund of money actually
collected to the customer's wallet where applicable, durable lookup of the
operation by stable identity, and an authoritative receipt of committed effects.
With no upfront payment, no initial cash refund may be invented; with upfront
payment, the actual collected amount and wallet effect need FC evidence. Any
other already-collected amounts or existing settlement/recovery effects must be
covered by the authoritative contract. Wallets, balances and refunds are FC
responsibilities; BNPL must not implement an independent wallet or money transfer.

Completion of this deferred item requires explicit wire contract and receipt
validation (including already-sent/paid settlement and recovery effects), stable
idempotent Apply/Get recovery for timeout/ambiguous results/restart, preservation
of current financial and commercial fences, and local finalization only after
verified committed effects. Validate purchases with and without upfront payment,
late/duplicate/conflicting evidence, cancellation versus payout, and successful
replay without a second financial effect in isolated tests and subsequently a
controlled FC integration. Maintain pending and escalate operationally when the
result is unknown, rejected or incomplete. Do not change the existing state
machine, credit-release policy or refund contract merely to make timeout appear
resolved.

## Durable Point financial command execution

- The command identity (command ID, operation, fingerprint and immutable input)
  is persisted before dispatch. A short transaction locks the row, claims a
  generation and lease token, and records the dispatch. The RPC runs outside the
  transaction.
- An active lease returns an in-progress outcome immediately. No synchronous
  polling or second external request occurs. The existing Point confirmation
  in-progress conflict is retryable using the same confirmation, not a new
  purchase or payment attempt. Workers use existing recovery scheduling.
- In the ordinary PostgreSQL path, a successful replay or active-lease rejection
  takes one locked read; first dispatch takes four statements (locked lookup,
  insert-returning, conditional claim, mark dispatching), expired exact-replay
  dispatch takes three. Result reconciliation takes a locked read and update.
  These counts exclude transaction/connection management, rare concurrent
  insert fallback and application-specific queries; they do not depend on lease duration.
- Exact replay keeps the original financial command identity and input.
  Settlement operations without an authoritative exact-replay guarantee remain
  unresolved after ambiguous dispatch; transport errors are not evidence of failure.
- Dispatch history authenticates late responses using the original generation
  and token as well as command ID, operation and fingerprint. Only compatible,
  complete authoritative evidence may finalize the command across generations.
  A stale failure, partial response or conflict cannot clear a newer lease.
  A valid, nonzero FC entitlement UUID survives an incomplete recognition
  response; an invalid or absent UUID contributes no trusted evidence. UUIDs
  are structurally validated before parsing at external boundaries and stored
  canonically (the dedicated contract binding is PostgreSQL UUID; generic
  receivable references remain distinct). Canonical, case-insensitive
  hexadecimal, compact 32-digit, correctly braced and case-insensitive
  `urn:uuid:` representations are valid. Zero, whitespace (including leading
  or trailing whitespace), invalid prefixes/suffixes, arbitrary wrappers,
  invalid separators and invalid hexadecimal are rejected. Text SQL scans and
  text/JSON decoding use the same validator; raw 16-byte database UUIDs remain
  supported but zero is rejected. Only a complete validated receipt becomes successful. Entitlement
  replay metadata is not a financial fact; timestamp comparisons use the
  database's microsecond precision, and JSON retains integer precision.
- An unresolved financial integrity incident is independent of execution
  status. `conflict_evidence` retains append-only authoritative observations,
  generation, detection time and reason alongside the original result, evidence,
  and immutable command/aggregate identity. A prior success stays succeeded;
  a later compatible response cannot resolve an incident automatically. No
  claim, replay or new dependent dispatch can consume conflicted evidence.
  Contract binding transactions check the durable conflict. A position
  activation depends on the successful entitlement of its originating sale;
  its command ID is derived from the exact contract ID and the immutable
  source type, source ID/version, external merchant and accepted entitlement
  ID are checked. Settlement depends independently on the current sale's
  entitlement and the accepted position execution (exact activation identity
  and result); it also checks the pinned destination and currency. A shared
  position is not treated as belonging to its originating sale: conflict on
  one entitlement blocks that sale, not other healthy entitlements; conflict
  on the position blocks new operations depending on that position.
- All dependent execution rows, including the target, are locked once in
  ascending UUID order inside the same short Claim transaction; duplicate or
  self-referential dependencies are rejected. Claim and marking dispatch are
  committed only if every prerequisite is successful, related and free of
  durable conflict. Cached receipts are checked against the execution result
  and the same dependency guards; a receipt read for historical inspection
  is not authorization for new financial work. A contradiction committed
  before Claim blocks dispatch. A contradiction committed after Claim
  cannot atomically cancel an external RPC: reconcile the already-started
  operation and preserve its valid late result, without authorizing another
  dispatch or resolving the dependency incident. No network call occurs under
  these locks. The ordinary replay/claim SQL counts above are unchanged; add
  one locked read for position activation, two for settlement Claim. The
  separate pre-Claim position conflict transaction is removed.
- PostgreSQL protects `conflict_evidence` as an ordered JSONB array: the exact
  prefix (ordinal and JSONB equality) must remain unchanged, including duplicate
  observations and nested values. Containment alone was insufficient. Evidence
  maps protect each existing top-level value by JSONB equality; new facts may
  be appended without modifying previous facts. Dispatch-token map values are
  scalar UUID strings and the existing containment guard remains sufficient
  for old generation keys. Successful results, generation and lease fencing
  remain unchanged. Kafka takes a
  committed financial-evidence conflict through its existing nonretryable/DLQ
  route; ordinary conflicts and in-progress outcomes remain retryable. No
  manual resolution API exists: preserve the evidence for operational review
  against the authoritative FC record. Never delete or rewrite the incident.
- The dispatch-token history stays append-only JSONB: in an isolated PostgreSQL
  18.4 experiment, 1/10/100/1000 dispatches occupied approximately
  50/459/4596/46897 bytes per JSONB value. At 1000 dispatches, the combined
  locked read, claim, append and reconcile server time was about 3.5 ms; this
  excludes network, transaction and Go overhead. TOAST handles larger values.
  No observed production retry rate justifies a redesign or history pruning.
  A separate PostgreSQL 18.7 runtime-role benchmark on ordered conflict
  histories of 0/1/10/100/1000 observations measured approximately
  0.090/0.157/0.241/1.493/10.912 ms per row for ordinary Claim at zero or
  appending one observation otherwise. At 1000 observations, the prior
  containment guard took 236.719 ms per row. These synthetic server-only
  figures exclude Go, network and commit costs. No new application SQL round trips, table,
  or history pruning are introduced.
- A confirmed Point checkout with definitive unsuccessful upfront payment and
  no collection/entitlement evidence is canceled atomically. The buyer may
  begin a new checkout; the recorded confirmation and original payment attempt
  cannot be repurposed. Unknown outcomes remain pending. A verified late
  successful payment for a terminal attempt is persisted and routed to
  reconciliation, not silently discarded or treated as a fresh purchase.
  A matched unsuccessful observation after confirmed success, or a later
  successful observation with a different authoritative paid-at timestamp, is
  also a durable reconciliation incident; the original successful attempt and
  exposure are not reversed. The unsuccessful observation does not generate a
  successful-payment application acknowledgement. Recovery cannot infer
  financial failure from absent or expired leases, and duplicate success while
  the entitlement call is in progress does not dispatch another entitlement.
- These execution guarantees do not enable the separate Point financial
  confirmation gate or automatic settlement dispatch.
