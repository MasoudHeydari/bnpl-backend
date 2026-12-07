# Payment Link architecture (Phase 6)

**Status:** Phase 6 implementation **COMPLETE**. Do **not** start Phase 7 without
an explicit instruction. No production release yet.

Persian summary: [`payment-link.fa.md`](payment-link.fa.md).

Audit (locked Q&A): [`payment-link-phase6-audit.md`](payment-link-phase6-audit.md).

Delivery: [`../delivery/phase-6-payment-links.md`](../delivery/phase-6-payment-links.md).

## Locked decisions (Q1–Q4)

| # | Topic | Locked |
| --- | --- | --- |
| Q1 | Auto-complete after FC success | **B** — status `completed` + `completion_method=automatic`; no `verify_pending` / fake merchant verify |
| Q2 | Presence binding | **B** — stable Merchant Presence identity (`external_presence_id`), projected locally |
| Q3 | Merchant completion visibility | **A+B** — Kafka/outbox lifecycle events + `GET /merchant/sales?purchase_channel=payment_link` |
| Q4 | Customer API shape | **A** — `/api/v1/payment/links/{token}/...` with normal BNPL JWT; no checkout OTP |

## Architecture

Payment Link is a **BNPL domain** capability. It issues show-once public tokens
bound to a merchant outlet presence, then reuses the Phase 5 Checkout Session
engine with `purchase_channel` frozen as `payment_link` from the server/link
layer (never from the client body).

```text
Merchant panel ──manage──► merchant_payment_links (versioned)
        │
        ▼ public_token (show-once)
Customer browser ──GET resolve──► display (no credit facts)
        │
        ▼ JWT login (no checkout OTP)
POST .../checkout/sessions ──► Checkout Session (purchase_channel=payment_link)
        │
        ▼ selection + confirm (Phase 5 UCs)
Contract payment_pending ──► FC CreatePayment
        │
        ▼ durable FC success
ApplyPaymentSucceeded ──► MarkCompletedAutomatic (no merchant verify)
```

Key packages:

- `merchantpaymentlinkuc` — create / list / get / rotate / revoke / history / public resolve
- `checkoutsessionuc.CreateFromPaymentLink` + payment-link session getters/select/confirm
- HTTP: `merchantpaymentlinkrs`, `paymentlinkrs`
- Repo: `merchant_payment_links` self-referencing versions (active / retiring / retired / revoked)

## Lifecycle

| Status | Meaning |
| --- | --- |
| `active` | Current usable token version |
| `retiring` | Previous version still valid until `valid_until` (grace) |
| `retired` | Grace elapsed; token no longer resolves |
| `revoked` | Entire root chain revoked; tokens 404 |

Happy-path checkout (payment link):

```text
open → confirming → processing → completed (automatic)
```

Online/POS still use `verify_pending` → `verified_by_merchant`. Payment-link
sessions must **not** enter that path after FC success.

## Rotation

Mirrors terminal credential rotation:

- `Idempotency-Key` required on create/rotate
- Effective grace fingerprint: same key + different grace → **409**
- Single transaction + row locks; new version `active`, previous `retiring`
- Plaintext `public_token` is **show-once** (create/rotate response or idempotent replay window only)
- Default grace from config (suggested **3600s**); `grace_period_seconds=0` retires immediately
- Public resolve accepts `active` and `retiring` within grace; revoked/expired → 404

## Security

- No terminal / API key and no merchant phone on the customer path
- Gateway AuthContext + permissions for merchant management:
  - `bnpl:merchantpaymentlinks:read:merchant`
  - `bnpl:merchantpaymentlinks:manage:merchant`
- Customer APIs use normal BNPL JWT (`x-auth-subject-id` / mobile per AGENTS.md)
- Resolve returns merchant/presence **display** only — never credit/spendable secrets
- `purchase_channel` is server-frozen; client cannot forge channel
- Fail-closed on missing/invalid presence, merchant admission, or unusable token

## Merchant integration notes

1. Create link: `POST /api/v1/merchant/payment/links` with `external_outlet_id` +
   `external_presence_id` and `Idempotency-Key`. Store `public_token` immediately.
2. Share the public URL that embeds the token (frontend owns URL shape).
3. List/get/history never return plaintext token; rotate/revoke as needed.
4. Observe completions via Kafka checkout lifecycle events and/or
   `GET /api/v1/merchant/sales?purchase_channel=payment_link` (SQL-filtered;
   page totals are correct).

## Frontend integration notes

1. Unauthenticated landing: `GET /api/v1/payment/links/{token}` for display.
2. Customer logs in with normal BNPL auth (no OTP step for payment-link checkout).
3. `POST /api/v1/payment/links/{token}/checkout/sessions` with amount +
   `Idempotency-Key`.
4. Reuse Hosted selection/confirm under the payment-link nested session routes
   (`GET` session, `PUT` selection, `POST` confirm).
5. After FC redirect/result, poll session status until `completed` /
   `unavailable` / terminal failure — do not invent a merchant-verify UI.

## Known limitations

- No production release / dual-read / backfill.
- Full HTTP load goals (credit import 1k batch; sustained 10k/30k rpm) are **not**
  proven for payment-link resolve; only a minimal harness exists under
  `scripts/test/payment-link-load/`. Policy Maker load remains the only heavy
  rpm suite (`scripts/test/policy-maker-load/`).
- Public resolve rate limiting is productized via `cache.Cache.Increment`
  (ADR 0010) under `usecases.merchant_payment_link.resolve_rate_limit`:
  - Primary bucket: SHA-256 fingerprint of the public token (raw token never
    appears in Redis keys).
  - Optional secondary bucket: Envoy-injected
    `x-internal-payment-link-client-ip` only when
    `x-internal-payment-link-proxy-proof` matches the configured secret
    (never trust forgeable `X-Forwarded-For` alone).
  - Redis unavailable with `CACHE_PROVIDER=redis` → fail closed (`503`).
  - `CACHE_PROVIDER=noop` cannot enforce counters; production startup rejects
    enabled+noop, and ResolvePublic also fails closed (`503`) when enabled
    against a non-enforcing cache.
  - Over limit → `TOO_MANY_REQUESTS` / HTTP 429 with `retry_after_seconds`.
  - Abuse SLO targets (rpm ceilings vs product traffic) are still operational
    tuning, not a proven capacity number.
