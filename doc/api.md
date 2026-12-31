# API

## Status

The repository contains implemented BNPL HTTP APIs, operational health probes, hosted and partner checkout, repayment and merchant surfaces.

Customer identity verification is owned by the upstream Identity Service. BNPL
receives an already authenticated customer identity and does not persist or
perform identity verification.

| Category | Status |
| --- | --- |
| Gin engine and middleware | Implemented |
| Trace / request / correlation headers | Implemented |
| `/healthz/live` and `/healthz/ready` | Implemented (when `HEALTH_ENABLED=true`) |
| `/api/v1` checkout decision (with installment offer) | Implemented |
| Response envelopes (`serdser`) | Implemented |
| Initial credit limit | Implemented |
| Authentication / authorization | Implemented as three distinct surfaces: trusted-Gateway headers + permissions, partner terminal API key, and hosted checkout token/OTP |
| OpenAPI / protobuf API definitions | Swagger/OpenAPI generation and external gRPC contracts are part of the project; verify generated artifacts against the current build |

## Implemented

### Server bootstrap

1. Load config (`config.Load`) and validate versions
2. Open normal-role PostgreSQL pool
3. Wire infrastructure, use cases, and scheduled tasks
4. Create Gin engine with trace-ID middleware (always), optional recovery and logger
5. Register routes via `routes.Register`
6. Listen on `{GIN_HOST}:{GIN_PORT}`
7. Graceful shutdown on `SIGINT` / `SIGTERM`

Entry: `cmd/bnpl/command/root.go` → `bootstrap.Boot`.

### Registered routes

