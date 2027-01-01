# BNPL Partner Checkout Integration — One Contract for All Merchants (English)

> **Audience:** Partner backend, frontend, QA and operations teams (Damz, Digikala and every other merchant).  
> **Language:** English · [فارسی](partner-checkout.md)  
> **Wire update (2026-12-07):** Phase 5 complete — Partner Checkout Session for online and POS; Hosted customer selection + OTP; direct `POST /checkout-decisions` **deleted**. After durable FC success the session enters `verify_pending`; fulfill only after Partner `POST .../verify`. Dual credit + Partner preference `PUT .../credit-kind` remain. External-ID delta: [changelog](../frontend/bnpl-frontend-external-ids-changelog.en.md).  
> **API base path:** `/api/v1`. Ask BNPL for actual Sandbox/Production origins, terminal credentials and Hosted Checkout URL.  
> **Related BNPL-owned UI guide:** [Frontend (EN)](../frontend/bnpl-frontend.en.md) / [فارسی](../frontend/bnpl-frontend.fa.md).  
> **Architecture / delivery:** [checkout-architecture.md](../architecture/checkout-architecture.md), [phase-5-checkout.md](../delivery/phase-5-checkout.md). Phase 6 Payment Link is a separate customer-JWT flow. It does not use Partner routes, terminal credentials, checkout OTP, or Partner Verify. See [customer integration](../frontend/bnpl-frontend.en.md#payment-link-authenticated-customer-checkout-and-browser-return); shared-environment acceptance remains open.

This is the **single partner integration contract**. Merchant origin ("internal" Damz vs "external" Digikala) does **not** select different APIs. All partner backends use terminal authentication and the same route family. What differs is **server-side Merchant/Outlet configuration** (including terminal `channel` for online vs POS). `offer_preparation_mode` is removed in Phase 5 — Decision/Offer are created only after the customer selects a credit kind on Hosted Checkout. Direct `POST /api/v1/checkout-decisions` is **deleted**; use Partner Checkout Session for online and POS.

## 1. Principles and responsibilities

1. **Merchant backend** makes `/api/v1/partner/**` calls with `X-Terminal-Id` and `X-API-Key`. It never exposes either secret in JavaScript/browser code.
2. **Merchant backend** may optionally record a **preferred** credit kind with Partner `PUT .../credit-kind` (Hosted UI default only). It does not restrict Hosted options and does not create an Offer.
3. **Merchant frontend** navigates the user to the exact opaque `checkout_url` returned by BNPL; it must not construct an alternative URL.
4. **BNPL Hosted Checkout frontend** calls public-token routes `/api/v1/checkout-sessions/{checkout_session_token}/**`, lets the customer `PUT .../selection`, uses SMS OTP for confirmation, and interacts with the payment provider only through redirect.
5. **Merchant backend** records acceptance with Partner `POST .../verify` while Inquiry shows `verify_pending`, then treats Inquiry `status=completed` as the fulfillable outcome. Neither browser return nor PSP redirects prove payment or authorize fulfillment.
6. Applying an order fulfillment transition on the merchant side must be **idempotent**.

The existing code's `InternalCheckoutSessionOrigin` is an internal domain distinction, **not** a second Partner HTTP integration. The current Partner Create uses the common external-partner hosted session origin.

## 2. Integration architecture

~~~text
Merchant Backend -- X-Terminal-Id / X-API-Key --> BNPL /api/v1/partner/
          |
          +-- POST /partner/checkout-sessions
          |    <-- cs_ token, checkout_url, evaluation_generation, purchase_channel
          |        (Create does NOT select a product and does NOT prepare offers)
          |
          +-- PUT /partner/checkout-sessions/{checkout_session_token}/credit-kind   (optional preference only)
          |    body: {credit_kind}
          |    <-- preferred_credit_kind; never bumps generation; never returns offer
          |
Merchant Frontend -- navigate to checkout_url --> BNPL Hosted Checkout
                                                   |
                                                   | GET  /checkout-sessions/{checkout_session_token}   (credit_options)
                                                   | PUT  .../selection                (Decision/Offer)
                                                   | POST .../otp-challenges
                                                   | POST .../confirm
                                                   | GET  .../confirmation-status
                                                   | GET  .../return  (UX only)
                                                   |
Merchant Backend -- GET Partner Inquiry -----------> BNPL  (poll until verify_pending)
Merchant Backend -- POST .../verify ---------------> BNPL  (merchant_order_id; then fulfill)
~~~

There are three distinct auth surfaces:

| Surface | Authentication | Consumer |
| --- | --- | --- |
| `/api/v1/partner/**` | Partner terminal ID / API key and persisted terminal permissions | Merchant backend |
| `/api/v1/merchant/outlets/{external_outlet_id}/terminal/**` | Trusted Gateway identity and merchant permissions | Authenticated Merchant management UI |
| `/api/v1/checkout-sessions/{checkout_session_token}/**` | Public checkout token and OTP where required; no Gateway identity JWT | BNPL Hosted Checkout UI |

The public `checkout_session_token` is a `cs_` prefix plus 64 hexadecimal characters, **not** the checkout session's internal UUID.

## 3. Merchant onboarding and one-time configuration

### 3.1 Provisioning a terminal

An authenticated Merchant management client, with gateway permission `bnpl:merchantterminals:manage:merchant`, may use:

| Method | Path | Behavior |
| --- | --- | --- |
| `POST` | `/api/v1/merchant/outlets/{external_outlet_id}/terminal` | Provision the outlet terminal and initial API key; requires `Idempotency-Key` and JSON `{"purchase_channel":"online"}` or `{"purchase_channel":"pos"}` (no default) |
| `GET` | `/api/v1/merchant/outlets/{external_outlet_id}/terminal` | Return a terminal metadata array **without** plaintext keys |
| `POST` | `/api/v1/merchant/outlets/{external_outlet_id}/terminal/credentials/rotate` | Issue a new key, optionally grace-period the previous key |
| `POST` | `/api/v1/merchant/outlets/{external_outlet_id}/terminal/credentials/{credential_id}/retire` | Retire a previous credential |

Each authorized outlet has at most one terminal. `terminal_id` is a positive decimal identifier; treat it as a **string in JS** to avoid losing precision. `api_key` is confidential and has the `bnpl_…` prefix. It is returned upon Provision/Rotate and eligible idempotent replay during the limited replay window. `GET` never returns it. Store it in a secret-management system immediately; a lost credential requires rotation once the replay window has passed.

Terminal permissions are assigned server-side when provisioning and checked on every request. An API key is **not** a JWT and does not encode permissions.

| Persisted terminal permission | Operations |
| --- | --- |
| `bnpl:checkoutsessions:create:merchant` (`CheckoutSessionsCreateMerchant`) | Create, Select credit kind (`PUT .../credit-kind`), Verify (`POST .../verify`), and Cancel sessions |
| `bnpl:checkoutsessions:read:merchant` | Partner Inquiry |
| `bnpl:checkoutreturndestinations:manage:merchant` | Return Destination configuration |

An authenticated key can still return `403` if its terminal lacks an assigned permission.

### 3.2 Partner authentication headers

Every Partner API request requires:

~~~http
X-Terminal-Id: 4829174650293817
X-API-Key: bnpl_<secret>
~~~

These routes **do not** use `X-Auth-Subject-Id`, `X-Auth-Tenant-Id`, `X-Auth-Context-Id`, `X-Auth-Permissions` or an end-user JWT as merchant authorization. Merchant identity and permissions are resolved from the authenticated terminal on the backend.

`X-Trace-Id`, `X-Request-Id`, and `X-Correlation-Id` are optional correlation headers and do not grant privileges. Use HTTPS from a controlled backend, never a browser.

### 3.3 Register a Return Destination

~~~http
PUT /api/v1/partner/return-destinations/{return_destination_name}
Content-Type: application/json
X-Terminal-Id: ...
X-API-Key: ...
~~~

~~~json
{
  "return_url": "https://shop.example/checkout/bnpl/return",
  "enabled": true
}
~~~

The symbolic `return_destination_name` must match `^[a-z0-9]+(-[a-z0-9]+)*$`, length 1–64 (e.g., `default` or `digikala-web`). Checkout Create sends **this name**, not a free-form return URL. The URL must be absolute and valid without embedded user credentials, query strings or fragments; use HTTPS in production. The optional `enabled` field preserves its previous value when omitted (defaults to `true` on the first insert). A successful upsert returns `200` with `data.return_destination_name`, `return_url` and `enabled`.

### 3.4 Online Store and branch configuration

Every Partner Create refers to a registered `external_outlet_id` belonging to the authenticated merchant. BNPL resolves the online merchant branch, its policies, and eligibility. Do **not** send free-form `external_merchant_id` or `external_outlet_id` (BNPL resolves them from the store mapping).

`offer_preparation_mode` is **removed** in Phase 5. Do not send it on Create.

## 4. Partner backend endpoint index

| Method | Path | Terminal permission |
| --- | --- | --- |
| `POST` | `/api/v1/partner/checkout-sessions` | `bnpl:checkoutsessions:create:merchant` |
| `PUT` | `/api/v1/partner/checkout-sessions/{checkout_session_token}/credit-kind` | `bnpl:checkoutsessions:create:merchant` |
| `GET` | `/api/v1/partner/checkout-sessions/{checkout_session_token}` | `bnpl:checkoutsessions:read:merchant` |
| `POST` | `/api/v1/partner/checkout-sessions/{checkout_session_token}/verify` | `bnpl:checkoutsessions:create:merchant` |
| `POST` | `/api/v1/partner/checkout-sessions/{checkout_session_token}/cancel` | `bnpl:checkoutsessions:create:merchant` |
| `PUT` | `/api/v1/partner/return-destinations/{return_destination_name}` | `bnpl:checkoutreturndestinations:manage:merchant` |

These are the **only** public Partner checkout integration endpoints in this route family. Browser-only token endpoints are listed in section 8. Admin merchant credit-kind configuration uses authenticated admin routes (section 5.7), **not** terminal credentials. There is **no** Partner webhook-destination API.

## 5. Create a Checkout Session

~~~http
POST /api/v1/partner/checkout-sessions
Content-Type: application/json
X-Terminal-Id: ...
X-API-Key: ...
~~~

~~~json
{
  "external_outlet_id": "6e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c",
  "merchant_order_id": "ORDER-1001",
  "idempotency_key": "ORDER-1001-ATTEMPT-1",
  "customer_reference": "CUSTOMER-12345",
  "customer_phone_number": "+989121234567",
  "return_destination_name": "default",
  "merchant_state": "CART-1001",
  "requested_amount_minor": 120000000,
  "currency": "IRR"
}
~~~

| Field | Contract |
| --- | --- |
| `external_outlet_id` | Required; UUID registered for this merchant |
| `merchant_order_id` | Required merchant order reference; max 256 characters |
| `idempotency_key` | Optional; max 256; defaults to `merchant_order_id` when omitted. Recommend supplying it explicitly |
| `customer_reference` | Optional, max 256; merchant-only correlation, **not** customer identity |
| `customer_phone_number` | Required, max 32; canonicalized/validated for merchant jurisdiction |
| `return_destination_name` | Required pre-registered, enabled symbolic destination name |
| `merchant_state` | Optional, max 256; non-sensitive opaque merchant correlation |
| `requested_amount_minor` | Required positive integer in minor units |
| `currency` | Required wire enum `IRR` / `EUR` / `USD` |

**Create does not accept or select `credit_kind`.** Partner may optionally store a preference; the customer selects from Hosted `credit_options[]`.

Do not send `external_merchant_id`, `identity_subject_id`, `offer_preparation_mode`, or an arbitrary return URL.

**HTTP:** `201` new checkout; `200` idempotent replay.

~~~json
{
  "data": {
    "checkout_session_token": "cs_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
    "status": "open",
    "checkout_url": "https://checkout.example/checkout/cs_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
    "evaluation_generation": 1,
    "expires_at": "2026-11-04T13:00:00Z",
    "purchase_channel": "online"
  },
  "meta": {
    "status": "success",
    "code": "CHECKOUT_SESSION_CREATED",
    "http_status_code": 201
  }
}
~~~

### Hosted credit options

Create returns only the session token, URL, status, generation, expiry and `purchase_channel`; it does not return an Offer or a credit-options list. The customer reads `credit_options[]` from Hosted GET.

## 5.5 Optional Partner credit-kind preference

~~~http
PUT /api/v1/partner/checkout-sessions/{checkout_session_token}/credit-kind
Content-Type: application/json
X-Terminal-Id: ...
X-API-Key: ...
~~~

Permission: `bnpl:checkoutsessions:create:merchant`.

~~~json
{"credit_kind":"pay_next_month"}
~~~

Success `200`:

~~~json
{
  "data": {
    "checkout_session_token": "cs_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
    "status": "open",
    "preferred_credit_kind": "pay_next_month",
    "evaluation_generation": 1,
    "expires_at": "2026-11-04T13:00:00Z"
  }
}
~~~

The PUT only records a preference; it never advances the evaluation generation or creates an Offer. A preference stored after customer selection does not affect the evaluation. It is optional: navigate to the existing `checkout_url` with or without it.

## 6. Customer selection and product gates

Phase 5 removed `offer_preparation_mode`, `on_create`, `on_start` and Hosted `POST .../start`. Actual customer selection is Hosted `PUT .../selection` with the observed generation; OTP has a separate endpoint. Legacy Admin credit-kind routes are removed. Merchant readiness uses the existing Financing Plan and Purchase Channel Eligibility gates, not a per-kind toggle. Partner Terminal credentials do not call management APIs. See [merchant enablement](../frontend/merchant-bnpl-enablement.fa.md) and the [Hosted contract](../frontend/bnpl-frontend.en.md).

## 7. BNPL-owned Hosted Checkout flow — for coordination only

Merchant **backend** must **not** call these methods (except Partner Create / Select / Inquiry / Verify / Cancel). The merchant **storefront** selects the credit product via Partner PUT, then navigates to `checkout_url`. BNPL-owned Hosted UI calls:

| Method | Path | Behavior |
| --- | --- | --- |
| `GET` | `/api/v1/checkout-sessions/{checkout_session_token}` | Read session, masked verification destination, optional safe Offer; no side effects |
| `PUT` | `/api/v1/checkout-sessions/{checkout_session_token}/selection` | Customer selection prepares the Offer; **does not send SMS** |
| `POST` | `/api/v1/checkout-sessions/{checkout_session_token}/otp-challenges` | Request SMS OTP for the Offer's `evaluation_generation` |
| `POST` | `/api/v1/checkout-sessions/{checkout_session_token}/confirm` | Verify OTP and confirm purchase |
| `GET` | `/api/v1/checkout-sessions/{checkout_session_token}/confirmation-status` | Read-only pending/uncertain Confirm status |
| `GET` | `/api/v1/checkout-sessions/{checkout_session_token}/return` | Browser `302` to registered merchant destination; UX only |
| `POST` | `/api/v1/checkout-sessions/{checkout_session_token}/cancel` | Customer token cancellation if state permits |

1. GET returns `status`, `merchant.display_name`, `amount_minor`, `currency`, `evaluation_generation`, optional `preferred_credit_kind`, `default_credit_kind`, `selected_credit_kind`, `credit_options[]`, optional privacy-safe `offer`, masked OTP destination and `expires_at`. GET never issues OTP, creates Decisions, or calls FC. Hosted GET cannot change credit kind.
2. Selection requires `PUT .../selection` with `{"credit_kind":"pay_in_installments","expected_evaluation_generation":N}`. The customer chooses an available kind; Partner credit-kind is only a preference. **It does not send OTP.**
3. OTP requires `{"expected_evaluation_generation":N}`, returns `otp_sent`, `otp_expires_at?`, `otp_next_issue_at?` and `otp_availability?`. Current valid challenges can be replayed without another SMS. Respect cooldown/lockouts.
4. CONFIRM requires `{"expected_evaluation_generation":N,"otp_code":"123456"}`. A changed or stale Offer may return `reconfirm_required=true` and a new generation. The user must see/reaccept refreshed terms and obtain a new OTP.
5. `payment_required=true` with a `redirect_url` indicates further customer payment navigation, **not payment success**. `confirming`/`processing` are pending states, not safe fulfillment. Durable FC success moves the session to `verify_pending` for merchant Verify.
6. On ambiguous Confirm, the read-only `confirmation-status` returns `confirmation_status`, `next_action` and retry hints; it does not create another payment or return a payment URL.

The `confirmation_status` values currently include `not_started`, `processing`, `payment_action_required`, `payment_processing`, `reconfirm_required`, `retry_available`, `completed`, `needs_attention`, `canceled`, `expired` and `unavailable`. Hosted `completed` still does **not** authorize merchant fulfillment; Partner Verify does.

**Browser Return:** `GET /api/v1/checkout-sessions/{checkout_session_token}/return` redirects to the pre-registered merchant URL with `checkout_session_token` and optional opaque `state`. This handoff is **UX only**. Query strings must not be interpreted as payment result, verification, or fulfillment authority, and must not select a new destination. The merchant page should show pending and ask its backend to Inquire and, when `verify_pending`, call Verify.

## 8. Partner Inquiry: the authoritative Merchant API

~~~http
GET /api/v1/partner/checkout-sessions/{checkout_session_token}
X-Terminal-Id: ...
X-API-Key: ...
~~~

`200` `data` (shape depends on status):

~~~json
{
  "checkout_session_token": "cs_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
  "merchant_order_id": "ORDER-1001",
  "status": "verify_pending",
  "amount_minor": 120000000,
  "currency": "IRR",
  "verification_deadline_at": "2026-11-04T13:33:00Z"
}
~~~

When `status=completed`, Inquiry returns `verified_at` instead of `verification_deadline_at`. Inquiry is **read-only**: it may project a past-deadline `open` session as `expired` without mutating the stored record. Another merchant's session is reported as `404`, protecting ownership from enumeration.

Before order fulfillment, compare **all of**: `checkout_session_token`, `merchant_order_id`, `amount_minor`, `currency` and `status=completed` to the order persisted by your backend. Fulfillment must be idempotent. Prefer calling Partner Verify first when Inquiry shows `verify_pending`.

| Session `status` | Meaning | Fulfill? |
| --- | --- | --- |
| `open` | Checkout may proceed; Offer may not yet be prepared | No |
| `confirming` | Customer confirmation / setup in progress | No |
| `processing` | Authoritative payment outcome pending | No |
| `verify_pending` | Durable FC success recorded; merchant must Verify before deadline | No — call Verify |
| `completed` | Merchant accepted the checkout within the verify window | **Yes, after matching** |
| `cancellation_pending` | Verify window elapsed (or cancellation in progress); not fulfillable | No |
| `canceled` | Customer or merchant canceled | No |
| `expired` | Checkout deadline passed | No |
| `unavailable` | No eligible/available financing | No |

There is no merchant-facing `failed` or `completed` CheckoutSession status for Partner fulfillment. A retryable payment failure may return the session to `open`; neither `confirming`, `processing`, nor `verify_pending` is a generally cancellable fulfillable state.

## 9. Cancel by Merchant

~~~http
POST /api/v1/partner/checkout-sessions/{checkout_session_token}/cancel
X-Terminal-Id: ...
X-API-Key: ...
~~~

On permitted cancellation, `200` and `data` includes `checkout_session_token`, `status=canceled` and `return_url`. Already-canceled replay is idempotent. Cancellation of `confirming`, `processing`, or `verify_pending` may return `409` because the financial outcome is still uncertain or already settled pending merchant Verify; `completed`, `cancellation_pending`, `expired` and `unavailable` are not cancellable via this Partner path. On conflict, inquire rather than assuming the payment was canceled.

## 10. Merchant Verify — explicit acceptance after FC success

After BNPL records durable Financial Core success, the session enters `verify_pending` and stores `verification_deadline_at`. The merchant backend must call Verify within that window. Browser return remains UX only and never replaces this call.

~~~http
POST /api/v1/partner/checkout-sessions/{checkout_session_token}/verify
Content-Type: application/json
X-Terminal-Id: ...
X-API-Key: ...
~~~

Permission: `bnpl:checkoutsessions:create:merchant` (`CheckoutSessionsCreateMerchant`).

~~~json
{
  "merchant_order_id": "ORDER-1001"
}
~~~

Success `200`:

~~~json
{
  "data": {
    "checkout_session_token": "cs_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
    "merchant_order_id": "ORDER-1001",
    "status": "completed",
    "verified_at": "2026-11-04T13:05:12Z"
  }
}
~~~

| Rule | Contract |
| --- | --- |
| Window | **30 minutes** from durable FC success, policy `checkout_merchant_verification/v1` |
| Deadline source | Stored `verification_deadline_at` on the session (Inquiry returns it while `verify_pending`) |
| Body | Required `merchant_order_id` must match the checkout; max 256 characters |
| Idempotency | Repeating Verify for an already `completed` session owned by the same merchant with a matching `merchant_order_id` returns the stored receipt |
| Wrong order / wrong status | Conflict — Inquire and do not fulfill |
| Past deadline | Conflict (`verification_deadline_passed`) — session is (or will become) `cancellation_pending` |

### Verification timeout job

Scheduled task `checkout_verification_expiry` (interval ~`1m`, env `TASK_CHECKOUT_VERIFICATION_EXPIRY_*`) claims due `verify_pending` rows using the **stored** `verification_deadline_at` and moves them to `cancellation_pending` **without** refunding the customer or releasing credit exposure. Authoritative financial compensation is deferred; this state may remain unresolved. Merchants must not fulfill after the verify window elapses.

## 11. Idempotency, errors, and recovery

- `idempotency_key` for **Partner Checkout Create** is a **JSON body field**, not the `Idempotency-Key` HTTP header used to Provision/Rotate the merchant terminal.
- If Create times out, **retry the same input with the same key**; do not generate a new checkout immediately.
- Reusing a key with different order/online store, amount, currency or customer phone is a conflict. BNPL compares canonicalized customer phone.
- After terminal `canceled`/`expired`/`unavailable`/`cancellation_pending`, a genuinely new checkout attempt needs a **new** key. An already `completed` order must not produce a duplicate checkout.
- A newly chosen key does not authorize concurrent active CheckoutSessions for the same `merchant_order_id`. Inquire into the previous session first.
- Treat browser return query parameters as untrusted UX input; they are never an authoritative verify or fulfill signal.

### Error envelope

Errors are **not** nested inside `data/meta`:

~~~json
{
  "code": "VALIDATION_FAILED",
  "message": "Localized error description.",
  "trace_id": "a1b2c3d4-e5f6-4890-abcd-ef1234567890",
  "details": {
    "fields": ["customer_phone_number"],
    "violations": [
      {"code": "REQUIRED", "message": "Customer phone is required", "fields": ["customer_phone_number"]}
    ]
  }
}
~~~

`message` and `details.violations[].message` are localized and not stable machine conditions. Inspect HTTP status, canonical `code`, and violation fields instead. Success uses `{data,meta}` with stable `meta.code` and canonical `meta.status=success`.

| HTTP | Appropriate merchant action |
| --- | --- |
| `400` | Fix malformed input; changed operation should use new idempotency identity |
| `401` | Check terminal ID / API key and credential status |
| `403` | Check merchant ownership, branch eligibility, and stored terminal permissions |
| `404` on Inquiry | Unknown or foreign checkout session |
| `409` | Idempotency/state conflict; inquire before retrying |
| `422` in Hosted UI | OTP/validation issue; hosted client should follow cooldown/reconfirm instructions |
| `429` | Respect rate limiting and retry hints |
| `502` / `503` / `5xx` / timeout | Bounded backoff; replay exact same key, inquire when outcome is ambiguous |

### Partner QA scenarios

| Scenario | Expected behavior |
| --- | --- |
| Same Create body + idempotency key twice | `201` then `200`; same checkout token |
| Same key but changed amount / store / phone | Conflict, no second checkout |
| Create and optional preference | Neither prepares an Offer |
| No Partner preference | Hosted customer selects from available options |
| Same preference retry | Succeeds without advancing generation |
| Hosted selection with stale generation | Conflict; refresh generation and retry |
| Hosted GET | No OTP or Decision creation |
| Hosted SELECTION | Offer only; **no SMS** |
| Hosted OTP replay during valid challenge | Controlled/idempotent; no unlimited SMS |
| Hosted Confirm with invalid/stale generation | Denied or reconfirm; no unapproved purchase |
| Ambiguous Confirm | Read-only status poll, no automatic double confirmation |
| Inquiry shows `verify_pending` | Merchant calls Verify with matching `merchant_order_id` |
| Verify twice with same order id | Idempotent `completed` receipt |
| Verify after deadline | Conflict; session moves/stays `cancellation_pending`; do not fulfill |
| Browser Return alone | Merchant shows pending, Inquires, then Verifies — never fulfills from redirect |
| Merchant Cancel races with Confirm | Conflict possible; inquire and await authoritative outcome |
| Inquiry of another merchant's token | `404` |
| New key for a verified order | No new checkout |
| Checkout deadline passes in open state | `expired`, not fulfilled |

## 12. Integration example (Merchant Backend only)

~~~bash
# BNPL_API_BASE is an origin, e.g. https://api.example
curl -sS -X PUT "$BNPL_API_BASE/api/v1/partner/return-destinations/default" \
  -H "X-Terminal-Id: $TERMINAL_ID" \
  -H "X-API-Key: $API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"return_url":"https://shop.example/checkout/bnpl/return","enabled":true}'

curl -sS -X POST "$BNPL_API_BASE/api/v1/partner/checkout-sessions" \
  -H "X-Terminal-Id: $TERMINAL_ID" \
  -H "X-API-Key: $API_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "external_outlet_id":"6e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c",
    "merchant_order_id":"ORDER-1001",
    "idempotency_key":"ORDER-1001-ATTEMPT-1",
    "customer_phone_number":"+989121234567",
    "return_destination_name":"default",
    "requested_amount_minor":120000000,
    "currency":"IRR"
  }'

