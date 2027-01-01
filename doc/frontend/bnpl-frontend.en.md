# BNPL Frontend ↔ Backend Integration Guide (English)

> **Audience:** BNPL customer app, merchant administration UI, and BNPL-owned Hosted Checkout UI developers and QA.  
> **Language:** English · [فارسی](bnpl-frontend.fa.md)  
> **Wire contract update:** 2026-12-07 — Phase 5 Partner Checkout Session for **online and POS**; Hosted customer `PUT .../selection` + phone OTP; direct `POST /checkout-decisions` removed. Dual credit products and repayment batches unchanged. External-ID delta: [changelog](bnpl-frontend-external-ids-changelog.en.md).  
> **API prefix:** `/api/v1`, without a service-name prefix. The origin and frontend route for Hosted Checkout are deployment configuration, **not** hard-coded by this document.  
> **Related merchant-server documentation:** [Partner integration (EN)](../integration/partner-checkout.en.md) / [فارسی](../integration/partner-checkout.md).  
> **Architecture:** [Checkout Phase 5](../architecture/checkout-architecture.md). Phase 6 Payment Link is a separate authenticated checkout flow (section 10); shared-environment acceptance remains open.

This guide specifies **what the current Go backend actually exposes**. It distinguishes APIs for three trust surfaces. Not every backend feature is available through a browser API, and a redirect or optimistic UI state is never proof of a financial operation.

## 1. Identify your frontend surface first

| Surface | Who uses it | Authentication | Allowed APIs |
| --- | --- | --- | --- |
| **Customer dashboard** | Signed-in customer | Identity-provider login → trusted Envoy gateway; gateway validates identity and injects authorization context | Credit, contract, installment, payment read/write endpoints (no direct checkout-decision create) |
| **Merchant management UI** | Signed-in merchant staff | The **same trusted-gateway authentication boundary**, with merchant subject and merchant permissions | Merchant profile, branches, sales, terminal provisioning/rotation/retirement |
| **BNPL Hosted Checkout UI** | Customer redirected from a merchant checkout (online or POS Partner Session) | Unguessable public `cs_…` token; SMS OTP for confirmation; **no gateway JWT auth context** | Only `/api/v1/checkout-sessions/{checkout_session_token}` and its hosted child routes |
| **Merchant server integration (not browser UI)** | Partner backend (Damz, Digikala, etc.) | `X-Terminal-Id` + `X-API-Key`, kept on merchant backend | `/api/v1/partner/**`; covered by the separate Partner guide |

**Never mix the surfaces.** In particular, do not put merchant terminal API keys in a browser, do not manufacture `X-Auth-*` headers in a client, and do not require an authenticated dashboard session to open a public Hosted Checkout URL.

The backend does **not** offer a frontend login/logout/token-refresh endpoint. Authentication and access-token lifecycle belong to the Identity Service and gateway.

## 1A. Dual credit products (non-fungible)

BNPL now maintains **two independent credit products**. Their balances, eligibility, exposure, and checkout decisions **must never be combined or substituted**.

| Credit kind | Meaning | Repayment plan label | Typical schedule |
| --- | --- | --- | --- |
| `pay_in_installments` | Installment credit account | Exact plan code and version | Read terms of the returned plan; examples are not exhaustive |
| `pay_next_month` | Monthly / deferred credit account | **None** — no `pay_in_N` label | Single installment due at **00:00 Asia/Tehran on day 1 of the next Jalali month** after contract activation (Checkout Policy **v3**) |

**`credit_kind` ≠ `financing_plan`.** A CreditKind selects the independent account; the API projects the server-selected FinancingPlan code, version, installment count and initial-payment requirement. Monthly is a single payment and can have its own exact plan summary.

**Active financing rule (launch):** full-financing-only. If available credit for the selected product cannot cover the whole purchase, the decision/offer is **denied**. Catalogued upfront-difference and excess-financing rules exist but are **inactive** — do not build UI for partial upfront top-up as a production path.

**Exposure:** Governed capacity is `limit_amount_minor`. Committed financed principal on the product's `CreditAccount` is **not** returned as a separate wire field; derive **outstanding** as `limit_amount_minor − available_amount_minor` when both are present on an `active` row. **Remaining** capacity on the wire is `available_amount_minor` (limit minus committed exposure, before the purchase gate). Checkout decisions, offers, and `payment_pending` contracts do **not** reduce `available_amount_minor`. Credit is consumed only when a contract becomes `active`.

**Spendability (Phase 2):** `purchase_allowed` and `spendable_amount_minor` state whether the customer may start a **new** purchase with this product now. When `purchase_allowed` is `false`, set `spendable_amount_minor` to `0` even if `limit_amount_minor` / `available_amount_minor` are still present (for example organizational membership `suspended`). **Repayment** of existing installments remains allowed unless a separate collections block applies.

**Internal-only:** `CreditScope` (`personal` / `organizational`) and business-partner membership status must **not** appear in customer UI or public JSON. Scope effects surface only through `purchase_allowed`, `spendable_amount_minor`, and generic `credit_usage` reasons.

**New-credit restrictions (server-authoritative via `credit_usage`):** due/overdue unpaid obligations can restrict **every** product; unpaid previous monthly cycle can restrict `pay_next_month` specifically (`previous_month_unpaid`); scope/membership blocks use `credit_usage_restricted` without exposing scope.

**Due date note:** Policy v3 comments historically said "end of day 1"; the implemented due instant is **start of day 1 (00:00 Asia/Tehran)** of the following Jalali month. Document and display that server `due_at`.


## 2. Deployment and HTTP-client setup

Configure, per environment:

- `BNPL_API_ORIGIN` — gateway origin such as `https://api.example.test`.
- `IDENTITY_ORIGIN` / authentication-client settings — issued by the Identity team.
- `HOSTED_CHECKOUT_ORIGIN` and hosted-app route — supplied by the deployment team. Merchant backends provide an opaque `checkout_url`; the frontend should not reconstruct it.
- `APP_LOCALE` — optional initial UI locale; backend supports `en-US` and `fa-IR` via `Accept-Language`.
- No frontend environment variable may contain `X-API-Key`, FC credentials, or database secrets.

Use HTTPS; apply the gateway's CORS origin allowlist. CORS is a browser boundary, **not** the application's authentication mechanism. The backend Gin HTTP service is not intended to be reached directly by untrusted clients.

### Dashboard client headers

A normal authenticated request goes to the gateway with the identity token in the mechanism agreed with the Identity/gateway team, commonly:

~~~http
GET /api/v1/credits HTTP/1.1
Host: api.example.test
Authorization: Bearer <identity-access-token>
Accept: application/json
Accept-Language: en-US
X-Request-Id: <optional-uuid>
X-Correlation-Id: <optional-correlation-id>
~~~

**Do not send these from frontend code:** `X-Auth-Subject-Id`, `X-Auth-Tenant-Id`, `X-Auth-Context-Id`, `X-Auth-Permissions`. Envoy must strip untrusted copies and inject verified values. Gin's `AuthContext.Attach` then reads these exact four headers. A failed gateway login is different from a `403` caused by insufficient permissions.