| Path | Methods | Handler | Notes |
| --- | --- | --- | --- |
| `/healthz/live` | `GET` | `healthcheckuc.Liveness` | Process alive; no dependency checks |
| `/healthz/ready` | `GET` | `healthcheckuc.Readiness` | Draining state + configured dependency checks |
| `/api/v1/partner/checkout-sessions` | `POST` | `checkoutsessionuc.CreatePartner` | Partner checkout create (all merchants); `customer_phone` + terminal auth; merchant-safe response (no offer/credit) |
| `/api/v1/partner/checkout-sessions/:checkout_session_id` | `GET` | `checkoutsessionuc.GetPartnerStatus` | Merchant-safe checkout status for the owning merchant; returns `verification_deadline_at` when `verify_pending` and `verified_at` when `completed` |
| `/api/v1/partner/checkout-sessions/:checkout_session_id/verify` | `POST` | `checkoutsessionuc.VerifyByMerchant` | Merchant-initiated verification after durable FC success (`verify_pending`); body `{merchant_order_id}`; requires `bnpl:checkoutsessions:create:merchant` (`CheckoutSessionsCreateMerchant`) |
| `/api/v1/partner/checkout-sessions/:checkout_session_id/cancel` | `POST` | `checkoutsessionuc.CancelByMerchant` | Idempotent partner cancellation while no submitted/ambiguous payment exists |
| `/api/v1/partner/return-destinations/:destination_name` | `PUT` | `checkoutsessionuc.UpsertReturnDestination` | Partner-managed return destination; requires `bnpl:checkoutreturndestinations:manage:merchant` |
| `/api/v1/checkout-sessions/:token` | `GET` | `checkoutsessionuc.GetExternal` | Unauthenticated customer read-only projection; `:token` is the public `cs_…` token |
| `/api/v1/checkout-sessions/:token/start` | `POST` | `checkoutsessionuc.StartExternal` | Prepare/reuse offer; returns authoritative `evaluation_generation` (never sends OTP) |
| `/api/v1/checkout-sessions/:token/otp-challenges` | `POST` | `checkoutsessionuc.RequestExternalOTP` | Unified SMS OTP for initial verification or payment continuation |
| `/api/v1/checkout-sessions/:token/selection` | `PUT` | `checkoutsessionuc.SelectSelection` | Customer credit-kind selection; creates Decision/Offer |
| `/api/v1/checkout-sessions/:token/confirm` | `POST` | `checkoutsessionuc.ConfirmExternal` | OTP confirm without JWT tenant/context headers |
| `/api/v1/checkout-sessions/:token/confirmation-status` | `GET` | `checkoutsessionuc.GetExternalConfirmationStatus` | Read-only confirmation poll after inconclusive Confirm; never starts a Saga or calls Financial Core |
| `/api/v1/checkout-sessions/:token/cancel` | `POST` | `checkoutsessionuc.CancelByToken` | Customer cancellation via public token |
| `/api/v1/checkout-sessions/:token/return` | `GET` | `checkoutsessionuc.ReturnExternal` | Browser redirect to the pre-registered merchant return URL |
| `/api/v1/merchant/outlets/{external_outlet_id}/terminal` | `GET` | `merchantterminaluc.Get` | Lists the selected outlet's terminal and credential metadata; empty list is `200` (not `404`); never returns plaintext `api_key`; requires `bnpl:merchantterminals:read:merchant` |
| `/api/v1/merchant/outlets/{external_outlet_id}/terminal` | `POST` | `merchantterminaluc.Provision` | Issues the partner terminal and first API key (plaintext `api_key` shown once — store it immediately); requires `bnpl:merchantterminals:manage:merchant`, `Idempotency-Key`, and JSON with required `channel` (`online` or `pos`) |
| `/api/v1/merchant/outlets/{external_outlet_id}/terminal/credentials/rotate` | `POST` | `merchantterminaluc.Rotate` | Issues a new partner API key (plaintext shown once — store it immediately); requires `bnpl:merchantterminals:manage:merchant` and `Idempotency-Key`; previous key stays valid for the grace period |
| `/api/v1/merchant/outlets/{external_outlet_id}/terminal/credentials/:credential_id/retire` | `POST` | `merchantterminaluc.Retire` | Ends the grace period of a retiring credential at once; requires `bnpl:merchantterminals:manage:merchant` |
| ~~`/api/v1/checkout-decisions`~~ | ~~`POST`~~ | — | **Removed (Phase 5)** — use Partner Checkout Session for online and POS |
| `/api/v1/credit-requests` | `POST` | `customercredituc.AssignInitialLimit` | Submit or resume a durable credit request |
| `/api/v1/credits` | `GET` | `customercredituc.Get` | Current authenticated customer's credit summary |
| ~~`/api/v1/checkout-decisions/:decision_id/contracts`~~ | ~~`POST`~~ | — | **Removed (Phase 5)** — confirm via Partner Checkout Session |
| `/api/v1/contracts/:contract_id/cancel` | `POST` | `contractuc.Cancel` | Cancel eligible contract; authenticated |
| `/api/v1/contracts` | `GET` | `customeraccountuc.ListActiveContracts` | List customer's active contracts |
| `/api/v1/contracts/:contract_id/installments` | `GET` | `customeraccountuc.GetContractInstallments` | Customer contract schedule |
| `/api/v1/installments` | `GET` | `customeraccountuc.ListUnpaidInstallments` | Customer unpaid installments |
| `/api/v1/payments` | `GET` | `customeraccountuc.ListPayments` | Customer payment history: finalized attempts and posted Collection allocations |
| `/api/v1/merchant` | `GET` | `merchantuc.Get` | Authenticated merchant profile |
| `/api/v1/merchant/branches` | `GET` | `merchantuc.ListOutlets` | Merchant branches |
| `/api/v1/merchant/sales` | `GET` | `merchantuc.ListSales` | Merchant sales |
| `/api/v1/contracts/:contract_id/installments/:installment_id/pay` | `POST` | `repaymentbatchuc.PaySingleForCustomer` | Creates/starts the same durable Collection for the globally prioritized installment; `202` with local `collection_id`; requires `Idempotency-Key` |
| `/api/v1/repayment-batches` | `POST` | `repaymentbatchuc.CreateForCustomer` | Creates a batch for one or more eligible installments; requires `Idempotency-Key` and recognized-principal authority under FC V10; unsupported charges fail closed; candidate runtime Start readiness is unresolved |
| `/api/v1/repayment-batches/:batch_id/start` | `POST` | `repaymentbatchuc.StartForCustomer` | Starts a previously prepared customer batch; requires `Idempotency-Key` |
| `/api/v1/repayment-batches/:batch_id` | `GET` | `repaymentbatchuc.GetForCustomer` | Reads the authenticated customer's durable batch state and optional current FC action/disclosures |
| `/api/v1/repayment-batches/:batch_id/retry` | `POST` | `repaymentbatchuc.RetryForCustomer` | Explicit versioned customer consent, stable Idempotency-Key, FC admission and exact replacement |
| `/api/v1/repayment-batches/:batch_id/release` | `POST` | `repaymentbatchuc.ReleaseForCustomer` | Retires an unstarted snapshot only on matching FC release receipt |

