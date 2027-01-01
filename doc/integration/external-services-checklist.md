# External services checklist (Phases 1–6)

Persian: [`external-services-checklist.fa.md`](external-services-checklist.fa.md).

Production-oriented view of Identity, Merchant Service, Customer Reference (CRS),
Financial Core (FC), Gateway, Notification, Credit Assessment, and Frontend.
**Fail-closed** means BNPL refuses to create or mutate business state when the
dependency is missing, malformed, or unavailable (unless a documented noop is
intentionally selected for non-prod).

## Gap classification

| Class | Meaning |
| --- | --- |
| **BNPL-fixable** | Wiring, validation, adapters, or docs BNPL owns |
| **External-team** | Upstream RPC/topic/permission not shipped or not granted yet |
| **Ops** | Prod panel / secrets / route grants / cutover |

---

## Summary matrix

| Team / service | Capability | Proto / API | BNPL status | Prod activation | Fail-closed |
| --- | --- | --- | --- | --- | --- |
| Identity (JWT path) | Subject + claims | Gateway `x-auth-*` | Live | Real issuer + Gateway | Missing/malformed → 401/403 |
| Identity Organization | Org ref for BusinessPartner | `organization.proto` (proposed) | **noop** client | Switch to `grpc` when Identity ships | Noop/non-OK → no partner create |
| Merchant Reference | Merchant/outlet/presence | Merchant Reference proto + lifecycle Kafka | Projection + Phase 3–6 | `EXTERNAL_MERCHANT_PROVIDER=grpc` + mTLS + topics | Unknown outlet/presence → deny admission / PL create |
| Customer Reference (CRS) | Resolve trusted Subject for credit and Payment Link; resolve merchant-asserted phone for Hosted checkout | CRS gRPC | Wired; noop banned in prod | `EXTERNAL_CUSTOMER_PROVIDER=grpc` | No valid current evidence → no new credit or Payment Link commitment |
| Financial Core payments | Payment create/result/activation | FC payment contracts | Wired | `EXTERNAL_FINANCIAL_CORE_PROVIDER=grpc` | No durable success → no activation / auto-complete |
| Financial Core settlement | Merchant commission payout | Proposed MerchantSettlement RPC | Adapter + **noop** default | `merchant_settlement.provider=grpc` when FC ships | Noop reports unsupported (no fake payout) |
| Credit assessment | External risk / limit hints | Assessment gRPC | Wired; noop banned in prod | Real provider | Errors fail closed per UC |
| Notification / SMS | OTP + reminders | Notification gRPC / bot channels | Wired; noop banned in prod | Real provider | OTP/reminder dispatch fails closed |
| Gateway | Auth boundary + permissions | Envoy → `x-auth-*` | Required | Prod grants for `bnpl:*` | 401/403; BNPL does not invent identity |
| Frontend | Hosted + payment-link UX | REST swagger | Contracts ready | FE deploy aligned | Honor server status; no browser FC truth |

---

## 1) Identity — JWT / subject (Gateway-injected)

**Capability:** Authenticated customer/merchant subject identity and permissions.

**Proto / API:** Not a BNPL→Identity RPC per request. Gateway validates JWT and
injects:

- `x-auth-subject-id`
- `x-auth-tenant-id` / `x-auth-context-id`
- `x-auth-permissions`
The gateway strips the legacy mobile header and does not project a JWT mobile claim.

**Sample Gateway-to-private-BNPL headers (merchant management):**

```http
x-auth-subject-id: <authenticated actor subject from Identity Service>
x-auth-tenant-id: <uuid>
x-auth-context-id: <uuid>
x-auth-permissions: bnpl:merchantpaymentlinks:manage:merchant
x-auth-merchant-id: <commercial merchant UUID from the trusted Workspace Resolver>
x-auth-outlet-scope: ALL_OUTLETS
x-auth-outlet-ids: []
Idempotency-Key: <caller key>
```