`X-Trace-Id`, `X-Request-Id` and `X-Correlation-Id` are for observability only; keep the IDs from responses when filing support tickets. Do not place tokens in URLs or log headers containing secrets.

### Hosted client headers

Hosted token APIs use only their path token (and OTP where applicable):

~~~http
GET /api/v1/checkout-sessions/cs_<64-hex-chars>
Accept: application/json
Accept-Language: fa-IR
~~~

They do **not** require a Bearer token, merchant terminal key, or `X-Auth-*` headers. Hosted responses use `Cache-Control: no-store` and `Referrer-Policy: no-referrer`. The Hosted UI must similarly avoid leaking its token to analytics URLs, referrers, third-party scripts, logs, and persistent local storage.

## 3. Response envelopes and typed HTTP handling

### Success — standard non-list response

~~~json
{
  "data": { "status": "active" },
  "meta": {
    "status": "success",
    "code": "CUSTOMER_CREDIT_RETRIEVED",
    "message": "Customer credit summary returned.",
    "http_status_code": 200,
    "timestamp": "2026-11-04T12:00:00Z",
    "trace_id": "a1b2c3d4-e5f6-4890-abcd-ef1234567890",
    "request_id": "b2c3d4e5-f6a7-4901-bcde-f12345678901"
  }
}
~~~

The example illustrates envelope shape, not a promise that every operation returns the shown `meta.code` or `data`. Read the **actual HTTP status**, `data` and stable `meta.code`. `meta.message` is localized, and its text must never drive business logic. Optional `meta.correlation_id` and `meta.pagination` appear when applicable. Successful list endpoints are also `{data, meta}` responses; the `data` shape varies by endpoint.

### Error — **not** wrapped in `data` / `meta`

~~~json
{
  "code": "VALIDATION_FAILED",
  "message": "Request validation failed.",
  "trace_id": "a1b2c3d4-e5f6-4890-abcd-ef1234567890",
  "details": {
    "fields": ["Idempotency-Key"],
    "violations": [
      {
        "code": "REQUIRED",
        "message": "Required header is missing.",
        "fields": ["Idempotency-Key"]
      }
    ],
    "retry_after_seconds": 30
  }
}
~~~

`details`, `violations` and `retry_after_seconds` are optional. Relevant HTTP statuses include `400` (invalid argument), `401` (authentication), `403` (permission), `404` (not found/not owned), `409` (business/idempotency conflict), `422` (validation/decision rejected/expired), `429` (rate limit), `502` (payment provider), `503` (unavailable), and `500`. The exact code depends on the failed operation; never assume every conflict is retryable.

### API client implementation rules

1. Preserve the **HTTP status** and parse the appropriate success/error envelope.
2. Prefer `meta.code` / `error.code` / field violation codes over localized English/Persian messages.
3. For unsafe POST actions, create one stable `Idempotency-Key` per user intention and **reuse it after network timeout**. Generate a new key only for a genuinely new intention.
4. Avoid automatic blanket retries for financial POSTs. After an ambiguous result, re-fetch a safe authoritative read endpoint.
5. Use `AbortController` (or equivalent) for obsolete UI requests; canceling a browser fetch **does not reverse** a backend transaction.
6. Treat all amounts as exact integer **minor units**; do not use floating-point arithmetic for installments or convert IRR to toman silently. JavaScript `Number` can lose precision for large integers; agree on bigint/string serialization if the app supports very large values.
7. Parse `RFC3339` timestamps as instants and display them in the selected locale/timezone. Do not recalculate contract schedule or due dates locally.

## 4. Authenticated customer API map

Every route below uses the gateway identity context and the listed backend permission. Frontend code supplies authentication to the **gateway**, never the trusted `X-Auth-*` values.

| Method | Path | Permission | Status |
| --- | --- | --- | --- |
| `GET` | `/api/v1/credits` | `bnpl:creditlimits:read:self` | `200` |
| `POST` | `/api/v1/credit-requests` | `bnpl:creditlimits:create:self` | `201` new grant; `202` new pending request; `200` replay/rejection |
| `POST` | `/api/v1/contracts/{contract_id}/cancel` | `bnpl:contracts:cancel:self` | `202` started; `200` replay |
| `GET` | `/api/v1/contracts` | `bnpl:contracts:read:self` | `200` |
| `GET` | `/api/v1/contracts/{contract_id}/installments` | `bnpl:installments:read:self` | `200` |
| `GET` | `/api/v1/installments` | `bnpl:installments:read:self` | `200` |
| `POST` | `/api/v1/contracts/{contract_id}/installments/{installment_id}/pay` | `bnpl:payments:start:self` | `202` (new/replay) |
| `POST` | `/api/v1/repayment-batches` | `bnpl:payments:start:self` | `202` |
| `POST` | `/api/v1/repayment-batches/{batch_id}/start` | `bnpl:payments:start:self` | `202` |
| `GET` | `/api/v1/repayment-batches/{batch_id}` | `bnpl:payments:read:self` | `200` |
| `POST` | `/api/v1/repayment-batches/{batch_id}/retry` | `bnpl:payments:start:self` | `202` |
| `POST` | `/api/v1/repayment-batches/{batch_id}/release` | `bnpl:payments:start:self` | `200` |
| `GET` | `/api/v1/payments` | `bnpl:payments:read:self` | `200` |

No customer ID or tenant ID is accepted from the browser for these operations. The authenticated subject is resolved by the backend. Showing or hiding UI buttons based on client permissions is UX only; the API enforces access.

## 5. Customer credit and first-time onboarding

### 5.1 Read all products (default)

`GET /api/v1/credits` with **no** `credit_kind` query returns **both** supported products in one envelope.

~~~json
{
  "data": {
    "status": "assigned",
    "credits": [
      {
        "credit_kind": "pay_in_installments",
        "status": "active",
        "credit_usage": { "status": "allowed" },
        "limit_amount_minor": 2000000000,
        "available_amount_minor": 500000000,
        "spendable_amount_minor": 500000000,
        "purchase_allowed": true,
        "currency": "IRR",
        "expires_at": "2027-11-19T10:41:34Z",
        "credit_request": { "id": "00000000-0000-4000-8000-000000000001", "status": "approved", "requested_at": "2026-11-19T12:00:00Z" }
      },
      {
        "credit_kind": "pay_next_month",
        "status": "active",
        "credit_usage": { "status": "restricted", "reason": "previous_month_unpaid" },
        "limit_amount_minor": 30000000,
        "available_amount_minor": 0,
        "spendable_amount_minor": 0,
        "purchase_allowed": false,
        "currency": "IRR",
        "expires_at": "2027-11-19T10:41:34Z",
        "credit_request": { "id": "00000000-0000-4000-8000-000000000002", "status": "approved", "requested_at": "2026-11-19T12:00:00Z" }
      }
    ]
  },
  "meta": { "code": "CUSTOMER_CREDIT_RETRIEVED", "http_status_code": 200 }
}
~~~