Health routes are registered only when `usecases.health.enabled` is true (`HEALTH_ENABLED`).

Unmatched paths receive Gin's default 404 behavior.

### Partner terminal authentication

Everything under `/api/v1/partner` is authenticated by `middleware.PartnerTerminalAuth` (terminal credentials), **not** by the full gateway `AuthContext.Attach` middleware. Customer checkout under `/api/v1/checkout-sessions/:token` is a sibling of the Attach group (no JWT). Partner Create accepts `customer_phone` (not `identity_subject_id`). Phase 5: `OfferPreparationMode` is removed — Decision/Offer are created only after customer credit-kind selection on Hosted Checkout. Direct `POST /api/v1/checkout-decisions` is removed; Partner Checkout Session is required for online and POS. Gateway tenant/context headers are not used on token routes.

| Header | Constant | Meaning |
| --- | --- | --- |
| `X-Terminal-Id` | `header.TerminalID` | Public numeric terminal identifier (decimal string) |
| `X-API-Key` | `header.APIKey` | Secret API key; stored only as an HMAC-SHA256 hash keyed with `MERCHANT_TERMINAL_API_KEY_PEPPER`; never logged |

- A missing, malformed, unknown, or wrong credential returns the same `401` (`error.invalid_terminal_credentials`), so a caller cannot tell which part was rejected.
- On success the merchant principal and its **server-side terminal permission assignments** (persisted at provision time under `merchant_terminal_permissions`) are placed on the request context; per-route `RequireAny` checks keep working unchanged. Partner clients cannot grant permissions via `x-auth-permissions` or the API key.
- **API key show-once:** plaintext `api_key` is returned only from `POST /api/v1/merchant/outlets/{external_outlet_id}/terminal` (Provision), `POST /api/v1/merchant/outlets/{external_outlet_id}/terminal/credentials/rotate`, and an idempotent replay of that same issuance request within the configured replay window. BNPL persists only an irreversible keyed HMAC verifier for authentication; read APIs never expose the secret. Merchants must copy the key into their own secure store (secret manager, vault, env) when it is issued. `GET /api/v1/merchant/outlets/{external_outlet_id}/terminal` returns metadata only (`terminal_id`, status, credential id/version, retiring grace) — never `api_key`. Outside the replay window a lost key requires Rotate (use `grace_period_seconds=0` to retire the previous key immediately).
- A merchant provisions an authorized outlet terminal with `POST /api/v1/merchant/outlets/{external_outlet_id}/terminal` after panel login (gateway `x-auth-subject-id` / `x-auth-tenant-id` / `x-auth-context-id` / `x-auth-permissions` including `bnpl:merchantterminals:manage:merchant`, plus `Idempotency-Key`). Send `{"channel":"online"}` or `{"channel":"pos"}`; there is no default. An exact replay sends the same channel and key. The key is encrypted at rest only for the idempotent replay window (`MERCHANT_TERMINAL_ISSUANCE_DELIVERY_TTL`); responses that carry a key send `Cache-Control: no-store`.
- `GET /api/v1/merchant/outlets/{external_outlet_id}/terminal` returns a list: empty `data: []` when no terminal exists yet, or one entry with credential metadata and no plaintext API key.
- The same gateway auth rotates and retires credentials: `POST /api/v1/merchant/outlets/{external_outlet_id}/terminal/credentials/rotate` (`Idempotency-Key` required, optional `grace_period_seconds`) and `POST /api/v1/merchant/outlets/{external_outlet_id}/terminal/credentials/:credential_id/retire`. Rotation is refused with `409` while an earlier rotation is still inside its grace period; retire ends that grace period early.
- Production infrastructure must forward `X-Terminal-Id` and `X-API-Key` unchanged, prevent direct public access to BNPL, and strip client-supplied `x-auth-*` headers on `/api/v1/partner/`. Partner routes do not require Gateway JWT identity headers. Do not log request headers on that prefix.