**Permission:** Catalog in `pkg/core/permission` (e.g.
`bnpl:merchantpaymentlinks:read|manage:merchant`,
`bnpl:checkoutsessions:start:self`, `bnpl:credit:allocations:manage:any`).

**Error semantics:** Missing/forged headers → 401/403. BNPL never trusts
caller-supplied headers as authoritative. The authenticated actor subject is not the Merchant Service commercial ID or an internal BNPL profile ID. The local and Hamravesh snapshots strip incoming workspace headers; deployed production still needs the authoritative Workspace Resolver and private upstream ingress.

**BNPL status:** Live across Phases 3–6 authenticated routes.

**Production activation:** Ops — Identity issuer + Gateway routes.

**Fail-closed:** Yes.

**Gaps:** Ops grants for new permission codes (**external/ops**).

---

## 2) Identity — Organization RPC (proposed)

**Capability:** Validate sponsoring organization before BusinessPartner persist.

**Proto / API:** `OrganizationService.GetOrganization` —
`proto/identity/organization/v1/organization.proto`  
Contract: `doc/integration/identity/organization-contract.md`.

**Sample request:**

```json
{ "organization_id": "8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c" }
```

**Sample response:**

```json
{
  "organization_id": "8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c",
  "display_name": "Acme Org",
  "status": "ACTIVE",
  "aggregate_version": 12
}
```

**Permission:** Private mTLS service credentials (not end-user JWT).

**Error semantics:** `NOT_FOUND` → resource not found; protocol/auth class →
blocked/internal; unavailable → `EXTERNAL_SERVICE_UNAVAILABLE`. Upstream
messages never copied.

**BNPL status:** Client + **noop** (every lookup blocked) until Identity ships.

**Production activation:** Keep `EXTERNAL_IDENTITY_ORGANIZATION_PROVIDER=noop`
until RPC is production-ready, then `grpc` + TLS materials. Noop is intentional
fail-closed for this **proposed** surface (unlike Merchant Reference).

**Fail-closed:** Yes — no BusinessPartner on non-OK / noop.

**Gaps:** **External-team** (RPC not shipped). BNPL wiring exists.

---

## 3) Merchant Service (Merchant and Outlet reference and lifecycle)

**Capability:** Merchant and Outlet commercial facts for admission, terminals, and
Payment Link binding (`external_outlet_id`; sales-surface capabilities belong to Outlet).

**Proto / API:** `doc/integration/merchant/contract/` (GetOutlet /
ListMerchantOutlets; upstream contract verification pending) + Kafka lifecycle topics when
`EXTERNAL_MERCHANT_PROVIDER=grpc`.

**Sample mental model (outlet presence):**

```json
{
  "outlet_id": "…",
  "presences": ["PHYSICAL", "VIRTUAL"],
  "aggregate_version": 5
}
```

**Permission:** Private mTLS gRPC.

**Error semantics:** Unavailable / blocked → deny admission and Payment Link
create. Noop clients return `merchant.ErrBlocked` (never fabricate).

