# Checkout architecture (Phase 5)

> Phase 6 adds an authenticated token-only Payment Link continuation; Online/POS OTP and merchant verification are unchanged. See [Payment Link architecture](payment-link.md).

**Status:** Phase 5 implementation **COMPLETE**.

Persian summary: [`checkout-architecture.fa.md`](checkout-architecture.fa.md).

Audit (locked decisions + closed gaps): [`checkout-phase5-audit.md`](checkout-phase5-audit.md).

Delivery report: [`../delivery/phase-5-checkout.md`](../delivery/phase-5-checkout.md).

Partner integration: [`../integration/partner-checkout.en.md`](../integration/partner-checkout.en.md).

## Shared Point Checkout

A reusable Point link is not a financing plan. On authenticated creation the
source version, customer, amount, currency and optional description are fixed.
The read projection assesses available exact plan versions without allocating
credit or creating decisions. Selection fences the chosen version and evaluation
generation; a replacement is allowed only before commitment. Confirm and
recovery preserve the exact decision, contract, Annex and quote for that version.
A later Point-plan pause does not cancel previous commitment evidence. Completed
automatic sessions return a receipt matching the existing merchant Sales ID.
See [Payment Link architecture](payment-link.md).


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
   BNPL resolves the enabled POS/GPS mapping from the authenticated Outlet server-side; `external_pos_gps_id` is not a Partner Create body field.
2. Optional Partner `PUT .../credit-kind` stores **preferred** credit kind only
   (UI default). No Decision, no Offer, no generation bump.
3. Customer opens Hosted Checkout (`/api/v1/checkout-sessions/{checkout_session_token}`), binds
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