Configuration: `usecases.merchant_terminal` (`MERCHANT_TERMINAL_*` variables in `.env.example`). API-key verifiers use a versioned pepper key ring (`api_key_active_pepper_key_id` / `api_key_pepper_keys`): new credentials hash with the active key id; existing credentials keep verifying with the key id embedded in their stored verifier. An old pepper must remain configured while any dependent credential exists; removing it fails authentication closed for those credentials. Pepper key ids must match `[A-Za-z0-9_-]{1,64}` (no `:`). Issuance encryption keys are distinct from API-key peppers. Production requires `merchant_terminal_issuance_scrub` enabled so expired issuance ciphertext is scrubbed into idempotency tombstones.

### Checkout flow

### Partner checkout + token customer lifecycle

All merchant integrations (Digikala, Technolife, Damz, …) share the same boundary:

1. **Merchant Backend** — `POST /api/v1/partner/checkout-sessions` with `X-Terminal-Id` + `X-API-Key` only (no JWT tenant/context). Body includes required `customer_phone` (Iranian mobile; not `verified_phone_number`). BNPL resolves the phone through Customer Reference Service when preparing an Offer (`on_create`), binds the BNPL customer profile, and returns a merchant-safe payload: public token (`cs_<64 hex>`), `checkout_url`, status, expiry. When the branch snapshotted mode is `on_create`, Create also returns the full financing Offer; when `on_start`, Offer is omitted until customer START. Create never sends OTP.
2. **Customer browser** — BNPL checkout UI calls unauthenticated token routes under `/api/v1/checkout-sessions/:token` (`GET`, `POST .../start`, `POST .../otp-challenges`, `.../confirm`, `GET .../confirmation-status`, `.../cancel`, `GET .../return`). No gateway JWT.
3. **Offer timing** — Branch `offer_preparation_mode` (`merchant_outlets`, snapshotted on the session): `on_create` prepares Decision/Offer before a successful create response when policy allows; `on_start` (default) defers preparation to customer `POST .../start`. Customer `GET` projects persisted safe offer state read-only; `start` prepares/reuses the Offer only; `otp` issues SMS OTP for that `evaluation_generation`; `confirm` verifies OTP and enters contract/payment fulfillment.
4. **Confirm timeout / polling** — Submit Confirm normally. On confirmed success, continue. On HTTP timeout or inconclusive result, poll `GET .../confirmation-status` (read-only). `processing` / `payment_processing` → wait using `retry_after_seconds`. `payment_action_required` → resume payment only after a **fresh** OTP via Confirm (this GET never returns payment URLs; a usable session also requires Contract↔PaymentAttempt identity agreement and a non-expired session). Hosted `completed` / `show_success` reflect customer UX only and must not authorize merchant fulfillment. Durable FC success moves the CheckoutSession to `verify_pending`; the merchant backend calls `POST /api/v1/partner/checkout-sessions/:checkout_session_id/verify` with `{merchant_order_id}` (permission `bnpl:checkoutsessions:create:merchant`) within the 30-minute window from policy `checkout_merchant_verification/v1`, then fulfills only when Inquiry shows `completed`. Timeout job `checkout_verification_expiry` (~1m) uses stored `verification_deadline_at` and moves due sessions to `cancellation_pending` without refund or exposure release. `retry_available` → explicit payment retry. `reconfirm_required` → after compensation/generation invalidation the customer must Start (refresh offer) then OTP then Confirm the new generation; first-time `on_start` without a Decision stays `not_started`. `needs_attention` → pending-review message (never invent payment failure). Polling must never create financial operations.
5. **Strictly one-time OTP** — Hosted Checkout OTP is owned by the reusable `otp` use case (`otp_challenges` / `otp_rate_limits`), not CheckoutSession columns. An issued SMS OTP is single-use. Successful verification discards the verifier and does **not** extend the original issuance window (`next_issue_at`, set at Issue to the same deadline as `expires_at`). A consumed OTP never authorizes another public Confirm. While `otp_next_issue_at` (API field) is in the future, `POST .../otp-challenges` may not send a new SMS. After the deadline, the Frontend may request another code via the same `POST .../otp-challenges` (countdown uses `otp_next_issue_at` / `otp_availability`; Backend enforces independently of client clocks). `otp_availability` also reflects durable business blockers (`issuance_blocked`, `locked`) ahead of crypto-usable `awaiting_entry`. Internal Saga workers recover without customer OTP. Start/Confirm/status GET never send SMS.