**Top-level `data.status` (aggregate):**

| Value | Meaning |
| --- | --- |
| `not_assigned` | Neither product has an active usable assignment |
| `partially_assigned` | Exactly one product is usable/assigned in a meaningful way (or mixed expired/active) |
| `assigned` | Both products are actively assigned |

**Per-product `credits[].status`:** `active` | `not_assigned` | `expired`.

**Per-product `credit_request.status`:** `pending` | `processing` | `approved` | `rejected` | `canceled`. The field is absent before submission; it is independent of the account status.

**Per-product wire fields (`credits[]` and legacy flat shape when `active`):**

| Field | Meaning |
| --- | --- |
| `credit_kind` | `pay_in_installments` \| `pay_next_month` |
| `status` | `active` \| `not_assigned` \| `expired` |
| `limit_amount_minor` | Governed total capacity |
| `outstanding_amount_minor` | Committed financed exposure |
| `remaining_amount_minor` | Limit minus outstanding (still shown while purchases are blocked) |
| `available_amount_minor` | Legacy usable remaining; prefer `remaining_amount_minor` + `spendable_amount_minor` |
| `spendable_amount_minor` | Amount spendable **now**; `0` whenever `purchase_allowed` is `false` |
| `purchase_allowed` | Whether new purchases may start for this product |
| `credit_usage` | `allowed` \| `restricted` \| `unavailable` plus optional public `reason` |

**`credit_usage.status`:** When `restricted`, optional public `reason` values include `previous_month_unpaid`, `collections_default`, `collections_due`, and `credit_usage_restricted` (membership/scope blocks — never show internal scope). Treat `purchase_allowed` / `spendable_amount_minor` as authoritative for buy CTAs; do not infer spendability from `limit_amount_minor` alone.

**Suspension (organizational membership):** Server may return `status=active` with limit and remaining fields populated while `purchase_allowed=false`, `spendable_amount_minor=0`, and `credit_usage.status=restricted` with `reason=credit_usage_restricted`. Show limit/remaining for transparency; disable new purchase. Installment repayment flows stay enabled.

**After organizational membership termination:** Products that no longer have active organizational credit may move to `status=not_assigned` (aggregate `not_assigned` or `partially_assigned`). Do not show expired organizational limits as usable personal credit.

**Field presence:**

- `active`: includes `limit_amount_minor`, `outstanding_amount_minor`, `remaining_amount_minor`, `available_amount_minor`, `spendable_amount_minor`, `purchase_allowed`, `currency`, optional `expires_at`.
- `not_assigned`: **omit** monetary fields — never invent zeros.
- `expired`: may include `expires_at` only; invite reassessment.

Always render **two product cards**. Never sum `available_amount_minor` or `spendable_amount_minor` across kinds.

When aggregate `status=not_assigned`, inspect `credit_request` first. `CREDIT_REQUEST_RECEIVED` is a successful pending request, not a denial. `CREDIT_REQUEST_REJECTED` carries a terminal rejection; `CREDIT_REQUEST_IDENTITY_MISMATCH` requires a new submission. Display localized `meta.message`.

#### Example: only installment product assigned

~~~json
{
  "status": "partially_assigned",
  "credits": [
    {
      "credit_kind": "pay_in_installments",
      "status": "active",
      "credit_usage": { "status": "allowed" },
      "limit_amount_minor": 90000000,
      "available_amount_minor": 90000000,
      "currency": "IRR",
      "credit_request": { "id": "00000000-0000-4000-8000-000000000003", "status": "approved", "requested_at": "2026-11-19T12:00:00Z" }
    },
    {
      "credit_kind": "pay_next_month",
      "status": "not_assigned",
      "credit_usage": { "status": "unavailable" },
      "credit_request": { "id": "00000000-0000-4000-8000-000000000004", "status": "pending", "requested_at": "2026-11-19T12:00:00Z" }
    }
  ]
}
~~~

#### Example: neither assigned

~~~json
{
  "status": "not_assigned",
  "credits": [
    {
      "credit_kind": "pay_in_installments",
      "status": "not_assigned",
      "credit_usage": { "status": "unavailable" },
      "credit_request": { "id": "00000000-0000-4000-8000-000000000005", "status": "pending", "requested_at": "2026-11-19T12:00:00Z" }
    },
    {
      "credit_kind": "pay_next_month",
      "status": "not_assigned",
      "credit_usage": { "status": "unavailable" },
      "credit_request": { "id": "00000000-0000-4000-8000-000000000006", "status": "pending", "requested_at": "2026-11-19T12:00:00Z" }
    }
  ]
}
~~~

### 5.2 Legacy single-product query

`GET /api/v1/credits?credit_kind=pay_in_installments`
`GET /api/v1/credits?credit_kind=pay_next_month`

Returns the **legacy flat** summary (`status`, `credit_usage`, optional amounts) — **not** the `{status, credits[]}` envelope. For `pay_next_month`, `credit_kind` is present on the wire; for installment legacy responses it may be omitted. Do not mix parsers for the two shapes.

Invalid `credit_kind` → validation error.

### 5.3 Initiate credit

~~~http
POST /api/v1/credit-requests
Authorization: Bearer <access-token>
~~~

No request body. Send only the customer's Bearer JWT. BNPL uses the verified Subject from the gateway and requires current verified identity evidence from Customer Reference for an `ACTIVE` Customer. The browser does not send a mobile number or any trusted gateway header, and the JWT does not need a mobile claim.

**Without `credit_kind`:** submits requests for both independent products. Only eligible, verified customers receive a grant. The default is disabled for both kinds. Example of an eligible customer:

~~~json
{
  "data": {
    "status": "assigned",
    "credits": [
      {
        "credit_kind": "pay_in_installments",
        "result": "created",
        "credit_limit_decision": { "outcome": "limit_set", "reason_codes": [] },
        "credit_limit": {
          "amount_minor": 90000000,
          "currency": "IRR",
          "status": "active",
          "effective_from": "2026-11-19T12:00:00Z",
          "expires_at": "2027-11-19T12:00:00Z"
        }
      },
      {
        "credit_kind": "pay_next_month",
        "result": "created",
        "credit_limit_decision": { "outcome": "limit_set", "reason_codes": [] },
        "credit_limit": {
          "amount_minor": 30000000,
          "currency": "IRR",
          "status": "active",
          "effective_from": "2026-11-19T12:00:00Z",
          "expires_at": "2027-11-19T12:00:00Z"
        }
      }
    ]
  }
}
~~~

Per-item `result`: `created` | `already_assigned` | `pending` | `denied`. A pending result has `credit_request`, not a fabricated `credit_limit_decision` or `credit_limit`. HTTP `201` if any product was newly granted, otherwise `202` for a newly pending request, otherwise `200`. Inspect each product, not only HTTP status. A second account of the same legal person may receive a redacted pending result without the first account's request ID.

