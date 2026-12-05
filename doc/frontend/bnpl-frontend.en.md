# BNPL Frontend ↔ Backend Integration Guide (English)

> **Audience:** BNPL customer app, merchant administration UI, and BNPL-owned Hosted Checkout UI developers and QA.  
> **Language:** English · [فارسی](bnpl-frontend.fa.md)  
> **Wire contract update:** 2026-11-20 — dual independent credit products (`pay_in_installments`, `pay_next_month`), Partner credit-kind selection, repayment batches. External-ID delta remains: [changelog](bnpl-frontend-external-ids-changelog.en.md).  
> **API prefix:** `/api/v1`, without a service-name prefix. The origin and frontend route for Hosted Checkout are deployment configuration, **not** hard-coded by this document.  
> **Related merchant-server documentation:** [Partner integration (EN)](../integration/partner-checkout.en.md) / [فارسی](../integration/partner-checkout.md).

This guide specifies **what the current Go backend actually exposes**. It distinguishes APIs for three trust surfaces. Not every backend feature is available through a browser API, and a redirect or optimistic UI state is never proof of a financial operation.

## 1. Identify your frontend surface first

| Surface | Who uses it | Authentication | Allowed APIs |
| --- | --- | --- | --- |
| **Customer dashboard / POS-oriented customer UI** | Signed-in customer | Identity-provider login → trusted Envoy gateway; gateway validates identity and injects authorization context | Customer decision, credit, contract, installment, payment read/write endpoints |
| **Merchant management UI** | Signed-in merchant staff | The **same trusted-gateway authentication boundary**, with merchant subject and merchant permissions | Merchant profile, branches, sales, terminal provisioning/rotation/retirement |
| **BNPL Hosted Checkout UI** | Customer redirected from a merchant checkout | Unguessable public `cs_…` token; SMS OTP for confirmation; **no gateway JWT auth context** | Only `/api/v1/checkout-sessions/{token}` and its hosted child routes |
| **Merchant server integration (not browser UI)** | Partner backend (Damz, Digikala, etc.) | `X-Terminal-Id` + `X-API-Key`, kept on merchant backend | `/api/v1/partner/**`; covered by the separate Partner guide |

**Never mix the surfaces.** In particular, do not put merchant terminal API keys in a browser, do not manufacture `X-Auth-*` headers in a client, and do not require an authenticated dashboard session to open a public Hosted Checkout URL.

The backend does **not** offer a frontend login/logout/token-refresh endpoint. Authentication and access-token lifecycle belong to the Identity Service and gateway.

## 1A. Dual credit products (non-fungible)

BNPL now maintains **two independent credit products**. Their balances, eligibility, exposure, and checkout decisions **must never be combined or substituted**.