`ExternalSubjectID` is the Identity Service subject (`x-auth-subject-id`) stored as `customer_profiles.external_subject_id`. Authenticated customer APIs resolve the BNPL profile through that column.

`ExternalCustomerID` is the Customer Reference Service `customer_id` stored as `customer_profiles.external_customer_id` (phone/CRS resolution). It is distinct from both `ExternalSubjectID` and BNPL internal `CustomerID` / `customer_profiles.id`.

Checkout customer payment uses Financial Core v2 RPCs (`package payment.v1`; methods `/payment.v1.CheckoutPaymentService/CreateCheckoutPayment` and `/payment.v1.CheckoutPaymentService/GetPaymentStatus`) without FinancialScope/tenant/context on the request. BNPL purchase and installment-repayment `CreateCheckoutPayment` parties are `payer=customer` (trusted Customer Reference Service `customer_id`) and `payee` copied from `PrepareCollectionObligationResponse.payment_recipient_*` (new obligations typically `platform` with an empty `party_id`; BNPL does not invent a default when those fields are absent). Every create request includes a required nonzero `expires_at`. No customer `financial_delegation` Bearer token is required; service identity remains a separate transport concern. `CreateCheckoutPayment` is idempotent: the same idempotency key returns the same PaymentIntent, PaymentSession, and immutable PaymentURL/`payment_link` (no FC-hosted-to-gateway URL replacement lifecycle). `GetPaymentStatus` returns status/amounts/timestamps only — it does not return PaymentURL and must not be used to refresh a payment link. After an uncertain create (timeout), recover by retrying `CreateCheckoutPayment` with the original idempotency key. PaymentURL is never authoritative evidence of payment success; browser redirects are not payment authority.

Return destinations are pre-registered during merchant onboarding/configuration and selected by symbolic name per checkout; arbitrary return URLs are not accepted. `merchant_state` is an opaque, non-sensitive correlation value echoed on browser return. Browser return is UX only; merchant fulfillment requires Partner Verify / Inquiry `completed`. Partner statuses: `open`, `confirming`, `processing`, `verify_pending`, `completed`, `cancellation_pending`, `canceled`, `expired`, `unavailable`.

Partner integration contract (the **same API and authentication** for Damz, Digikala, and every other merchant): [فارسی](integration/partner-checkout.md) / [English](integration/partner-checkout.en.md).

BNPL-owned frontend integration (customer dashboard, merchant management UI, and Hosted Checkout): [English](frontend/bnpl-frontend.en.md) / [فارسی](frontend/bnpl-frontend.fa.md). The trusted branch `offer_preparation_mode` controls when offers are prepared (`on_create` versus `on_start`); it is not a merchant-type distinction. The Partner Create response may include an `offer` for `on_create`. Hosted `POST .../start` prepares an offer, while the separate `POST .../otp-challenges` issues SMS.

**Create checkout decision** — `POST /api/v1/checkout-decisions` (**removed in Phase 5**)

Use Partner Checkout Session for online and POS. The historical request shape below is retained only as migration context; the route is no longer registered. The request declared the purchase channel explicitly; BNPL never inferred it from missing fields and never accepted merchant/branch identifiers directly from the checkout client.

Physical POS request:

```json
{
  "purchase_context": {
    "type": "pos",
    "pos_gps_id": "6e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c"
  },
  "requested_amount_minor": 150000000,
  "currency": "IRR"
}
```

Online request:

```json
{
  "purchase_context": {
    "type": "online",
    "external_outlet_id": "8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c",
    "merchant_order_id": "ORD-2026-847291"
  },
  "requested_amount_minor": 150000000,
  "currency": "IRR"
}
```

`merchant_order_id` is optional and is only a correlation reference owned by the merchant. `external_outlet_id` identifies the registered BNPL outlet and is used to resolve the virtual selling point and parent merchant. For POS purchases, `external_pos_gps_id` resolves the registered terminal, physical outlet, and merchant.

**`purchase_context` field naming (decision: unchanged).** The customer Decision API keeps `purchase_context.external_outlet_id` (online) and `purchase_context.external_pos_gps_id` (POS). The Partner API's `outlet_id` naming is a Partner/Merchant-panel contract; no document or contract currently requires the customer Decision `purchase_context` to be renamed, and renaming would break existing clients (see the external-ids changelog). Both names refer to the same Merchant-owned outlet identity (`model.ExternalOutletID`).