**With `?credit_kind=…`:** legacy single-product response (`result`, `credit_limit_decision`, optional `credit_limit`) without the aggregate `credits[]` wrapper. `201` for a new grant, `202` for a new pending request, `200` for replay or rejection.

Checkout Policy resolves an ordered FinancingPlan list server-side. Frontend must not hard-code plan length — read returned `financing_plan` / schedule fields where exposed (never infer plan identity from the count).

## 6. Purchase checkout: Partner Session + Hosted (online and POS)

**Phase 5 removed** authenticated customer `POST /api/v1/checkout-decisions` and
`POST /api/v1/checkout-decisions/{id}/contracts`. Physical POS and online both
use **Partner Checkout Session** (merchant backend) + **BNPL Hosted Checkout**
(customer token UI). Do not call the deleted decision/contract create routes.

High-level path:

1. Merchant backend creates a session (`POST /api/v1/partner/checkout-sessions`)
   with terminal auth. Channel comes from the terminal (`online`|`pos`); BNPL resolves the POS device mapping from the authenticated outlet server-side.
2. Optional Partner `PUT .../credit-kind` stores a **preferred** kind only
   (Hosted UI default). It does not build an Offer.
3. Customer opens Hosted Checkout with the public `cs_…` token (section 10):
   GET options → `PUT .../selection` → OTP → Confirm.
4. Merchant backend polls Partner Inquiry and calls `POST .../verify`.

Full Partner contract: [partner-checkout.en.md](../integration/partner-checkout.en.md).
Hosted wire details: section 10 below.

Payment Link uses the same financing engine without Partner terminal credentials. See section 10 for its JWT customer routes.

### Historical note (removed wire)

`POST /api/v1/checkout-decisions` and
`POST /api/v1/checkout-decisions/{decision_id}/contracts` no longer exist.
Migrate purchase UX to Partner Session + Hosted (section 10). Payment redirects
still come from Hosted Confirm (`payment_required` + `redirect_url`); browser
return is never activation — FC is authoritative.

## 7. Customer dashboard, installments, and repayment

### Dashboard reads

- `GET /api/v1/contracts` returns **active/canceling** contracts. Each item includes `credit_kind` and optional frozen `financing_plan`, plus `id`, merchant profile/branch IDs, `requested_amount_minor`, `currency`, `installment_count`, `status`, `created_at`.
- `GET /api/v1/contracts/{contract_id}/installments` returns a **single object** including `credit_kind`, optional frozen `financing_plan`, `installment_count`, `installments[]`, and nullable `next_payable_installment`. Monthly contracts have one installment.
- `GET /api/v1/installments` returns **an object**: `data.installments[]` and `data.repayment` (customer-wide). Repayment summary includes `due_installments[]`, `due_count`, `unpaid_count`, nullable `next_payable` (display representative), `next_payable_installments[]` (all earliest business-day outstanding candidates and their observed blockers), and `has_pending_payment`. Items expose server amounts such as `customer_payable_amount_minor` (nullable when unknown), `principal_amount_minor`, `late_fee_amount_minor`, `grace_period_days`, `payment_block_reason`, and `has_pending_payment`.
- `GET /api/v1/payments` returns finalized legacy attempts and committed Collection installment allocations, sorted together by `created_at` and `id`. The `record_type` distinguishes `payment_attempt` from `collection_settlement`. Collection rows expose the local BNPL `collection_id` and `receipt_id` (the local settlement record), amount, currency, and completion timestamp; they appear only after authoritative FC accounting has been applied. No FC technical identifiers are exposed. Pending claims set `has_pending_payment` on installments and in the repayment summary.

A `200` with empty list is normal. Respect `has_pending_payment` and `payment_block_reason`. Never recompute overdue penalties or next-payable selection in the client.

### Start a single installment repayment

~~~http
POST /api/v1/contracts/{contract_id}/installments/{installment_id}/pay
Authorization: Bearer <access-token>
Idempotency-Key: repay-contract-123-installment-2-attempt-1
Content-Type: application/json
~~~

~~~json
{"payment_channel":"gateway"}
~~~

`payment_channel` must be one of `gateway`, `bank_transfer` or `wallet`; availability is subject to backend policy. The backend enforces the earliest outstanding business day across the customer’s entire debt. Any independently payable installment on that day can be selected.

`202` for both new and exact replay, with `data.collection_id`, `installment_id`, `amount_minor`, `currency`, BNPL `status`, `payment_channel` and optional `redirect_url`. The old payment-attempt projection is removed. Poll `GET /api/v1/repayment-batches/{collection_id}`; only `posted` means settled.

### Repayment batches (one or more installments)

**Availability:** BNPL has the approved FC V10 recognized-principal resolver for both repayment entrypoints. Unsupported charges fail closed. The candidate FC runtime still rejects new Start calls until readiness/accounting authority is available; no legacy fallback. Batch accepts one or several eligible installments, subject to the same chronological rule. Selection is validated server-side:

1. All outstanding installments strictly earlier than the latest selected business day must be paid or selected across all products, merchants, contracts and accounts.
2. Any subset on the latest selected business day is allowed; timestamp and UUID do not create priority.
3. Future installments can be included. Unresolved earlier debt still blocks later dates.

#### Create

~~~http
POST /api/v1/repayment-batches
Authorization: Bearer <access-token>
Idempotency-Key: repay-batch-2026-11-20-1
Content-Type: application/json

{"installment_ids":["0a1b2c3d-4e5f-6789-abcd-ef0123456789"]}
~~~

- `installment_ids`: required, 1..100 UUIDs.
- `Idempotency-Key`: required, max 256.
- Success **`202`** with `data`: `{ "id", "status", "total_amount_minor", "currency" }`.
- Create does **not** mean installments are settled. Provider/FC identifiers are never exposed.

#### Start

~~~http
POST /api/v1/repayment-batches/{batch_id}/start
Authorization: Bearer <access-token>
Idempotency-Key: repay-batch-2026-11-20-1-start
~~~

Empty body. Success **`202`** with `{ "id", "status", "redirect_url?" }`. Navigate if `redirect_url` is present. Provider code and return URLs are **server-configured**, never taken from the browser.

**Wire mismatch to respect:** Create/Get `status` uses **BNPL** batch vocabulary (`created`, `prepared`, `starting`, `requires_action`, `reconciling`, `accounting_pending`, `posted`, `failed`, `expired`, `released`, `manual_review`). Start `status` echoes the **Financial Core collection** vocabulary (for example `requires_customer_action`, `succeeded`, `failed`, `expired`) — do not assume the same enum as Create/Get.

#### Get / poll

~~~http
GET /api/v1/repayment-batches/{batch_id}
Authorization: Bearer <access-token>
~~~

Returns `{ "id", "status", "total_amount_minor", "currency" }` with the **BNPL** status set above. Background reconciliation refreshes this projection. Treat **`posted`** as the durable settled BNPL projection for UX completion.