# After Hosted payment and Inquiry status=verify_pending:
curl -sS -X POST "$BNPL_API_BASE/api/v1/partner/checkout-sessions/$CHECKOUT_SESSION_TOKEN/verify" \
  -H "X-Terminal-Id: $TERMINAL_ID" \
  -H "X-API-Key: $API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"merchant_order_id":"ORDER-1001"}'

curl -sS "$BNPL_API_BASE/api/v1/partner/checkout-sessions/$CHECKOUT_SESSION_TOKEN" \
  -H "X-Terminal-Id: $TERMINAL_ID" \
  -H "X-API-Key: $API_KEY"
~~~

The merchant frontend performs only:

~~~javascript
window.location.assign(checkout_url); // never reconstruct BNPL's URL
~~~

After return it requests the result from its own backend, not from a guessed status parameter. The backend Inquires and Verifies; the browser redirect alone never fulfills.

## 13. Release checklist for Merchant teams

**Merchant Backend**
- [ ] Terminal ID and API key stored securely; HTTPS and required permissions in place.
- [ ] `external_outlet_id` and Return Destination provisioned.
- [ ] Customer phone comes from the actual order; `customer_reference` is not treated as identity.
- [ ] Create and optional preference never prepare an Offer.
- [ ] Hosted UI presents `credit_options[]` and selects using `expected_evaluation_generation`.
- [ ] Hosted redirect uses the returned URL; Partner preference is optional.
- [ ] Order ID, create idempotency key, checkout token, evaluation generation, selected kind, amount and currency are durably stored.
- [ ] Only Partner Verify (and Inquiry `completed`) can authorize fulfillment; browser return is UX only.
- [ ] Verify is called while Inquiry shows `verify_pending`, within `verification_deadline_at`, with matching `merchant_order_id`.
- [ ] Verify timeout / `cancellation_pending` is treated as non-fulfillable; retries do not invent success.
- [ ] HTTP timeouts, conflicts, cancellation during Confirm, and session expiration are tested.