**New-origination admission.** Before a **new** Decision is persisted (POS, Hosted checkout start / offer preparation / re-evaluation), BNPL asks Merchant Reference `GetOutlet` — outside any database transaction — and requires `new_checkout_allowed` and not order-preparation-only. A denial returns `403` `error.new_checkout_not_allowed`; an unreachable/open-circuit Merchant Reference fails closed with an external-service-unavailable error. Idempotent replay of an existing Decision, repayment, Financial Core payment-result processing, reconciliation, safe cancellation, credential retirement and historical status reads are never gated.

```text
Create Checkout Decision
→ Validate explicit purchase context
→ Resolve POS terminal or online storefront to MerchantOutlet + MerchantProfile
→ Resolve customer checkout policy
→ Evaluate financing
→ Persist Decision + immutable purchase-source allocation
→ If approved or partially approved:
   persist installments and charges in the same transaction
→ Return persisted installment offer + checkout_action
```

- Denied decisions return reason codes and omit `installment_offer` and `checkout_action`; no installment records are created.
- `purchase_context` is included in the response from the persisted source snapshot; later contract creation does not accept merchant/source data again.
- `checkout_action.type=confirm_and_pay` means the client should offer a confirmation/payment interaction and use `payment_amount_minor` as the policy-defined initial payment.
- `checkout_action.type=confirm_purchase` means confirmation creates the contract without an initial payment. The frontend should not branch on checkout policy version.
- `installment_offer.payable_now_amount_minor` is policy-derived. It is the initial payment for policies requiring payment before activation and `0` for direct-activation policies.
- Does **not** reserve or reduce available credit; capacity is re-checked at contract creation/activation.
- Idempotent via `Idempotency-Key`. The purchase channel, source ID, optional merchant order ID, amount, currency, customer, and selected policy are material idempotency inputs.

#### Checkout decision response — initial payment required

```json
{
  "result": "created",
  "decision": {
    "id": "...",
    "checkout_key": "...",
    "outcome": "approved",
    "reason_codes": []
  },
  "purchase_context": {
    "type": "pos",
    "pos_gps_id": "6e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c"
  },
  "checkout_action": {
    "type": "confirm_and_pay",
    "payment_required": true,
    "payment_amount_minor": 75000000
  },
  "requested_amount_minor": 150000000,
  "approved_financed_amount_minor": 100000000,
  "upfront_amount_minor": 50000000,
  "currency": "IRR",
  "available_credit_minor": 0,
  "expires_at": "2026-07-07T12:00:00Z",
  "installment_offer": {
    "installment_count": 4,
    "payable_now_amount_minor": 75000000,
    "total_payable_amount_minor": 150000000,
    "currency": "IRR",
    "expires_at": "2026-07-07T12:00:00Z",
    "installments": [
      {
        "id": "...",
        "installment_order": 1,
        "status": "offered",
        "due_at": "2026-07-07T12:00:00Z",
        "principal_amount_minor": 25000000,
        "upfront_amount_minor": 50000000,
        "base_fee_amount_minor": 0,
        "total_amount_minor": 75000000
      }
    ]
  }
}
```

For a direct-activation checkout, `checkout_action.type` is `confirm_purchase`, `payment_required` is `false`, `payment_amount_minor` and `payable_now_amount_minor` are both `0`, while installments remain visible in the offer.

Idempotent replay returns `result: "already_exists"` with the same Decision, purchase-source snapshot, checkout action, and persisted installments.

### Repayment entry points and removal prerequisites

The direct Decision and Contract creation routes remain registered because the POS purchase context is currently available only through the direct Decision route. Hosted Checkout creates Decisions with the `online` channel. Do not remove either direct purchase route until the physical flow has an equivalent authenticated Checkout Session contract and preserves device ownership validation. Direct Contract cancellation is independent and remains supported.

Repayment Batch is the intended public entry point for new repayments of one or more installments. The current bootstrap deliberately does not configure `FinancialInstructionsResolver`: a valid new batch request fails closed with HTTP `503` before creating a batch or reserving installments. The existing single-installment payment route must remain available until an authoritative Financial Core provisioning contract supplies the required funding shares, recognition references and distribution rules. Do not fabricate those values or bypass the existing guard. See [API consolidation prerequisites](api-consolidation-prerequisites.md).

