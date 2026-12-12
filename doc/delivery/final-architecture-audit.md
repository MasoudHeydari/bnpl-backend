# Final architecture audit — Phases 1–6

> Earlier architectural snapshot; do not reuse its pass labels for the current candidate. See the current addendum and [Phase 6 evidence](phase-6-independent-review.md).

**Date:** 2026-12-07  
**Scope:** Engineering delivery through Phase 6 (no Phase 7).  
**Persian:** [`final-architecture-audit.fa.md`](final-architecture-audit.fa.md)  
**Inputs:** phase 4–6 final audits, `production-readiness.md`, graphify, source review.

**Overall:** **PASS** for scoped BNPL surfaces. Category-2 BNPL-fixable blockers
are closed. Remaining items are environment-bound measurement or external/ops
cutover.

## Checklist

| # | Area | Result | Evidence |
| --- | --- | --- | --- |
| 1 | Financial correctness | **PASS** | FC sole truth; activation/settlement/repayment after durable FC; Phase 4 financial audit |
| 2 | Domain invariants | **PASS** | Credit/checkout/payment-link state machines + schema checks; phase audits |
| 3 | Tx boundaries | **PASS** | Conn→Tx-at-start / bind-queryer conventions; UC Tx on mutate paths |
| 4 | Concurrency | **PASS** | Settlement claims, payment-link rotate/revoke locks, checkout generation fencing + race tests |
| 5 | Idempotency | **PASS** | Idempotency keys on create/rotate/confirm paths; FC result re-apply |
| 6 | Security | **PASS** | Gateway `x-auth-*`; token path sanitize (`mpl_`); payment-link hardening headers; Redis resolve rate limit (token SHA-256; optional Envoy-proven client; fail-closed on Redis/noop) |
| 7 | Historical integrity | **PASS** | Policy Historical(); frozen plan/agreement/commission quotes |
| 8 | Recovery | **PASS** | Saga executor required; reconciliation + payment_pending expiry required in prod validation |
| 9 | Clean architecture | **PASS** | Adapters / usecase / model boundaries; generated code left alone |
| 10 | DB constraints | **PASS** | Partial uniques, chain checks, privilege docs; invariants verify targets |
| 11 | Resource leaks | **PASS** | gRPC closers; infra Close; construct-time deps |
| 12 | Errors | **PASS** | `cerr` public vs internal; op identifiers on internal wraps; rate-limit → TooManyRequests + Retry-After |
| 13 | Performance | **PASS*** | Policy Maker 10k/30k measured; HTTP loads not measured without live API — see performance-report |

\* Known environment limitation, not a FAIL of delivered correctness.

## Evidence highlights

### Financial correctness / FC

- Checkout confirm creates `payment_pending`; activation via
  `financialcorepaymentresultuc` only after durable success.
- Payment-link completion is automatic after FC — no fake merchant verify
  (`phase-6-final-audit.md` items 9–10, 14).
- Settlement commission pinned on insert (`phase-4-final-audit-financial.md`).

### Domain / Tx / concurrency / idempotency

- Payment-link: root locks, one active version, concurrent rotate/revoke tests.
- Checkout: `evaluation_generation` fencing; Select vs Confirm races covered.
- Settlement: multi-replica claim suite (Phase 4).
- Credit eligibility import: exclusive config lock + batch prevalidation.

### Security / historical / recovery

- Auth subject ≠ internal customer id (`AGENTS.md` identity boundaries).
- Path sanitize redacts `mpl_` / `cs_` tokens.
- Prod validation rejects noop task/messaging/logger/http client/FC/customer/merchant
  and requires payment-link resolve rate limit with non-noop cache.
- Health: `GET /healthz/live` and `GET /healthz/ready`.

### Performance

See [`performance-report.md`](performance-report.md). Smoke 10k/30k **PASS** on
local Postgres; 1M members and HTTP soaks **not measured**.

## Fixes in this hardening pass (minimal)

| Defect | Fix |
| --- | --- |
| `external.merchant.provider=noop` allowed in production | Reject noop in production (`validateMerchantParticipation`) |
| Public payment-link resolve without distributed rate limit | Redis `cache.Increment`; prod requires enabled + non-noop; fail-closed on Redis down |
| Incomplete rate-limit wiring (`Secret.Value`, missing cache) | `Reveal()`; pass cache + `rateLimitEnforcing` into UC |
| `merchant_payment_link_expiry` present in yaml/registry but never registered | Added `ScheduledTasks.MerchantPaymentLinkExpiry` + `getTaskDefinitions` entry |
| Hamravesh compose mangled `CACHE_REDIS_USERNAME` / missing PL env | Unmangled Redis ACL; mirrored rate-limit + expiry task env |
| Empty Phase-5 partner `credit_kinds` Skip stubs | Replaced with Partner Create invariants |

## Remaining (not Phase-7)

### BNPL-side code defects

**None blocking.**

### Environment / ops

1. HTTP soaks for payment-link / import / checkout once a live stack exists.
2. 1M member Policy Maker run on adequate hardware.
3. Production cutover toggles (Redis, rate limit, real providers, Gateway grants).

### External-team

1. Identity Organization RPC proposed → keep org noop until shipped.
2. FC Merchant Settlement RPC proposed → payout may stay noop until FC ships.
3. Gateway permission grants for new `bnpl:*` codes in prod.

## Verification

| Check | Result |
| --- | --- |
| Merchant noop production rejection | **PASS** |
| Resolve rate-limit production validation | **PASS** |
| Policy Maker smoke load 10k/30k | **PASS** (0 errors) |
| Import prevalidation bench | **PASS** |
| HTTP load harnesses without BNPL | Exit 2 (expected) |
| `make test-all` | Required gate — see roadmap final report |

No git commit. No Phase 7 features.

## Phase 6 remediation architecture addendum

The shared Checkout/Decision/Contract/Saga and transactional outbox remain the only origin-to-completion path. The final admission order keeps immutable source binding and rechecks local state under the same root fence used by lifecycle mutations. Historical closure is preserved separately from origination authorization, and Merchant Sales has durable checkout evidence rather than a derivative of current credit debt. No new lender, ledger, gateway, public recovery workflow or phase was created. Current regression evidence and verification limits are recorded in the [independent remediation report](phase-6-independent-review.md); prior acceptance decisions remain in their original reports.