**Never** treat HTTP `202`, a redirect, Start's FC `succeeded`, or BNPL `requires_action` alone as installment settlement until Get reports `posted` (or you re-read authoritative installment state). On BNPL `manual_review` / `failed` / `expired`, show support/recovery UX. A missing `redirect_url` is intentional when the current payment action is no longer valid; discard cached URLs and re-read the same Collection. Do not create a new repayment solely because a timeout or notification delayed the result. Pending claims remain visible until authoritative settlement or release.

### Cancel a contract (separate from checkout cancellation)

~~~http
POST /api/v1/contracts/{contract_id}/cancel
Authorization: Bearer <access-token>
Idempotency-Key: cancel-contract-123-v1
Content-Type: application/json

{"reason":"customer_requested"}
~~~

`202`: cancellation started (`canceling`); `200`: exact replay. Do **not** display final "canceled" while still `canceling`.

### Repayment SMS short links

SMS reminders point at `https://<SHORT_LINK_PUBLIC_HOST>/s/<CODE>`, which BNPL answers with a `302` to a **static** page (no code, installment id, or customer id in the URL). See the dedicated contract: [Repayment SMS short link → installments page](repayment-short-link-redirect.en.md).

## 8. Query pagination

| Route | Mode | Parameters and order |
| --- | --- | --- |
| `GET /contracts` | Keyset | `limit` (default 20, max 100), `after_id` + `after_created_at`; descending created time |
| `GET /payments` | Keyset | Same pair; descending created time |
| `GET /installments` | Keyset | `limit`, `after_id` + `after_due_at`; ascending due time |
| `GET /merchant/outlets` | `pagination=keyset` default or `pagination=page` | Keyset: `limit` + `after_id` + `after_created_at`; page: `page` + `limit` |
| `GET /merchant/sales` | Same as branches | Same options |

For keyset lists inspect `meta.pagination.keyset.next_after_id` and `next_after_created_at` or `next_after_due_at`. Continue only when `meta.pagination.has_next=true`. Do not assume `meta.pagination` is embedded inside `data`; do not synthesize timestamps from the last row. For page mode use `meta.pagination.page` and its `current_page`, `total_pages`, `total_items` and `page_size`.

## 9. Merchant management frontend

### New merchant: discover, apply and check status

Start with Merchant-owned base registration. In BNPL, these requests use a
Gateway-authenticated actor, permission and a resolved Merchant Workspace;
never send workspace or actor headers from the browser as assertions of access.

1. Load `GET /api/v1/merchant/financing-eligibilities` and
   `GET /api/v1/merchant/purchase-channel-eligibilities` even if there is no BNPL
   MerchantProfile. Show the real published version and supported credit kind.
   `selectable_for_initial_participation` is separate from `rule.requestable`
   (financing) or `requestable` (channel) for the existing merchant's additional eligibility, exact-version approval and
   enabled sales readiness. Selected-outlet actors with read permission get
   general catalog only; merchant-level eligibility, approval and readiness
   are not disclosed. Do not infer one flag from another or submit custom finance terms.
2. Submit `POST /api/v1/merchant/participation-requests` with the selected plan codes,
   channels and any requested external outlets. An empty outlet list is allowed
   for the initial application. Current permission and merchant-wide scope
   remain required; a selectable plan is not permission to submit. Settlement
   readiness must be authoritatively confirmed for the target integration.
3. Refresh `GET /api/v1/merchant/participation/status` for the local aggregate.
   The aggregate and history need `ALL_OUTLETS` and the Participation read
   permission. No application or profile is a normal successful response; use
   `GET /api/v1/merchant/participation-requests` for history. Treat a suggested next
   business step separately from the actor's permission. Do not infer a passed
   settlement gate from unknown or display “ready to sell” solely from a local
   status. Activation requires a valid selling Outlet and governing agreement
   in addition to approval and other existing checks.

   `readiness.commercial_terms_ready` reflects valid persisted merchant terms,
   not a pending or rejected proposal. When false, `local_ready` remains false
   and the API returns `MERCHANT_COMMERCIAL_TERMS_REQUIRED` (“Merchant commercial
   terms have not been approved”). Settlement remains independent.
   At least one current approved executable financing plan must also fit the
   merchant’s repayment tenure. If none fits but an otherwise qualifying plan
   exceeds the cap, render `FINANCING_TENURE_EXCEEDS_COMMERCIAL_TERMS` as
   “The approved plans exceed the merchant’s repayment term limit.” Keep
   displaying persisted eligibility separately; this blocker does not revoke it.

   A governing agreement attributed to a different merchant or contracting
   subject is not locally effective, and financing catalog `enabled` is false
   even when the exact-version approval remains recorded. The same applies
   when attribution is unconfirmed or the local Merchant projection is known
   to predate either the agreement's commercial snapshot or the latest
   official Merchant Reference version already observed by BNPL. Published
   products remain discoverable. A higher observed version means reconciliation
   is pending, not that the contracting subject changed. After synchronization,
   readiness can return if the subject and the other local gates still match.
   Local attribution blockers are:
   `AGREEMENT_CONTRACTING_SUBJECT_MISMATCH`,
   `AGREEMENT_LEGAL_ATTRIBUTION_UNCONFIRMED`,
   `MERCHANT_CONTRACTING_SUBJECT_UNCONFIRMED`, and
   `MERCHANT_LEGAL_ATTRIBUTION_REFERENCE_STALE`.
   They may also describe a pending replacement. An incorrectly attributed
   pending agreement is not offered for acceptance; an otherwise valid
   governing agreement can remain effective. No raw legal evidence is returned.
   These reads do not call Merchant or Identity, and
   `settlement_readiness` remains `unknown`.

The authoritative wire schema comes from the mounted REST route and generated
Swagger. The external mapping, settlement and signing contracts are pending.
See the [integration guide](../integration/merchant/README.md).


These are **gateway-authenticated merchant dashboard routes**, **not** the terminal-authenticated `/partner` APIs.

| Method | Path | Permission | Purpose |
| --- | --- | --- | --- |
| `GET` | `/api/v1/merchant` | `bnpl:merchantprofile:read:merchant` | Merchant profile (`external_merchant_id`, currencies/limits/status) |
| `GET` | `/api/v1/merchant/outlets` | `bnpl:outlets:read:merchant` | Physical and online branches (`external_outlet_id`) |
| `GET` | `/api/v1/merchant/sales` | `bnpl:contracts:read:merchant` | Successful historical BNPL sales in the authorized outlet scope |
| `GET` | `/api/v1/merchant/outlets/{external_outlet_id}/terminal` | `bnpl:merchantterminals:read:merchant` | Terminal list and credential metadata; **never plaintext key** |
| `POST` | `/api/v1/merchant/outlets/{external_outlet_id}/terminal` | `bnpl:merchantterminals:manage:merchant` | Provision one terminal for the outlet; `Idempotency-Key` and JSON `{"purchase_channel":"online"}` or `{"purchase_channel":"pos"}` required. No default. `201`/`200` |
| `POST` | `/api/v1/merchant/outlets/{external_outlet_id}/terminal/credentials/rotate` | `bnpl:merchantterminals:manage:merchant` | Rotate key; `Idempotency-Key` required; optional `{"grace_period_seconds":3600}` |
| `POST` | `/api/v1/merchant/outlets/{external_outlet_id}/terminal/credentials/{credential_id}/retire` | `bnpl:merchantterminals:manage:merchant` | Retire a key according to backend policy |