### Installment payment attempt

`POST /api/v1/contracts/:contract_id/installments/:installment_id/pay`

Headers:

- `Idempotency-Key` (required)

Request body:

```json
{
  "customer_id": "...",
  "channel": "gateway"
}
```

The payment return URL is configured server-side (`external.financial_core.payment_return_url`), not supplied by the client.

Amount and currency are resolved from the persisted installment principal plus **customer-payable** charges — not accepted from the client. The attempt persists an immutable snapshot (`payment_attempt_items`) atomically with the parent `PaymentAttempt`: principal uses `PrincipalAmountMinor` only; fees/penalties are debit charge items; discounts/waivers are credit items. Merchant/platform-paid charges are excluded.

Responses:

- `201` with `"result": "created"` when a new attempt is created and submitted to Financial Core
- `200` with `"result": "already_exists"` on idempotent replay

The response includes local `PaymentAttempt` state (`submitted` after Financial Core session is persisted) and optional `payment_url` / `expires_at` from Financial Core. Requested gateway-session `expires_at` for installment repayment is `PaymentAttempt.CreatedAt + DefaultPaymentSessionTTL` (stable across retries of the same attempt; independent of installment `DueAt`). The persisted `expires_at` on the response is Financial Core’s authoritative session expiry when returned. This is BNPL orchestration state, not Financial Core provider-attempt lifecycle. The same `Idempotency-Key` may run the sync CreateCheckoutPayment path at most three times while the attempt stays `created` (1 initial + 2 retries). After the third unsuccessful invocation the PaymentAttempt is locally `canceled` with `failure_code=session_creation_retry_exhausted` (`financial_outcome_resolved=false`); a fourth call is rejected and a new customer attempt requires a new key. Abandoned `created` attempts past `InstallmentRepaymentPaymentSessionTTL` are locally `expired` by the payment-attempt expiration job without automatic session rediscovery.

See ADR [0016](adr/0016-bnpl-payment-attempt-ownership.md).

### Health probe semantics

| Probe | Fails when | Does not check |
| --- | --- | --- |
| Liveness (`/healthz/live`) | Shutdown exceeded deadline (`cerr.ServiceUnavailable`) | Database, Redis, Kafka |
| Readiness (`/healthz/ready`) | Application is draining; any configured dependency check fails | — |

Dependency checks are configured in `infrastructure.health.checks` (default: `database`, `cache`, `messaging`). See [operations.md](operations.md).

**Success response** (both probes):

```json
{"status":"UP"}
```

**Failure response** uses the standard `serdser` error envelope (`SerErr`). `cerr.ServiceUnavailable` maps to HTTP 503.

### Middleware

From `config.Gin` (order matters):

| Order | Middleware | Env / config | Effect |
| --- | --- | --- | --- |
| 1 | Panic recovery | Always on | Recovers request panics, reports them through the configured error reporter, and returns HTTP 500 without re-panicking |
| 2 | Trace ID | Always on | Propagates `X-Trace-Id`, `X-Request-Id`, `X-Correlation-Id` |
| 3 | Language | Always on | Resolves the REST response locale |
| 4 | HTTPDebugLogger | `GIN_HTTP_DEBUG_LOGGER_ENABLED` | Development-only unredacted HTTP exchange diagnostics (disabled by default) |
| 5 | AccessLogger | `GIN_LOGGER` | Structured access logging; optional allowlisted response projection via `GIN_RESPONSE_LOGGING_ENABLED` |
| 6 | Admission control | Always on | Body size and in-flight limits |
| 7 | Error handler | Always on | Serializes application errors and reports server-side failures |

See [configuration.md](configuration.md) for HTTPDebugLogger security warnings and Production response-logging allowlist rules.

`GIN_TRUSTED_PROXY` is decoded from `gin.trusted_proxies` in YAML and passed to Gin.

### Trace and correlation headers

Middleware: `pkg/adapter/restful/gin/middleware/traceid.go`

| Header | Constant | Behavior |
| --- | --- | --- |
| `X-Trace-Id` | `header.TraceID` | Reused from request or generated (ULID); echoed in response |
| `X-Request-Id` | `header.RequestID` | Reused from request or generated; echoed in response |
| `X-Correlation-Id` | `header.CorrelationID` | Reused from request or generated; echoed in response |