| Credit kind | Meaning | Repayment plan label | Typical schedule |
| --- | --- | --- | --- |
| `pay_in_installments` | Installment credit account | `pay_in_3` or `pay_in_4` (from the customer's governing Checkout Policy) | 3 (Checkout Policy **v2**) or 4 (Checkout Policy **v1**) installments |
| `pay_next_month` | Monthly / deferred credit account | **None** — no `pay_in_N` label | Single installment due at **00:00 Asia/Tehran on day 1 of the next Jalali month** after contract activation (Checkout Policy **v3**) |

**`credit_kind` ≠ `repayment_plan`.** Kind selects the credit account. Plan is only a projection of installment-policy length. Monthly credit keeps `installment_count=1` and omits `repayment_plan`.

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
GET /api/v1/customer-credit HTTP/1.1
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
    "status_code": 200,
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
| `GET` | `/api/v1/customer-credit` | `bnpl:creditlimits:read:self` | `200` |
| `POST` | `/api/v1/customer-credit/initiate` | `bnpl:creditlimits:create:self` | `201` new grant; `202` new pending request; `200` replay/rejection |
| `POST` | `/api/v1/checkout-decisions` | `bnpl:decisions:create:self` | `201` new; `200` replay |
| `POST` | `/api/v1/checkout-decisions/{decision_id}/contracts` | `bnpl:contracts:create:self` | `201` new; `200` existing |
| `POST` | `/api/v1/contracts/{contract_id}/cancel` | `bnpl:contracts:cancel:self` | `202` started; `200` replay |
| `GET` | `/api/v1/contracts` | `bnpl:contracts:read:self` | `200` |
| `GET` | `/api/v1/contracts/{contract_id}/installments` | `bnpl:installments:read:self` | `200` |
| `GET` | `/api/v1/installments` | `bnpl:installments:read:self` | `200` |
| `POST` | `/api/v1/contracts/{contract_id}/installments/{installment_id}/pay` | `bnpl:payments:start:self` | `202` new; `200` replay |
| `POST` | `/api/v1/repayment-batches` | `bnpl:payments:start:self` | `202` |
| `POST` | `/api/v1/repayment-batches/{id}/start` | `bnpl:payments:start:self` | `202` |
| `GET` | `/api/v1/repayment-batches/{id}` | `bnpl:payments:read:self` | `200` |
| `GET` | `/api/v1/payments` | `bnpl:payments:read:self` | `200` |

No customer ID or tenant ID is accepted from the browser for these operations. The authenticated subject is resolved by the backend. Showing or hiding UI buttons based on client permissions is UX only; the API enforces access.

## 5. Customer credit and first-time onboarding

### 5.1 Read all products (default)

`GET /api/v1/customer-credit` with **no** `credit_kind` query returns **both** supported products in one envelope.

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
  "meta": { "code": "CUSTOMER_CREDIT_RETRIEVED", "status_code": 200 }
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

`GET /api/v1/customer-credit?credit_kind=pay_in_installments`  
`GET /api/v1/customer-credit?credit_kind=pay_next_month`

Returns the **legacy flat** summary (`status`, `credit_usage`, optional amounts) — **not** the `{status, credits[]}` envelope. For `pay_next_month`, `credit_kind` is present on the wire; for installment legacy responses it may be omitted. Do not mix parsers for the two shapes.

Invalid `credit_kind` → validation error.

### 5.3 Initiate credit

~~~http
POST /api/v1/customer-credit/initiate
Authorization: Bearer <access-token>
~~~

No request body. The access token must include Identity claim `auth_mobile_number` (canonical E.164); Envoy injects `x-auth-mobile-number`. **Browser clients must not forge** trusted gateway headers. BNPL resolves the mobile through Customer Reference Service (`ACTIVE` only) and may create the local profile idempotently without assigning credit until assessment runs.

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

Checkout Policy **v2** (three installments) may be selected server-side via policy assignment; customers without an assignment use **v1** (four). Monthly product uses Checkout Policy **v3**. Frontend must not hard-code plan length — read returned schedules/`repayment_plan` where exposed.

## 6. Customer direct checkout: Decision → Offer → Contract

The direct Decision and Contract endpoints remain supported for the current physical POS flow. Hosted Checkout currently evaluates the `online` channel only; switching POS clients to Hosted Checkout requires an agreed physical purchase-context contract. Do not remove the direct flow before that replacement is implemented and verified.

This is the **authenticated customer** checkout path. Merchant-initiated Hosted Checkout is a separate route flow (section 10).

### Create checkout Decision

~~~http
POST /api/v1/checkout-decisions
Authorization: Bearer <access-token>
Idempotency-Key: checkout-intent-1001
Content-Type: application/json
~~~

**Public request body does NOT include `credit_kind`.** The REST `createRequest` only accepts `purchase_context`, `requested_amount_minor`, and `currency`. Omitted kind is treated as installment credit (`pay_in_installments`) inside the use case. There is currently **no** authenticated public way to select `pay_next_month` on this endpoint — Partner Hosted Checkout is the dual-product selection path.

**POS purchase:**

~~~json
{
  "purchase_context": {
    "type": "pos",
    "external_pos_gps_id": "6ba7b811-9dad-11d1-80b4-00c04fd430c8"
  },
  "requested_amount_minor": 150000000,
  "currency": "IRR"
}
~~~

**Online purchase:**

~~~json
{
  "purchase_context": {
    "type": "online",
    "external_outlet_id": "6e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c",
    "merchant_order_id": "ORDER-1001"
  },
  "requested_amount_minor": 150000000,
  "currency": "IRR"
}
~~~

`purchase_context.type` is mandatory. `pos` requires `external_pos_gps_id` and forbids online fields; `online` requires `external_outlet_id`, forbids `external_pos_gps_id`, and accepts optional `merchant_order_id` (max 256). Currency on the wire is one of `IRR`, `EUR` or `USD`; business eligibility can be narrower.

Key `data` fields on a successful **full-financing** approval (active launch rule — no partial upfront path):

~~~json
{
  "result": "created",
  "decision": {
    "id": "7c9e6679-7425-40de-944b-e07fc1f90ae7",
    "checkout_key": "checkout-intent-1001",
    "outcome": "approved",
    "reason_codes": []
  },
  "purchase_context": {
    "type": "online",
    "external_outlet_id": "6e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c",
    "merchant_order_id": "ORDER-1001"
  },
  "requested_amount_minor": 150000000,
  "approved_financed_amount_minor": 150000000,
  "upfront_amount_minor": 0,
  "currency": "IRR",
  "available_credit_minor": 500000000,
  "expires_at": "2026-11-04T12:30:00Z",
  "checkout_action": {
    "type": "confirm_purchase",
    "payment_required": false,
    "payment_amount_minor": 0
  },
  "installment_offer": {
    "installment_count": 3,
    "payable_now_amount_minor": 0,
    "total_payable_amount_minor": 150000000,
    "currency": "IRR",
    "expires_at": "2026-11-04T12:30:00Z",
    "installments": []
  }
}
~~~

This is a **shape example**, not a calculated schedule. Actual installment arrays have `id`, `installment_order`, `status`, `due_at`, `principal_amount_minor`, `upfront_amount_minor`, `base_fee_amount_minor` and `total_amount_minor`. Always display returned terms; never calculate an alternative schedule.

Under the active full-financing-only rule, insufficient available credit yields `decision.outcome=denied` (no usable `installment_offer`), not a customer cash top-up. Historical schemas may still expose `upfront_amount_minor`; treat non-zero upfront as non-launch behavior unless a future rule is activated.

`checkout_action.type` is `confirm_and_pay` (initial payment required) or `confirm_purchase` (no customer payment redirect — typical merchant-funding / zero payable-now). Drive the CTA from this field. Creating a Decision **does not reserve** available credit.

### Create contract from approved decision

~~~http
POST /api/v1/checkout-decisions/{decision_id}/contracts
Authorization: Bearer <access-token>
~~~

No payment-provider selection or business request body. Idempotent by Decision ID. `data` includes:

~~~json
{
  "result": "created",
  "contract": {
    "id": "3fa85f64-5717-4562-b3fc-2c963f66afa6",
    "status": "payment_pending"
  },
  "payment_required": true,
  "redirect_url": "https://payment.example/session/opaque",
  "expires_at": "2026-11-04T12:40:00Z"
}
~~~

If `payment_required=true` and `redirect_url` is present, perform a **top-level browser navigation** to exactly that URL. If `payment_required=false`, no payment redirect is required (merchant-funding activation path); **still verify** authoritative contract/session status before reporting final activation.

A `201` contract creation response or browser payment return is **not** contract activation. Financial Core payment/funding is authoritative; BNPL activates only after backend processing. `payment_pending` can remain while FC merchant funding is incomplete — do not treat local `expires_at` alone as proof the gate is free for another purchase on the same credit product.

## 7. Customer dashboard, installments, and repayment

### Dashboard reads

- `GET /api/v1/contracts` returns **active/canceling** contracts. Each item includes `credit_kind` and optional `repayment_plan` (`pay_in_3` / `pay_in_4`; omitted for monthly), plus `id`, merchant profile/branch IDs, `requested_amount_minor`, `currency`, `installment_count`, `status`, `created_at`.
- `GET /api/v1/contracts/{contract_id}/installments` returns a **single object** including `credit_kind`, optional `repayment_plan`, `installment_count`, `installments[]`, and nullable `next_payable_installment`. Monthly contracts have one installment.
- `GET /api/v1/installments` returns **an object**: `data.installments[]` and `data.repayment` (customer-wide). Repayment summary includes `due_installments[]`, `due_count`, `unpaid_count`, nullable `next_payable`, and `has_pending_payment`. Items expose server amounts such as `customer_payable_amount_minor` (nullable when unknown), `principal_amount_minor`, `late_fee_amount_minor`, `grace_period_days`, `payment_block_reason`, and `has_pending_payment`.
- `GET /api/v1/payments` returns finalized attempts only (`succeeded` / `failed` / `canceled`); in-progress attempts are omitted.

A `200` with empty list is normal. Respect `has_pending_payment` and `payment_block_reason`. Never recompute overdue penalties or next-payable selection in the client.

### Start a single installment repayment

~~~http
POST /api/v1/contracts/{contract_id}/installments/{installment_id}/pay
Authorization: Bearer <access-token>
Idempotency-Key: repay-contract-123-installment-2-attempt-1
Content-Type: application/json
~~~

~~~json
{"channel":"gateway"}
~~~

`channel` must be one of `gateway`, `bank_transfer` or `wallet`; availability is subject to backend policy. The backend enforces earliest-payable order within a contract.

`202` for a new attempt and `200` for replay. If `redirect_url` is returned, navigate to it. Final settlement is asynchronous — redirect ≠ paid.

### Repayment batches (one or more installments)

**Availability:** the current BNPL bootstrap has no authoritative Financial Core financial-instructions resolver. New batch creation fails closed with `503`; do not switch the production repayment UI to batches until that integration is available. Keep the existing single-installment payment flow in the meantime. The eventual batch flow accepts a single eligible installment or several installments, subject to the same selection rules. Selection is validated server-side:

1. **All overdue** installments across **both credit products and all merchants** must be included.
2. Within a multi-installment contract, earlier unpaid installments cannot be skipped.
3. Scheduled-but-not-overdue installments are optional until they become overdue.

#### Create

~~~http
POST /api/v1/repayment-batches
Authorization: Bearer <access-token>
Idempotency-Key: repay-batch-2026-11-20-1
Content-Type: application/json

{"installment_ids":["0a1b2c3d-4e5f-6789-abcd-ef0123456789"]}
~~~

- `installment_ids`: required, 1..50 UUIDs.
- `Idempotency-Key`: required, max 256.
- Success **`202`** with `data`: `{ "id", "status", "total_amount_minor", "currency" }`.
- Create does **not** mean installments are settled. Provider/FC identifiers are never exposed.

#### Start

~~~http
POST /api/v1/repayment-batches/{id}/start
Authorization: Bearer <access-token>
Idempotency-Key: repay-batch-2026-11-20-1-start
~~~

Empty body. Success **`202`** with `{ "id", "status", "redirect_url?" }`. Navigate if `redirect_url` is present. Provider code and return URLs are **server-configured**, never taken from the browser.

**Wire mismatch to respect:** Create/Get `status` uses **BNPL** batch vocabulary (`created`, `prepared`, `starting`, `requires_action`, `reconciling`, `accounting_pending`, `posted`, `failed`, `expired`, `manual_review`). Start `status` echoes the **Financial Core collection** vocabulary (for example `requires_customer_action`, `succeeded`, `failed`, `expired`) — do not assume the same enum as Create/Get.

#### Get / poll

~~~http
GET /api/v1/repayment-batches/{id}
Authorization: Bearer <access-token>
~~~

Returns `{ "id", "status", "total_amount_minor", "currency" }` with the **BNPL** status set above. Background reconciliation refreshes this projection. Treat **`posted`** as the durable settled BNPL projection for UX completion.

**Never** treat HTTP `202`, a redirect, Start's FC `succeeded`, or BNPL `requires_action` alone as installment settlement until Get reports `posted` (or you re-read authoritative installment state). On BNPL `manual_review` / `failed` / `expired`, show support/recovery UX.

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
| `GET /merchant/branches` | `pagination=keyset` default or `pagination=page` | Keyset: `limit` + `after_id` + `after_created_at`; page: `page` + `limit` |
| `GET /merchant/sales` | Same as branches | Same options |

For keyset lists inspect `meta.pagination.keyset.next_after_id` and `next_after_created_at` or `next_after_due_at`. Continue only when `meta.pagination.has_next=true`. Do not assume `meta.pagination` is embedded inside `data`; do not synthesize timestamps from the last row. For page mode use `meta.pagination.page` and its `current_page`, `total_pages`, `total_items` and `page_size`.

## 9. Merchant management frontend

These are **gateway-authenticated merchant dashboard routes**, **not** the terminal-authenticated `/partner` APIs.

| Method | Path | Permission | Purpose |
| --- | --- | --- | --- |
| `GET` | `/api/v1/merchant` | `bnpl:merchantprofile:read:merchant` | Merchant profile (`external_merchant_id`, currencies/limits/status) |
| `GET` | `/api/v1/merchant/branches` | `bnpl:outlets:read:merchant` | Physical and online branches (`external_outlet_id`) |
| `GET` | `/api/v1/merchant/sales` | `bnpl:contracts:read:merchant` | Active BNPL sales |
| `GET` | `/api/v1/merchant/terminal` | `bnpl:merchantterminals:manage:merchant` | Terminal list and credential metadata; **never plaintext key** |
| `POST` | `/api/v1/merchant/terminal` | Same | Provision one terminal; `Idempotency-Key` required; `201`/`200` |
| `POST` | `/api/v1/merchant/terminal/credentials/rotate` | Same | Rotate key; `Idempotency-Key` required; optional `{"grace_period_seconds":3600}` |
| `POST` | `/api/v1/merchant/terminal/credentials/{credential_id}/retire` | Same | Retire a key according to backend policy |

One merchant currently has at most one terminal. The terminal list is an array in `data` and may be empty.

**Sensitive-key UX:** Provision and Rotate can return `api_key` **only on issue and permitted replay during the replay window**. Show a one-time reveal/copy UI, warn that it cannot be retrieved through GET, and never persist the key in Redux, localStorage, analytics, crash reports or unencrypted browser storage. Prefer a secure server-side credential-transfer procedure; do not treat browser rendering as secure long-term storage. `terminal_id` is a potentially large numeric ID; represent it as a string in UI state to avoid JS precision loss.

Merchant pages must not invoke `/api/v1/partner/checkout-sessions` using this newly provisioned key from the browser. The merchant backend owns that integration. See the separate Partner guide.

### Admin merchant credit-kind eligibility (not Partner Terminal)

Authenticated **admin** APIs (gateway permissions, not terminal keys):

| Method | Path | Permission |
| --- | --- | --- |
| `GET` | `/api/v1/admin/merchants/{merchant_profile_id}/credit-kinds` | `bnpl:merchants:read:any` |
| `PUT` | `/api/v1/admin/merchants/{merchant_profile_id}/credit-kinds/{credit_kind}` | `bnpl:merchants:creditkinds:update:any` |

`PUT` body: `{"enabled": true|false}`. Defaults: `pay_in_installments` enabled unless disabled; `pay_next_month` **disabled until explicitly enabled**. Partner checkout selection fails for disabled kinds. These endpoints are **not** for Partner Backend terminal credentials.

## 10. BNPL Hosted Checkout frontend — complete flow

The merchant backend creates checkout and supplies `checkout_url`. The BNPL Hosted Checkout app receives the public `cs_` token through its own deployment-specific URL; that UI then uses only:

| Method | Endpoint | Role |
| --- | --- | --- |
| `GET` | `/api/v1/checkout-sessions/{token}` | Safe first render; no OTP sent |
| `POST` | `.../{token}/start` | Prepare/reuse offer; **never sends OTP** |
| `POST` | `.../{token}/otp` | Request SMS OTP for specific evaluation generation |
| `POST` | `.../{token}/confirm` | Verify OTP, confirm purchase, potentially create payment redirect |
| `GET` | `.../{token}/confirmation-status` | Read-only progress when Confirm outcome is ambiguous |
| `GET` | `.../{token}/return` | `302` to the merchant's pre-registered return URL; never payment authority |
| `POST` | `.../{token}/cancel` | Customer token cancellation if state permits |

### Step A: GET (initial render)

`GET /api/v1/checkout-sessions/{token}` returns `checkout_session_id`, `status`, `merchant.display_name`, `amount_minor`, `currency`, `evaluation_generation`, optional Partner-selected `credit_kind`, `supported_credit_kinds[]` (merchant-enabled kinds — **not** customer purchase eligibility), optional privacy-safe `offer`, `verification.type=sms_otp`, masked `verification.destination`, and `expires_at`.

The token is a random public `cs_` followed by 64 hex characters, not an internal UUID. GET is **read-only**: it does not resolve customer identity, create a Decision, send OTP, call Financial Core, or accept a credit-kind override.

`credit_kind` is omitted until Partner `PUT .../credit-kind`. Hosted UI must **not** invent product selection — that happens on the merchant website before redirect.

An Offer may already be present when Partner selected a kind under branch mode `on_create`. Under `on_start`, Offer preparation is deferred until START (still bound to the Partner-selected kind).

Hosted Offer fields include `outcome`, amounts, optional `credit_kind` / `repayment_plan`, schedule, and `checkout_action`. **Hosted DTOs deliberately exclude `available_credit_minor`, customer IDs, and the full phone number.**

### Step B: START (prepare/re-read Offer)

~~~http
POST /api/v1/checkout-sessions/{token}/start
Content-Type: application/json

{}
~~~

START **cannot override** the Partner-selected credit kind. Partner SelectCreditKind must already have run; otherwise START fails as not continuable. Optional body `{"evaluation_generation":N}` fences stale offers. START returns current generation and offer when prepared; it **does not send OTP**.

If Offer is denied/unavailable, show that state; do not progress to OTP/Confirm.

### Step C: request OTP

~~~http
POST /api/v1/checkout-sessions/{token}/otp
Content-Type: application/json

{"evaluation_generation":1}
~~~

Response `data`: `checkout_session_id`, `status`, `evaluation_generation`, `otp_sent`, optional `otp_expires_at`, `otp_next_issue_at` and `otp_availability`. The server may reuse an existing challenge without sending another SMS. Respect cooldown, rate limits and lockouts. The masked phone is informational only; UI cannot choose a new phone via this API.

### Step D: confirm

~~~http
POST /api/v1/checkout-sessions/{token}/confirm
Content-Type: application/json

{"evaluation_generation":1,"otp":"123456"}
~~~

This verifies a six-digit OTP and runs durable purchase confirmation. Response `data` contains `checkout_session_id`, `status`, `reconfirm_required`, `evaluation_generation`, optional `offer`, optional `contract` (`id`/`status`), `payment_required`, optional `redirect_url` and `expires_at`.

- If `reconfirm_required=true`, show the refreshed Offer and obtain a **new** OTP for the new generation. Do not silently accept changed financing terms.
- If `payment_required=true` and `redirect_url` exists, navigate to the opaque URL. Its presence is **not** proof of payment.
- If `status=confirming` or `processing`, show pending; do not declare success or mint another confirmation.
- If a merchant-funding policy yields no payment redirect, show completion only when server reports `completed`, not merely because the operation returned 200.
- If Confirm times out, use `confirmation-status`; do not automatically send another OTP/Confirm in a tight loop.

### Step E: safely recover Confirm uncertainty

`GET /api/v1/checkout-sessions/{token}/confirmation-status` returns `status`, `confirmation_status`, `next_action`, optional `retry_after_seconds`, `otp_next_issue_at` and `otp_availability`. Possible `confirmation_status` values:

`not_started`, `processing`, `payment_action_required`, `payment_processing`, `reconfirm_required`, `retry_available`, `awaiting_merchant_verification`, `cancellation_pending`, `completed`, `needs_attention`, `canceled`, `expired`, `unavailable`.

This endpoint **never** returns a payment URL, starts a Saga or creates financial operations. Use server `next_action` and `retry_after_seconds` as UX hints, then re-enter the permitted START/OTP/CONFIRM workflow as needed.

When `confirmation_status=awaiting_merchant_verification` and `next_action=complete_hosted_return`, durable FC payment success is recorded but merchant acceptance is still pending. Show a short “payment completed” message, then call `GET .../return` to navigate to the merchant site. Do not invent the merchant URL from this poll, and do not declare the purchase fulfilled.

### Step F: browser return

`GET /api/v1/checkout-sessions/{token}/return` is a **navigation** endpoint, returning `302` to the merchant's registered destination. It does not accept arbitrary return destinations from query parameters. It appends `checkout_session_id` and optional `state` (opaque merchant state).

The receiving merchant webpage must treat the return as UX only and ask its own backend to poll Partner Inquiry until `verify_pending`, then call idempotent Partner `POST .../verify` until `verified_by_merchant`. It must **not** fulfill orders from browser query strings. The Hosted UI should likewise avoid claiming FC payment success or merchant acceptance on redirect alone.

### Hosted session status state machine

`open → confirming → processing → completed` is a common path. Terminal statuses include `canceled`, `expired` and `unavailable`. Successful merchant-funded checkouts may complete without a PSP redirect; failed payment initiation/repayment continuation may return to `open`. Cancellation/expiration is **not** permitted in every in-progress state. Always use the server state and current generation instead of assuming all transitions are legal.

## 11. UI state management and error/recovery table

| Situation | Required frontend behavior |
| --- | --- |
| 401 on authenticated dashboard | Reauthenticate through Identity/gateway; do not fake `X-Auth-*` |
| 403 on authenticated dashboard | Explain missing permission; hide unauthorized controls as UX, but do not replace server checks |
| 404 on someone else's contract/session | Treat as inaccessible; never reveal resource existence |
| Aggregate credit `not_assigned` | Offer `POST /customer-credit/initiate` for all products; not a zero-balance state |
| Per-product `not_assigned` / `expired` | Show that card independently; do not invent monetary zeros |
| `credit_usage.restricted` | Disable new spend for that product; show distinct monthly/collections messaging |
| Decision denied | Show reason codes/message; do not attempt contract creation |
| Full-financing denial | Do not invent an upfront cash top-up CTA under the active launch rule |
| PSP/browser returns | Show pending; re-read authoritative BNPL state |
| Installment `has_pending_payment=true` or `payment_block_reason` | Disable duplicate payment CTA; do not assume failed |
| POST payment timeout | Reuse same idempotency key only for deliberate retry; refresh dashboard first |
| Contract `canceling` | Display "cancellation in progress", not final cancellation |
| Hosted START succeeds | Show Offer, then separately request OTP |
| Hosted OTP cooldown/locked | Respect `otp_next_issue_at` / `otp_availability`, no aggressive re-request |
| Hosted stale Offer generation | Show refreshed terms, require fresh user consent and OTP |
| Hosted Confirm uncertain | Poll `confirmation-status` using retry hint; do not manufacture financial success |
| Hosted `completed` | Show completion, then navigate via backend Return endpoint |
| Hosted missing `credit_kind` | Wait / instruct merchant selection; Hosted must not choose the product |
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
- [ ] Dual credit cards never combine balances; `credit_kind` and optional `repayment_plan` render correctly.
- [ ] All-products vs `?credit_kind=` response shapes use separate parsers.
- [ ] Credit statuses `not_assigned` / `expired` / `active` and `credit_usage` are distinct UI states.
- [ ] Full-financing-only launch behavior: no invented partial-upfront checkout path.
- [ ] Contract activation/repayment/cancellation is never inferred from redirects.
- [ ] Repayment CTA uses server-selected `next_payable` / `payment_block_reason`; batches require overdue-complete selection.
- [ ] Repayment-batch Create/Start require `Idempotency-Key`; settlement only when status is `posted`.
- [ ] History pagination uses `meta.pagination` and the exact cursor pair.
- [ ] Hosted START does not send OTP; `/otp` is separate and bound to `evaluation_generation`.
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
- Merchant management, terminals, admin credit-kinds: `merchantrs/resource.go`, `merchantrs/list_credit_kinds.go`, `merchantrs/set_credit_kind.go`, `merchantterminalrs/`.
- Hosted UI: `checkoutsessionrs/resource.go`, `checkoutsessionrs/hosted_external.go`, `checkoutsessionrs/request_otp.go`, `checkoutsessionrs/confirmation_status.go`.
- Envelope, locale, pagination: `serdser/success_response.go`, `serdser/error_response.go`, `restful/i18n/locale.go`, `pagination/parse.go`.

These relative paths are under `pkg/adapter/restful/gin/` unless a Core package is named.

**Environment-specific items not specified by this Go repository:** actual gateway URL, Identity login/refresh/token storage approach, allowed browser origins/CORS configuration, hosted app URL scheme, PSP callback page UI, feature flags/launch roles, and error copy/design assets. Obtain these from deployment/Identity teams; do not invent them.

**Document maintenance:** when routes, wire DTOs, permission strings, or the Checkout state machine change, update **both** [English](bnpl-frontend.en.md) and [Persian](bnpl-frontend.fa.md) versions in the same change.