**Merchant Frontend**
- [ ] Receives and navigates opaque `checkout_url`, without terminal secrets.
- [ ] Shows pending after Browser Return until merchant backend verifies the order.

**BNPL Hosted UI**
- [ ] Knows that SELECTION does not send OTP.
- [ ] Uses `evaluation_generation` when requesting OTP and confirming.
- [ ] Requires fresh consent/OTP after `reconfirm_required`.
- [ ] Polls `confirmation-status` on ambiguous Confirm without creating additional financial requests.

## 14. Environment handoff and implementation reference

Request from BNPL per environment: API Gateway origin, Hosted Checkout origin, Terminal ID/secure API Key issuance, registered `external_outlet_id` and terminal purchase channel, Return Destination, safe testing OTP/checkout data, the 30-minute merchant verify window (`checkout_merchant_verification/v1`), and merchant-safe response handling.

Backend code reference map:

| Responsibility | Source |
| --- | --- |
| Auth groups, routes | `pkg/adapter/restful/gin/routes/register.go`; `checkoutsessionrs/resource.go` |
| Partner terminal authentication and permissions | `middleware/partner_terminal_auth.go`; `merchantterminaluc/authenticate.go`; `merchantterminal/permissions.go` |
| Terminal lifecycle | `merchantterminalrs/resource.go`; `merchantterminaluc/provision.go` |
| Create | `checkoutsessionrs/create_partner.go`; `checkoutsessionrs/serdser.go` |
| Select credit kind (PUT) | `checkoutsessionrs/select_credit_kind.go`; `checkoutsessionuc/partner_select_credit_kind.go` |
| Offer timing after selection | `checkoutsessionuc/select_selection.go` |
| Merchant eligibility | `merchanteligibilityrs/resource.go` |
| Hosted GET/SELECTION/OTP/CONFIRM | `checkoutsessionrs/get_hosted_external.go`; `checkoutsessionrs/select_selection.go`; `checkoutsessionrs/request_hosted_external_otp.go`; `checkoutsessionrs/confirm_hosted_external.go` |
| Inquiry / cancellation | `checkoutsessionuc/get_partner_status.go`; `checkoutsessionrs/cancel.go` |
| Merchant Verify | `checkoutsessionrs/verify_by_merchant.go`; `checkoutsessionuc/verify_by_merchant.go`; `policy/checkoutverification/v1` |
| Verification expiry job | `task/jobs/checkoutsession/verification_expiry.go`; `checkoutsessionuc/expire_pending_merchant_verifications.go` |
| Error / success envelope | `pkg/adapter/restful/gin/serdser/error_response.go`; `success_response.go` |

Most paths shown without the root directory begin under `pkg/core/` or `pkg/adapter/` according to their package name.

**Documentation maintenance:** Keep [English](partner-checkout.en.md) and [Persian](partner-checkout.md) synchronized for every change to routes, DTOs, permissions, verification window or state transitions. **Do not create separate Internal vs External Partner guides.**