**Merchant Sales:** Payment Link purchases appear after automatic completion; Online/POS purchases appear only after merchant verification. `checkout_completed_at` and `completion_method` describe the sale. The existing `status` is the current contract state, and `remaining_principal_amount_minor` is the remaining debt, not the sale amount. Use `requested_amount_minor` for original gross purchase amount. Full repayment, default, and changing link status do not remove successful sales. Filter with `purchase_channel=online|pos|payment_link`; current outlet permissions still apply. Pending or failed purchases and missed merchant verification are not sales. This is not a cancellation, refund, or net-settlement report.

Each authorized outlet has at most one terminal. The terminal list is an array in `data` and may be empty.

**Sensitive-key UX:** Provision and Rotate can return `api_key` **only on issue and permitted replay during the replay window**. Show a one-time reveal/copy UI, warn that it cannot be retrieved through GET, and never persist the key in Redux, localStorage, analytics, crash reports or unencrypted browser storage. Prefer a secure server-side credential-transfer procedure; do not treat browser rendering as secure long-term storage. `terminal_id` is a potentially large numeric ID; represent it as a string in UI state to avoid JS precision loss.

Merchant pages must not invoke `/api/v1/partner/checkout-sessions` using this newly provisioned key from the browser. The merchant backend owns that integration. See the separate Partner guide.

### Admin merchant gates (Phase 5)

Legacy admin `GET|PUT /api/v1/admin/merchants/{id}/credit-kinds…` routes are
**removed**. Merchant readiness is Phase 3 financing-plan + purchase-channel
eligibility (admin/ops surfaces for those tables — not a per-kind toggle).

## 10. BNPL Hosted Checkout frontend — complete flow

The merchant backend creates the Partner Checkout Session and supplies
`checkout_url` (online or POS). The BNPL Hosted Checkout app receives the
public `cs_` token through its own deployment-specific URL; that UI then uses
only:

| Method | Endpoint | Role |
| --- | --- | --- |
| `GET` | `/api/v1/checkout-sessions/{checkout_session_token}` | Safe first render + `credit_options`; no OTP sent |
| `PUT` | `.../{checkout_session_token}/selection` | Customer selects credit kind → Decision/Offer |
| `POST` | `.../{checkout_session_token}/otp-challenges` | Request SMS OTP for specific evaluation generation |
| `POST` | `.../{checkout_session_token}/confirm` | Verify OTP, confirm purchase, potentially create payment redirect |
| `GET` | `.../{checkout_session_token}/confirmation-status` | Read-only progress when Confirm outcome is ambiguous |
| `GET` | `.../{checkout_session_token}/return` | `302` to the merchant's pre-registered return URL; never payment authority |
| `POST` | `.../{checkout_session_token}/cancel` | Customer token cancellation if state permits |

`POST .../start` is **removed**. Offer preparation happens on selection.

Online and POS both use phone + SMS OTP on this surface. Payment Link uses ordinary customer login and the separate endpoints below.

### Step A: GET (initial render)

`GET /api/v1/checkout-sessions/{checkout_session_token}` returns `checkout_session_token`, `status`,
`merchant.display_name`, `amount_minor`, `currency`, `evaluation_generation`,
optional `preferred_credit_kind`, optional `default_credit_kind` (preference if
still available), optional `selected_credit_kind`, `credit_options[]` (per-kind
availability, remaining/spendable amounts, `purchase_allowed`, optional
`financing_plan` preview), optional privacy-safe `offer` **only after
selection**, `verification.type=sms_otp`, masked `verification.destination`,
and `expires_at`.

The token is a random public `cs_` followed by 64 hex characters, not an
internal UUID. GET is **read-only**: it does not create a Decision, send OTP, or
call Financial Core.

Hosted UI **does** present credit options and accepts the customer's choice via
selection. Partner preference is only a default highlight when
`default_credit_kind` is set. **Hosted DTOs deliberately exclude
`available_credit_amount_minor`, customer IDs, and the full phone number.**

### Step B: selection (build Offer)

~~~http
PUT /api/v1/checkout-sessions/{checkout_session_token}/selection
Content-Type: application/json

{"credit_kind":"pay_in_installments","expected_evaluation_generation":1}
~~~

Creates Decision/Offer for the chosen kind (idempotent for the same kind;
different kind bumps `evaluation_generation`). Response includes
`selected_credit_kind`, generation, and privacy-safe `offer` when prepared.

If Offer is denied/unavailable, show that state; do not progress to OTP/Confirm.

### Step C: request OTP

~~~http
POST /api/v1/checkout-sessions/{checkout_session_token}/otp-challenges
Content-Type: application/json

{"expected_evaluation_generation":1}
~~~

Response `data`: `checkout_session_token`, `status`, `evaluation_generation`,
`otp_sent`, optional `otp_expires_at`, `otp_next_issue_at` and
`otp_availability`. The server may reuse an existing challenge without sending
another SMS. Respect cooldown, rate limits and lockouts. The masked phone is
informational only; UI cannot choose a new phone via this API.

### Step D: confirm

~~~http
POST /api/v1/checkout-sessions/{checkout_session_token}/confirm
Content-Type: application/json

{"expected_evaluation_generation":1,"otp_code":"123456"}
~~~

This verifies a six-digit OTP and runs durable purchase confirmation. Response
`data` contains `checkout_session_token`, `status`, `reconfirm_required`,
`evaluation_generation`, optional `offer`, optional `contract` (`id`/`status`),
`payment_required`, optional `redirect_url` and `expires_at`.

- If `reconfirm_required=true`, show the refreshed Offer and obtain a **new** OTP for the new generation. Do not silently accept changed financing terms.
- If `payment_required=true` and `redirect_url` exists, navigate to the opaque URL. Its presence is **not** proof of payment.
- If `status=confirming` or `processing`, show pending; do not declare success or mint another confirmation.
- If a merchant-funding policy yields no payment redirect, show completion only when server reports `completed`, not merely because the operation returned 200.
- If Confirm times out, use `confirmation-status`; do not automatically send another OTP/Confirm in a tight loop.

### Step E: safely recover Confirm uncertainty

`GET /api/v1/checkout-sessions/{checkout_session_token}/confirmation-status` returns `status`, `confirmation_status`, `next_action`, optional `retry_after_seconds`, `otp_next_issue_at` and `otp_availability`. Possible `confirmation_status` values:

`not_started`, `processing`, `payment_action_required`, `payment_processing`, `reconfirm_required`, `retry_available`, `awaiting_merchant_verification`, `cancellation_pending`, `completed`, `needs_attention`, `canceled`, `expired`, `unavailable`.