Values are stored in `context.Context` via `pkg/core/trace` and included in `serdser` error/success envelopes when handlers use those helpers.

### Shared response helpers

`pkg/adapter/restful/gin/serdser`:

- `Bind` — request binding; validation errors → standardized JSON error envelope
- `SerErr` — `cerr.Error` → mapped HTTP status and machine-readable code
- `Ser`, `SerOK`, `SerCreated`, … — success envelopes with trace metadata and optional pagination

Pagination query parsing: `pkg/adapter/restful/gin/pagination` (ready for list endpoints).

### Status codes today

| Code | When |
| --- | --- |
| 200 | Health probes succeed; idempotent replays (`already_exists`) |
| 201 | New checkout decision created |
| 404 | Unknown paths (Gin default) |
| 409 | Idempotency conflict |
| 500 | Panic in middleware chain if recovery enabled; unclassified errors from `SerErr` |
| 503 | Health probe failure wrapping `cerr.ServiceUnavailable` |

## Business API Coverage and Future Work

The route list above describes registered public HTTP endpoints. The sections below discuss implemented integration behavior and possible future business endpoints; verify the router before treating a planned endpoint as available.

### Contracts and installments (Contract, RepaymentPlan, Installment)

- Contract creation/activation from confirmed checkout and authoritative FC payment result are implemented use cases; they are not equivalent to a public unauthenticated activation endpoint.
- Contract and installment query APIs exist on the authenticated customer surface. See the router and generated Swagger for exact routes.

### Payments (PaymentAttempt)

- ~~Initiate installment payment~~ — **Implemented** for payable scheduled installments via `/api/v1/contracts/:contract_id/installments/:installment_id/pay`
- Payment gateway webhook/callback — Financial Core responsibility; BNPL consumes payment-result events via Kafka + integration inbox
- Payment-result processing: inbound **succeeded** → BNPL emits `bnpl.payment_application_result.v1` (`applied` / `already_applied` / `reconciliation_required`); inbound **failed/canceled** → local terminal state only, no outbound application event
- Kafka adapter validates minimum trusted envelope (`source_service`, `event_id`, `event_type`, `event_version`); compatibility defaults are isolated in `envelope_compatibility.go`; business fields validated after inbox acquisition
- Unknown Financial Core payment statuses preserve raw normalized value in fingerprint and durable inbox failure (after acquisition)
- Missing local contract/installment on succeeded payment → `reconciliation_required` with `contract_not_found` / `installment_not_found`
- Process results: `event_already_processed` (exact inbox replay) is distinct from payment-application `already_applied`; `terminal_result_unmatched` when failed/canceled events have no matching local attempt

### Merchant (MerchantProfile, MerchantOutlet)

- Merchant onboarding and configuration
- Physical/online selling-point management and POS/online-store source mappings

### Admin and audit (Audit, CollectionsCase, LegalCase)

- Search customers, contracts, installments
- Manual operational actions with audit trail
- Collections case management

## Request / Response Flow

```
HTTP request
  → TraceID middleware (context + response headers)
  → Gin middleware (logger, recovery)
  → route handler
  → serdser.Bind (validation)
  → use case method
  → repository port
  → PostgreSQL adapter
  → serdser.Ser* or serdser.SerErr
```

Handlers depend on use cases, not `pgx` or raw SQL.

## Release Validation

- Verify all authenticated `/api/v1` requests arrive through the trusted Gateway, with client-controlled `X-Auth-*` headers stripped and replaced only after JWT validation. BNPL itself does not decode JWTs.
- Verify the authenticated, partner terminal, and token/OTP routes are isolated as registered in `pkg/adapter/restful/gin/routes/register.go`.
- Re-generate and review Swagger/OpenAPI documentation from the current route and DTO implementations.
- Run `make test-all` and the separately defined `make test-e2e` on disposable infrastructure.

## Related documentation

- [architecture.md](architecture.md) — HTTP request flow
- [operations.md](operations.md) — health probes and graceful shutdown
- [security.md](security.md) — implemented authentication surfaces and the required trusted-Gateway deployment boundary
- [collections/apis.http](collections/apis.http) — HTTP client examples

### Credit allocation administration

See [Credit allocation and requests](credit-allocation.md) for all admin routes, permissions, CSV format, strategy resolution and request lifecycle.