Published Point Payment Links persist an actual checkout state and exact Point/link revision, with no synthetic Outlet. Successful automatic completion is written durably with contract activation/recognized entitlement; merchant Sales uses completed checkout evidence and existing access scope. POS/Website require timely `merchant_verified`, while Payment Link uses `automatic`. A missed deadline produces durable `cancellation_pending`: no new Position or payout is authorized; exact previously authorized financial commands remain recoverable. Until the financial cancellation integration establishes authoritative committed effects, retain previous financial evidence and exposure; do not claim refund/cancellation success. See the [verification timeout decision](#verification-timeout-and-deferred-financial-cancellation).

For the current retry admission, client-key/attempt lineage, OTP, recovery and
financial evidence contract, see [Checkout payment retry](#checkout-payment-retry).
The public `payment_required` is a current action projection, distinct from
frozen activation mode. Safe owner-authorized cancellation fences the original
purchase; elapsed Checkout TTL alone never authorizes release of credit.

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
| Render options | `GET` | `/api/v1/checkout-sessions/{checkout_session_token}` |
| Select kind / build Offer | `PUT` | `.../{checkout_session_token}/selection` |
| Request OTP | `POST` | `.../{checkout_session_token}/otp-challenges` |
| Confirm | `POST` | `.../{checkout_session_token}/confirm` |
| Recover ambiguity | `GET` | `.../{checkout_session_token}/confirmation-status` |
| Navigate back | `GET` | `.../{checkout_session_token}/return` (`302`) |
| Cancel | `POST` | `.../{checkout_session_token}/cancel` |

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
GET /api/v1/checkout-sessions/{checkout_session_token}
```

Returns `credit_options[]` (amounts, `purchase_allowed`, optional `financing_plan`
preview), optional `preferred_credit_kind` / `default_credit_kind` /
`selected_credit_kind`, and `offer` only after selection. Verification is
`sms_otp` with a masked destination.

### Selection

```http
PUT /api/v1/checkout-sessions/{checkout_session_token}/selection
Content-Type: application/json

{"credit_kind":"pay_in_installments","expected_evaluation_generation":1}
```

Creates Decision/Offer when the kind is available. Response includes
`selected_credit_kind`, `evaluation_generation`, and privacy-safe `offer`.

### OTP + Confirm

```http
POST /api/v1/checkout-sessions/{checkout_session_token}/otp-challenges
{"expected_evaluation_generation":1}

POST /api/v1/checkout-sessions/{checkout_session_token}/confirm
{"expected_evaluation_generation":1,"otp_code":"123456"}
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
- `POST /api/v1/checkout-sessions/{checkout_session_token}/start`.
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

P5-07 is **receipt-gated for the FC V10 candidate zero-upfront slice**: see the current [verification timeout and deferred financial cancellation](#verification-timeout-and-deferred-financial-cancellation) decision. General manual Phase 4 Cancellation, standalone Refund and new Recovery remain deferred.

Managed Preview, Selection and historical Offer identity are resolved or frozen plan code, version, installment count and initial-payment requirement. The historical contract view references the exact immutable version. Product-specific rejection leaves selection open when no global restriction applies. The Preview is advisory; final commitment and provider authority remain separate gates.

<a id="verification-timeout-and-deferred-financial-cancellation"></a>

## Verification timeout and receipt-gated financial cancellation

**Current owner decision:** merchant Verify remains mandatory for Online/Website and POS.
FC V10 now implements the candidate zero-upfront timeout cancellation slice, subject to
FC registration and integration acceptance. Payment Links, including Acceptance Point
Payment Links, retain their automatic completion after authoritative financial success.

### Current behavior and safety boundary

- After durable financial success, the session enters `verify_pending`. The
  verification policy v1 stores `verification_deadline_at` as verification
  pending time plus **30 minutes**; Verify is permitted strictly before that
  stored deadline. Merchant/outlet ownership, order identity, linked active
  contract and idempotent replay of a previously accepted Verify remain required.
  A new Verify samples the injected business clock after acquiring the session
  row lock and checking the linked active contract, immediately before the
  policy decision and completion write. The same instant is used for the
  strict SQL deadline predicate, receipt and outbox. Arrival before the deadline
  does not authorize an operation that acquires its lock or connection too
  late. A new Verify at or after the deadline is rejected, even before the
  expiry job runs; a valid successful replay retains its original receipt and
  timestamp. Merchant responsibility does not permit BNPL to verify on its behalf.
- `checkout_verification_expiry` locks due `verify_pending` rows (batch and
  `FOR UPDATE SKIP LOCKED`), marks them `cancellation_pending` and enqueues
  `bnpl.checkout.cancellation_pending.v1` in the same local transaction as the
  transition. A separate bounded sweep resumes persisted pending sessions and
  starts the existing `contract_cancellation_request` Saga only for recognized
  zero-upfront Online/POS debt. It never impersonates a customer. The Saga
  journals the immutable command before FC, queries exact Get and replays Apply
  only when FC returns receipt_not_found. Timeout itself is not a financial receipt.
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
  handling remain intact. The internal timeout path is separate from customer
  initiation. The gRPC provider uses the official FinancingCancellationService;
  Noop fails closed. Only a validated persisted receipt permits cancellation
  of unpaid installments, principal reduction, and one exposure release. A
  customer-owned cancellation command, transport ACK, and elapsed time are not
  evidence of committed financial compensation.

Implementation sites: [`ExpirePendingMerchantVerifications`](../../pkg/core/usecase/checkoutsessionuc/expire_pending_merchant_verifications.go),
[`VerifyByMerchant`](../../pkg/core/usecase/checkoutsessionuc/verify_by_merchant.go),
[`checkoutverification/v1`](../../pkg/core/policy/staticpolicy/checkoutverification/v1/policy.go),
[`Cancel`](../../pkg/core/usecase/contractuc/cancel.go),
[`cancellation saga`](../../pkg/core/usecase/contractuc/cancellation_saga.go) and
[`cancellation Noop`](../../pkg/adapter/external/services/financialcore/contractcancellation/noop/client.go).
Operational tracking: [BNPL-OPS-004](../coordination/bnpl-operations/README.md#bnpl-ops-004).

The timeout worker claims eligible sessions in a separately committed
generation-fenced queue lease, skipping already claimed rows and ordering by
retry eligibility. It persists safe failure categories, bounded backoff and
slow integrity review without treating a database/FC error as evidence of
absence. A failure on one row cannot monopolize the queue. Only the
authoritative cancellation receipt permits local economic finalization.

SEP admission is a new consent-bound request to FC within the **original
Contract.ExpiresAt**, not an automatic extension based on the old bank session.
Ordinary payment initiation and display of customer action still require the
effective deadline (the earlier applicable contract and FC session expiry).
Exactly at the deadline is excluded. Recovery of already-dispatched commands
and authoritative late success retain their separate evidence path; neither
the 30-minute discussion nor bank-session expiry alone authorizes replacement.

### Financial Core contract and rollout boundary

The FC V10 candidate publishes `parstis.financial.financingcancellation.v1`,
`FinancingCancellationService.ApplyFinancingCancellation` and
`GetFinancingCancellationStatus`. BNPL uses only the stable operation source
and original entitlement on the wire. The receipt must match committed debt
reduction, currency and the originally collected refundable cash. The FC
candidate currently registers only zero-upfront opt-in. No unsupported wallet
operation is automatically dispatched; an unresolved or incompatible outcome
remains pending and never releases exposure. See [FC-008](../coordination/financial-core/README.md#fc-008).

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
- The earlier integrity review canceled a confirmed Point checkout immediately
  after definitive unsuccessful upfront payment without collection/entitlement
  evidence. The subsequent retry implementation (commit `fb235373`) reopens
  the same checkout while payment initiation remains allowed at the effective
  deadline; otherwise, or after explicit authorized cancellation, the
  no-evidence purchase is canceled atomically. An eligible buyer retry binds a
  new key to the failed predecessor; replay never repurposes an existing
  attempt. See `checkoutsessionuc.applyPointUpfrontFailure` in
  [point_terminal_payment.go](../../pkg/core/usecase/checkoutsessionuc/point_terminal_payment.go)
  and the current [retry contract](#checkout-payment-retry).
  Unknown outcomes remain pending. A verified late
  successful payment for a terminal attempt is persisted and routed to
  reconciliation, not silently discarded or treated as a fresh purchase.
  A matched unsuccessful observation after confirmed success, or a later
  successful observation with a different authoritative paid-at timestamp, is
  also a durable reconciliation incident; the original successful attempt and
  exposure are not reversed. The unsuccessful observation does not generate a
  successful-payment application acknowledgement. Recovery cannot infer
  financial failure from absent or expired leases, and duplicate success while
  the entitlement call is in progress does not dispatch another entitlement.
- These historical integrity-review changes did not by themselves enable the
  separate Point financial confirmation gate or automatic settlement dispatch.
  Do not read that historical observation as a current availability statement;
  use the current admission, completion and settlement sections above.

<a id="checkout-payment-retry"></a>

## Checkout payment retry

The public Checkout confirm endpoint is the same for the initial payment and
every explicit buyer retry. These rules apply to POS, Website, hosted checkout,
Outlet Payment Link, Point Payment Link, and authenticated continuation. The
backend owns financial identity and predecessor selection. A definitively
unsuccessful initial payment can return to `open` with the same contract and
decision until its effective payment deadline; after an authorized safe
cancellation, a buyer may start another purchase subject to normal admission.

### Public transport and authorization

- The client MUST generate the HTTP `Idempotency-Key` for the first confirm and
  each distinct explicit retry. The key must be 1–256 bytes after trimming;
  missing, empty, repeated and comma-joined ambiguous headers are rejected.
  The server MUST NOT issue a retry-specific key, token, or extra public
  version. The former `retry_payment_token` is not part
  of the request/response contract; clients MUST NOT send an internal PaymentAttemptID.
- For a network replay the client MUST keep the same key and business payload.
  OTP is transient authentication evidence, not the financial identity. All
  existing OTP, authentication, permissions, ownership and generation checks
  MUST remain. Only OTP-required channels include an OTP in the existing body.
- GET/status MAY report `payment_retry_available` and/or `next_action=retry_payment`.
  This is observational, not final admission. The server MUST revalidate
  the purchase before authorizing a replacement. Use the existing status/poll
  endpoint after a lost response or consumed OTP; a consumed OTP MUST NOT
  authorize another public operation. Unknown financial results require recovery
  and reconciliation, not a new key.

Example request to the existing hosted confirm endpoint:
```http
POST /api/v1/checkout-sessions/{checkout_session_token}/confirm
Idempotency-Key: 550e8400-e29b-41d4-a716-446655440001
Content-Type: application/json

{"expected_evaluation_generation":1,"otp_code":"123456"}
```

Authenticated Payment Link confirm uses the same header and generation without
the purchase OTP. Neither response nor request contains a replacement credential.

### Command identity, predecessor, and concurrency

- A known command MUST resolve its original durable PaymentAttempt under
  `checkoutPaymentIdempotencyKey` and the installment-scoped unique index,
  never the latest row just because the original failed. An original Confirm
  remains bound to its original confirmation Saga/Point claim; it is not a
  replacement. An unseen command MAY target the current eligible failed
  attempt. New attempts MUST retain `retry_of_attempt_id`, not create a new
  contract or duplicate exposure.
- At most one active/unresolved initial payment attempt, at most one replacement
  per predecessor, and at most one succeeded attempt per installment are
  mandatory. Retry MUST NOT proceed after success, paid/applied evidence,
  unknown result, unresolved failure/cancellation, reconciliation or manual
  review. The previous terminal failure/cancellation MUST be definitive.
- Keep the immutable payment snapshot, financial idempotency key and command
  receipt for infrastructure recovery. New buyer retry is distinct from
  infrastructure retry; it MUST NOT reset existing infrastructure retry
  budgets. Do not invent a retry count cap for explicit buyer retries.
- Internal fencing MUST survive removal of public fields: generic retry holds
  the selected attempt locally and rechecks `current.ID` under contract and
  attempt locks. Point retry captures the current ID in its first server read
  (including the GET used internally to classify the Point HTTP confirmation),
  carries that observation through subsequent ownership/offer reads, resolves
  known commands first, and rechecks the ID after external admission under
  its transaction locks. OTP continuation carries the attempt observed
  under OTP locks internally. An initial command waiting for an existing Saga
  or claim MUST NOT turn into a replacement without a new admission.
- New retry admission MUST revalidate contract deadline/state, session,
  customer/credit-owner binding, credit and guarantee, merchant/source,
  current legal agreement and applicable Point/channel/settlement evidence.
  It MUST NOT change amount, currency, installments, frozen destination or
  policy. Preserve the existing lock order and transaction boundaries. No
  external calls inside database transactions. A correct OTP for an unseen
  replacement MUST NOT be consumed if the already-visible local credit state
  fails admission (including revoked/expired account or insufficient credit).
  Read the current account and frozen allocation without new row locks in the
  OTP transaction, after code verification and known-command classification.
  The later financial transaction MUST repeat the authoritative locked check;
  a state change after OTP consumption is still rejected at that boundary.
- Merchant funding without upfront payment MUST NOT fabricate an initial
  PaymentAttempt or duplicate entitlement. Preserve late or contradictory FC
  evidence and defensive reconciliation even though the business assumption
  supplied by the owner is that FC never confirms financial success after an
  authoritative terminal failure/cancellation. Tests with Fake FC do not prove
  that assumption for the real service.

#### Three distinct scenarios

1. K1 was recorded as B after A failed. Replaying K1 after B fails accesses B;
   it MUST NOT create C, even if a fresh OTP is presented.
2. A new K2 has never been recorded and first enters processing after B
   definitively fails. If current admission succeeds, C may be created with
   B as its persisted predecessor. The browser need not identify B.
3. Two overlapping new commands K1 and K2 both observe failed A. K1 commits B.
   Even if B fails before K2 resumes, K2 MUST NOT be retargeted to C.
   A known command is checked before the stale-predecessor conflict, so
   simultaneous replay of K1 still converges on B.


### Transaction failure and recovery

Local rollback and ambiguous commit are different outcomes. A rejected
transaction MUST NOT leave a partial Attempt, item snapshot, key/lineage,
Contract change, released Credit Owner Claim or outbox event. The same buyer
key can be retried after rollback. A committed Attempt whose acknowledgement
was lost MUST remain addressable by the original key, even across a new
connection pool or UseCase. Do not select another predecessor or regenerate
its financial identity, request fingerprint or payload.

FC submission and PostgreSQL commitment are not one distributed transaction.
When FC commits its PaymentSession but BNPL cannot persist the response, the
existing durable reservation/lease and recovery rules MUST retry only the same
FC identity and payload; no new Attempt or financial operation is authorized.
After a lost acknowledgement of a successful result commit, replay MUST use
the stored Attempt and Contract payment metadata without another FC Create.
Distinguish RPC attempts from unique committed FC PaymentSessions; resending
an identical idempotent RPC is not a second payment. Do not restore or mutate
previously persisted successful evidence based only on a transport error.

Regression evidence in `test/e2e/checkout_commit_fault_test.go`:

- `TestE2E_CheckoutReplacementTransactionFaults` exercises the real generic
  Checkout UseCase, actual authenticated Outlet HTTP and published Point HTTP
  paths, each with a resolved failed predecessor and five separate faults:
  ordinary pre-COMMIT SQL rejection, deferred-constraint COMMIT rejection,
  successful Attempt commit with lost acknowledgement, deferred result COMMIT
  rejection after Fake FC success, and committed result with lost
  acknowledgement. An isolated PostgreSQL AFTER INSERT trigger rejects the
  attempt item write; a deferred constraint trigger rejects the real COMMIT.
  A test-only pgx QueryTracer confirms whether the failed SQL is the item
  INSERT or COMMIT before adapter error mapping. Independent PostgreSQL
  connections assert the persisted state. The lost-ack test Pool decorator
  lets the real transaction commit, independently observes the committed row,
  and returns a synthetic error to the application; it does not simulate actual
  lost network packets. No production fault hook is added.
- Each channel starts with one failed Attempt and ends with six unique Attempt
  identities and six Fake FC PaymentSessions across the five replacement
  commands, with seven CreateCheckoutPayment RPCs in total (one identical
  replay after FC result rollback; the initial link RPC is counted separately
  from the instrumented replacement calls). Neither local rollback nor the
  local lost-ack boundary sends a new payment write before commitment. The
  same command never creates another Attempt on replay. The Contract count,
  existing Credit Owner Claim ID and exposure stay unchanged, no entitlement
  is created, and rejected Attempt transactions do not persist new outbox
  events. Generic recovery uses a fresh physical PostgreSQL pool; the link
  tests rebuild UseCases and HTTP routing and retain only the original Fake
  FC provider receipts. These are isolated recovery tests, not a real FC or
  production-service restart.
- `TestE2E_InitialCheckoutAttemptPreCommitRollback` uses a transient PostgreSQL
  SQLSTATE 40001 rejection in the first Attempt item transaction: no Contract
  or Attempt or FC payment exists afterward, and the original confirmation
  Saga and Credit Owner Claim survive. A new worker and PostgreSQL pool resume
  the same Saga and key to exactly one Contract, Attempt and FC PaymentSession.


### OTP consumption and authoritative payment results

For linked Hosted checkout, an active submitted payment can coexist with a
fresh OTP. A known command may resume it; an unseen key cannot authorize a
replacement. An authoritative success committed before OTP authorization must
block the command without consuming a correct challenge. Pending/unknown
financial evidence similarly cannot authorize a new payment. A duplicate
resolved failure is not a new financial result and does not invalidate an
otherwise eligible replacement. A success after authoritative terminal
failure is contradictory evidence, not an ordinary retry transition.

The linked OTP transaction takes Saga, Contract, PaymentAttempt,
CheckoutSession and OTPChallenge locks in that order. Checkout payment result
processing with Collections coordination takes CustomerProfile, Contract,
Installments, PaymentAttempt and CheckoutSession. Linked continuation MUST
NOT acquire CustomerProfile row locks after those application locks. The
locked session association, immutable profile identity enforced by
`customer_profiles_identity_immutable`, and existing foreign key allow an
ordinary profile read under that transaction. Compare both customer IDs with
CRS preflight; this does not remove identity, phone, generation, eligibility,
financial or ownership checks. Initial unlinked purchase keeps its existing
customer lock. Linked `beginConfirm` also reads the immutable profile without
acquiring the reverse-order lock; it is a replay/continuation, not fresh
admission. Final financial admission retains its authoritative locks.

OTP consumption and confirmation are separate committed local transactions.
If the OTP commits and a result wins before confirmation continues, status
polling is the recovery path; never restore a consumed OTP or initiate an
additional payment to compensate for a lost response. An eligible later
attempt requires a fresh OTP and an unseen client key, whereas replay of a
known key preserves its financial identity. A committed payment cannot be
replaced merely to recover a response. Wrong codes consume the verification
attempt budget; a correct code rejected by an already-visible local blocker
does not. No external financial RPC belongs in the OTP transaction. These
properties do not imply distributed atomicity between BNPL and FC.

`TestE2E_HostedOTPPaymentResultRace` in
`test/e2e/otp_payment_result_race_test.go` exercises real PostgreSQL locking,
actual Hosted HTTP confirmation, Fake FC and production-order Collections
coordination. Before the fix, deterministic gates reproduced two SQLSTATE
40P01 deadlocks: around MarkVerified and after the OTP transaction committed.
The regression covers result-first, OTP-first, simultaneous, unknown command,
after-commit, duplicate failure and reconciliation cases, with independent
row-state assertions and bounded barriers rather than sleeps. Website uses the
normal fixture; POS exercises the same Hosted path with a test-only identical
SQL/typed scan for GPS lookup because the unrelated original repository scalar
scan panics before selection. That workaround is not a production GPS fix or
proof that the complete unmodified POS creation flow passes. Preserve this
separation when evaluating the scope of the regression.


### Verification

Key implementation: `contractuc/checkout_payment_attempt.go`,
`contractuc/retry_point_checkout_confirmation.go`, `checkoutsessionuc/confirm_external.go`,
`checkoutsessionuc/confirm.go`, `checkoutsessionuc/confirm_published_point_checkout.go`,
and `checkoutsessionrp/point_buyer_session.go`. Preserve the existing
PostgreSQL constraints and triggers in `000_schema.sql`. Test with isolated
PostgreSQL and Fake FC, never a working database or live financial operation.
See [technical development and verification rules](../ai/development-rules.md)
and [REST resource architecture](../ai/rest-resource-architecture.md) for
reusable engineering conventions; the Checkout-specific scenarios and evidence
above are the domain contract.