This endpoint **never** returns a payment URL, starts a Saga or creates financial operations. Use server `next_action` and `retry_after_seconds` as UX hints, then re-enter the permitted selection/OTP/Confirm workflow as needed.

When `confirmation_status=awaiting_merchant_verification` and `next_action=complete_hosted_return`, durable FC payment success is recorded but merchant acceptance is still pending. Show a short “payment completed” message, then call `GET .../return` to navigate to the merchant site. Do not invent the merchant URL from this poll, and do not declare the purchase fulfilled.

### Step F: browser return

`GET /api/v1/checkout-sessions/{checkout_session_token}/return` is a **navigation** endpoint, returning `302` to the merchant's registered destination. It does not accept arbitrary return destinations from query parameters. It appends `checkout_session_token` and optional `state` (opaque merchant state).

The receiving merchant webpage must treat the return as UX only and ask its own backend to poll Partner Inquiry until `verify_pending`, then call idempotent Partner `POST .../verify` until `verified_by_merchant`. It must **not** fulfill orders from browser query strings. The Hosted UI should likewise avoid claiming FC payment success or merchant acceptance on redirect alone.

### Hosted session status state machine

`open → confirming → processing → verify_pending → verified_by_merchant` (and related completed UX) is a common path. Terminal statuses include `canceled`, `expired` and `unavailable`. Successful merchant-funded checkouts may complete without a PSP redirect; failed payment initiation may return to `open`. Cancellation/expiration is **not** permitted in every in-progress state. Always use the server state and current generation instead of assuming all transitions are legal.

### Payment Link: authenticated customer Checkout and browser return

Use the customer's normal Bearer JWT; no mobile claim, mobile header, or checkout OTP is required. Before the first contract is committed, BNPL must see fresh, matching Customer identity evidence. This check is not a payment result and does not invalidate already-started financial operations.

| Step | Method and path | UI behavior |
| --- | --- | --- |
| Landing | `GET /api/v1/payment-links/{payment_link_token}` | Public display includes merchant and `outlet_display_name`; this is not payment evidence. An unusable link cannot start a new purchase. |
| Create | `POST /api/v1/payment-links/{payment_link_token}/checkout-sessions` | After customer login, submit `requested_amount_minor` and `currency` with `Idempotency-Key`. Keep the session token in the hosted page URL. |
| Read or resume | `GET /api/v1/payment-links/checkout-sessions/{checkout_session_token}` | Authenticated owner reads status, `credit_options`, current generation and the available Offer. |
| Select | `PUT /api/v1/payment-links/checkout-sessions/{checkout_session_token}/selection` | Send `credit_kind` and `expected_evaluation_generation`. Render the resulting Offer without recalculating it. |
| Confirm | `POST /api/v1/payment-links/checkout-sessions/{checkout_session_token}/confirm` | Submit `expected_evaluation_generation` from the current response that the customer explicitly accepted. No checkout OTP or terminal credential. |

One reusable link can admit multiple independent purchases. A create key represents one purchase for this customer and logical link. Retry with the original key and unchanged request; after rotation do not rebind the purchase to the replacement link or create it again. Use a fresh key for each independently intended purchase.

Expose the actual FinancingPlan code, version, installment count and initial-payment requirement. Render all returned installments with due date and principal/fee split, the amount due now, total payable, and expiry. Do not guess omitted values or infer plan identity from installment count. A denial for one credit product need not deny the other. If `reconfirm_required` is true, replace the displayed terms and get explicit approval for the returned generation. Never auto-submit acceptance.

Example selection response data (minor units; excerpt of the schedule only):

```json
{
  "selected_credit_kind": "pay_in_installments",
  "expected_evaluation_generation": 3,
  "offer": {
    "outcome": "approved",
    "financing_plan": {"code": "pay_in_4_upfront", "version": 1, "installment_count": 4, "initial_payment_required": true},
    "requested_amount_minor": 100000000,
    "payable_now_amount_minor": 25000000,
    "total_payable_amount_minor": 100000000,
    "customer_financing_fee_amount_minor": 0,
    "currency": "IRR",
    "installments": [
      {"installment_order": 1, "due_at": "2027-01-01T08:00:00Z", "total_amount_minor": 25000000, "principal_amount_minor": 25000000, "base_fee_amount_minor": 0}
    ]
  }
}
```

If a payment is required and Confirm returns `redirect_url`, navigate to it. Financial Core returns the browser to hosted `/checkout/{checkout_session_token}`. Re-establish normal customer login where needed and read the authenticated continuation API, also after page refresh. It needs neither a still-valid public link token nor tab memory. Existing nested routes still bind the exact original link version. Do not switch channels or log either token. A return or timeout is not financial success; read status while processing. Authoritative financial success leads to automatic `completed`, with no merchant Verify screen. A revoked or expired source bars new financial commitments but not owning-customer history, recovery of previously authorized operations, or repayments. A historical Offer is not permission to proceed; preserve it as history if the server blocks the next step.