**BNPL status:** Projection + Phase 3 participation HTTP; Payment Link issuance,
new checkout and final Contract admission validate exact Presence, outlet,
merchant, status and version. Public resolve uses local commercial facts. A
known newer inactive projection cannot be overwritten by stale ACTIVE evidence.
The Presence RPC, feed/freshness guarantees and exact-version semantics must be
confirmed with Merchant; PostgreSQL transactions provide local ordering only.
See [MERCHANT-002](../coordination/merchant/README.md#merchant-002).

**Production activation:** `EXTERNAL_MERCHANT_PROVIDER=grpc` with address,
timeouts, mTLS, Kafka topic subscription, gobreaker. **Production rejects
`noop`** (startup validation — BNPL-fixable gap closed 2026-12-07).

**Fail-closed:** Yes.

**Gaps:** **Ops/external** — live Merchant Reference + topic grants in prod.

---

## 4) Customer Reference Service (CRS)

**Capability:** Resolve a Customer from the verified Subject for credit APIs and
Payment Link checkout. `ResolveBySubject` supplies `external_customer_id`,
Customer status, and optional current verified national-code evidence. The
separate `ResolveByMobile` remains for the merchant-asserted Hosted phone flow.

**Proto / API:** CRS gRPC (`EXTERNAL_CUSTOMER_PROVIDER=grpc`).

**Contract:** [Customer Reference Proto](../../proto/customer/reference/v1/customer.proto)
and [Customer Identity Trust Contract](../credit-allocation.md#customer-identity-trust-contract).
BNPL does not call Identity directly for this evidence.

**Permission:** Private service credentials.

**Error semantics:** Inactive Customer or missing evidence cannot authorize a
new commitment; provider failures are not proof of missing evidence. Do not
log national codes or expose them to frontend callers. Existing Payment Link
financial operations and reconciliation keep their durable state.

**BNPL status:** Wired; identity boundaries documented in `AGENTS.md`.

**Production activation:** `grpc` only — **noop banned in production**.

**Fail-closed:** Yes.

**Gaps:** **Ops** — CRS endpoint + TLS in prod.

---

## 5) Financial Core — payments / activation

**Capability:** Sole financial truth for checkout payment creation/results,
activation, installment repayment.

**Proto / API:** `doc/integration/financial-core/*` payment/result contracts.
Browser return URLs are informational only.

**Sample (conceptual durable success):** FC payment result event / poll →
succeeded attempt → BNPL `ApplyPaymentSucceeded`. For
`purchase_channel=payment_link` → `MarkCompletedAutomatic`.

**Permission:** Private FC credentials.

**Error semantics:** Timeout ≠ terminal success; duplicates idempotent; late
success after cancel → recoverable amount paths (Phase 4).

**BNPL status:** Wired Phases 4–6. Link invalidation blocks a new commitment but
does not suppress authoritative outcomes, authorized operation recovery,
repayment or settlement for an existing commitment. Prove this in both
initial-payment and merchant-funded flows. Actual FC capabilities and Ledger
evidence are still pending; see [FC-001](../coordination/financial-core/README.md#fc-001)
and [FC-009](../coordination/financial-core/README.md#fc-009).

**Production activation:** `EXTERNAL_FINANCIAL_CORE_PROVIDER=grpc`, TLS,
`insecure=false`. **noop banned in production**.

**Fail-closed:** Yes — no activation / auto-complete without durable FC success.

**Gaps:** **Ops/external** — real FC endpoints + reconciliation health.

---

## 6) Financial Core — shared merchant settlement payout

**Contract:** Official Entitlement, MerchantSettlementReadiness, BusinessSettlement v1,
SettlementPositionLookup and SettlementPayoutStatus clients are wired in BNPL.
See [the shared contract](financial-core/merchant-settlement-contract.md).

**Lifecycle:** Recognize and pin destination → authoritative Position lookup →
activate only after confirmed absence → atomically bind scheduled installment
→ acceptance → read-only payout reconciliation. Failed/cancelled/reversed
allocations are never reused for replacement. No legacy payout worker fallback.

**Configuration:** FC-approved `EXTERNAL_FINANCIAL_CORE_SETTLEMENT_PROVIDER_CODE`
with real gRPC access and the existing scheduled settlement job. The Development
fake uses explicitly synthetic scenarios; it never proves live payment.

**Remaining external verification:** Listener registration for official reads,
workload authorization, routing code, and live FC integration. Unsupported
replacement/recovery writes remain unavailable.

---

## 7) Credit assessment

**Capability:** External assessment inputs for initial credit / risk policies.

**Proto / API:** Assessment gRPC provider.

**Permission:** Private credentials.

**BNPL status:** Provider wired; **noop banned in production**.

**Fail-closed:** Yes per use-case mapping.

**Gaps:** **Ops/external** — production assessment endpoint.

---

## 8) Notification / OTP / bots

**Capability:** Hosted OTP SMS; repayment reminders; optional Telegram/Bale.

**Proto / API:** Notification gRPC; bot messaging adapters.

**Permission:** Private credentials.

**BNPL status:** Wired; **noop banned in production** for notification provider.

**Fail-closed:** OTP confirm cannot succeed without verified OTP delivery path.

**Gaps:** **Ops** — prod SMS provider.

---

## 9) Gateway

**Capability:** Trusted auth boundary; strips client-forged auth; injects
workspace/permission headers. Public Resolve uses trusted client address/proof
and shared Redis counters in Production. Missing/invalid proof or unavailable
counter yields 503; over budget yields 429 with `Retry-After`. Protect direct
backend ingress and remove public/session tokens from access logs.

**API:** HTTP edge in front of BNPL.

**Sample:** see §1.

**BNPL status:** Required for authenticated Phase 5/6 routes; public payment-link
resolve is intentionally unauthenticated (only the exact one-segment GET).
Nested and token-only continuation routes keep customer auth; do not widen
the public exception. See [GATEWAY-004](../coordination/gateway/README.md#gateway-004).

**Production activation:** Routes + permission catalog grants (**ops**).

**Fail-closed:** Yes.

**Gaps:** **Ops** — grant new `bnpl:merchantpaymentlinks:*` (and related) codes.

---

## 10) Frontend

**Capability:** Merchant panel Payment Link management; customer payment-link
landing + Hosted selection/confirm; status polling after FC.

**API:** `gen/swagger` — tags **Merchant Payment Links**, **Payment Links**,
checkout. Guides: `doc/frontend/`.

**Sample public resolve:**

```http
GET /api/v1/payment-links/{payment_link_token}
```

```json
{
  "data": {
    "external_merchant_id": "…",
    "merchant_display_name": "…",
    "presence_display_name": "…",
    "purchase_channel": "payment_link",
    "link_status": "active"
  }
}
```

**Permission:** Customer JWT for nested checkout and session-token continuation;
merchant panel permissions and current outlet scope for management. From hosted
`/checkout/{checkout_session_token}`, use authenticated
`GET /api/v1/payment-links/checkout-sessions/{checkout_session_token}` and its
`/selection` and `/confirm` siblings as applicable. No checkout OTP.

**BNPL status:** Backend endpoint contracts exist; a deployed frontend browser
return/refresh and real FC acceptance have not been confirmed. Display the
frozen Offer/generation and recover the same owned session after source
invalidation. Use server completion only, without Merchant Verify for Payment
Link. See [FRONTEND-001](../coordination/frontend/README.md#frontend-001).

**Production activation:** FE release aligned with swagger (**ops/FE team**).

**Fail-closed:** FE must treat 404 resolve / non-completed status as server
truth; never assume payment success from redirect alone.

---

## BNPL-fixable vs external gaps (close snapshot)

| Gap | Class | Notes |
| --- | --- | --- |
| Merchant `noop` allowed in production | **BNPL — fixed** | Startup now rejects noop |
| Resolve rate limits + Redis | **Ops verification** | Production requires shared Redis, trusted proxy and private ingress; production thresholds and multi-replica HTTP/soak not verified |
| Identity Organization RPC | **External** | Keep noop until shipped |
| FC MerchantSettlement RPC | **External** | Keep payout noop until shipped |
| Gateway permission grants | **Ops** | Not automatic |
| CRS / FC / Merchant / Notification live endpoints | **Ops + external** | Switch providers off noop |
| HTTP load proof for PL resolve / import | **BNPL + env** | Harnesses ready; need live API |

## Known limitations

- No production release claimed.
- Load/SLO for Payment Link resolve and credit-import HTTP not proven at Policy
  Maker rpm (see `doc/delivery/performance-report.md`).
- Dual-read/backfill out of scope.