See [Frontend coordination](../coordination/frontend/README.md#frontend-001) for pending browser, gateway, and Financial Core acceptance.

## 11. UI state management and error/recovery table

| Situation | Required frontend behavior |
| --- | --- |
| 401 on authenticated dashboard | Reauthenticate through Identity/gateway; do not fake `X-Auth-*` |
| 403 on authenticated dashboard | Explain missing permission; hide unauthorized controls as UX, but do not replace server checks |
| 404 on someone else's contract/session | Treat as inaccessible; never reveal resource existence |
| Aggregate credit `not_assigned` | Offer `POST /credit-requests` for all products; not a zero-balance state |
| Per-product `not_assigned` / `expired` | Show that card independently; do not invent monetary zeros |
| `credit_usage.restricted` | Disable new spend for that product; show distinct monthly/collections messaging |
| Hosted selection denied / unavailable option | Show reason; do not request OTP |
| Full-financing denial | Do not invent an upfront cash top-up CTA under the active launch rule |
| PSP/browser returns | Show pending; re-read authoritative BNPL state |
| Installment `has_pending_payment=true` or `payment_block_reason` | Disable duplicate payment CTA; do not assume failed |
| POST payment timeout | Reuse same idempotency key only for deliberate retry; refresh dashboard first |
| Contract `canceling` | Display "cancellation in progress", not final cancellation |
| Hosted selection succeeds | Show Offer, then separately request OTP |
| Hosted OTP cooldown/locked | Respect `otp_next_issue_at` / `otp_availability`, no aggressive re-request |
| Hosted stale Offer generation | Show refreshed terms, require fresh user consent and OTP |
| Hosted Confirm uncertain | Poll `confirmation-status` using retry hint; do not manufacture financial success |
| Hosted `completed` | Show completion, then navigate via backend Return endpoint |
| Hosted no `default_credit_kind` | Let the customer pick from `credit_options`; preference is optional |
| Repayment batch `202` / redirect | Poll batch until `posted` (or terminal failure); never mark installments paid early |
| Hosted `expired/canceled/unavailable` | Show terminal UI, avoid mutating actions |
| Any 429/503 | Use bounded backoff and server retry hint if returned |
| Aborted request / tab close | Treat remote outcome as unknown; recover from safe reads |

## 12. Localization, money, and accessibility

- Current REST localization supports **`en-US` and `fa-IR` only**. `Accept-Language` has precedence over the legacy `lang` request header. Response `Content-Language` identifies the selected locale; unsupported values fall back to the configured default (usually `en-US`).
- Human-readable messages are localized, but technical values such as statuses, error codes, `meta.code`, pagination, and `UP` health labels remain canonical English.
- Render Persian in RTL and English in LTR. Keep UUIDs, money identifiers, URLs and JSON values visually isolated with appropriate bidirectional styles; **never modify the wire strings to solve RTL formatting**.
- All minor-unit monetary values are exact integers. Let `currency` drive formatting, not a merchant-name guess. Do not multiply/divide by 10 without an explicit business/UI conversion rule.
- Display due dates and expiries from backend ISO timestamps. If a checkout/Offer has expired, refetch rather than trusting a stale countdown.
- Provide accessible, non-technical error descriptions, but preserve canonical codes for telemetry and support.

## 13. Frontend integration acceptance checklist

- [ ] API URLs use the gateway origin and exact `/api/v1` paths, without `/bnpl` service prefix.
- [ ] Customer and Merchant dashboards use authenticated gateway requests; frontend does not set trusted identity headers.
- [ ] Hosted Checkout uses public token and OTP only, not merchant terminal credentials or dashboard JWT.
- [ ] Response parser distinguishes success `{data,meta}` from top-level error `{code,message,trace_id,details?}`.
- [ ] All POSTs use correct idempotency policy and bounded retries; ambiguous financial operations remain pending until backend verification.
- [ ] Dual credit cards never combine balances; `credit_kind` and optional `financing_plan` render correctly.
- [ ] All-products vs `?credit_kind=` response shapes use separate parsers.
- [ ] Credit statuses `not_assigned` / `expired` / `active` and `credit_usage` are distinct UI states.
- [ ] Full-financing-only launch behavior: no invented partial-upfront checkout path.
- [ ] Contract activation/repayment/cancellation is never inferred from redirects.
- [ ] Repayment CTA uses `next_payable_installments[]` and each `payment_block_reason`. Same business-day obligations can be selected independently; selecting a later date requires every earlier outstanding installment. The server revalidates the complete selection.
- [ ] Repayment-batch Create/Start require `Idempotency-Key`; settlement only when status is `posted`.
- [ ] History pagination uses `meta.pagination` and the exact cursor pair.
- [ ] Hosted selection builds the Offer; `/otp-challenges` is separate and bound to `evaluation_generation`.
- [ ] Stale Hosted Offer requires reconsent and OTP; uncertain Confirm uses read-only polling.
- [ ] Merchant credentials are shown only at issuance, never persisted to browser storage.
- [ ] `en-US` / `fa-IR` and RTL/LTR interaction are covered.
- [ ] QA covers duplicate taps, page reload, navigation interruptions, network timeouts, out-of-order responses, and delayed FC results.

## 14. Source-of-truth index and coordination gaps

Implementation entrypoints:

- Route surfaces and authentication: `pkg/adapter/restful/gin/routes/register.go`, `middleware/auth_context.go`, `middleware/partner_terminal_auth.go`, `middleware/hosted_hardening.go`.
- Customer Decision and Offer: `decisionrs/serdser.go`, `decisionrs/create.go`, `decisionuc`.
- Contract and cancellation: `contractrs/serdser.go`, `contractrs/create_contract.go`, `contractrs/cancel.go`.
- Credit (dual products): `customercreditrs/get.go`, `customercreditrs/serdser.go`, `customercreditrs/assign_initial_limit.go`, `customercredituc/all_credits.go`.
- Account reads and repayment: `customerrs/list_active_contracts.go`, `customerrs/list_unpaid_installments.go`, `customerrs/list_payments.go`, `installmentpaymentrs/serdser.go`, `repaymentbatchrs/resource.go`, `repaymentselection/selection.go`.
- Policies: `policy/checkout/v1|v2|v3`, `policy/checkout/repayment.go`, `policy/checkout/businessrule/catalog.go`.
- Merchant management, terminals: `merchantrs/resource.go`, `merchantterminalrs/`.
- Hosted UI: `checkoutsessionrs/resource.go`, `checkoutsessionrs/hosted_external.go`, `checkoutsessionrs/request_otp.go`, `checkoutsessionrs/confirmation_status.go`.
- Envelope, locale, pagination: `serdser/success_response.go`, `serdser/error_response.go`, `restful/i18n/locale.go`, `pagination/parse.go`.

These relative paths are under `pkg/adapter/restful/gin/` unless a Core package is named.

**Environment-specific items not specified by this Go repository:** actual gateway URL, Identity login/refresh/token storage approach, allowed browser origins/CORS configuration, hosted app URL scheme, PSP callback page UI, feature flags/launch roles, and error copy/design assets. Obtain these from deployment/Identity teams; do not invent them.

**Document maintenance:** when routes, wire DTOs, permission strings, or the Checkout state machine change, update **both** [English](bnpl-frontend.en.md) and [Persian](bnpl-frontend.fa.md) versions in the same change.

### Issue a Payment Link from the merchant panel

Send `POST /api/v1/merchant/payment-links` with `Idempotency-Key` and the
selected `external_outlet_id`. Use the Merchant Service outlet reference,
not an internal BNPL UUID. Do not send a Presence ID or choose a link
presence type. The selected Workspace and outlet scope govern authorization.


For explicit collection SEP retry, immutable disclosure consent, and unstarted release see [Repayment flow](repayment-short-link-redirect.en.md#collection-sep-retry-and-unstarted-snapshot-release).

### Payment replacement observations (FC V10)

Hosted confirmation polling and Checkout via Payment Link may return a
`sep_retry` disclosure candidate. Use the exact BNPL `previous_attempt_id`
from that checkout with the selected mode, disclosure version, explicit
confirmation and stable command idempotency key; Hosted OTP is bound to the
same command. `admission_required` and `customer_consent_required` do not
authorize a financial action. `disclosure` is the canonical versioned
consent text; `message` is the localized explanation. `replacement_attempt_created=true` indicates that a successor with both provider handles was recorded for this checkout, not that the provider has paid it. Its absence is not proof of failure. Ordinary
`payment_retry_available` still refers only to a definitively resolved
previous payment, not SEP admission.

Batch GET may expose independent `provider_outcome` and `posting_outcome`
observations; only durable BNPL `status=posted` confirms applied accounting.
`replacement_attempt_created` reports creation evidence, not financial success.
Missing optional evidence is neither definitive failure nor retry permission.
Snapshot expiry suppresses customer action, not authoritative read-only
observation. FC technical handles remain private.
