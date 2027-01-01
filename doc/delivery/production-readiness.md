# Production readiness — Phases 1–6

> **Current decision: NOT PRODUCTION READY.** Historical close checklist below does not establish acceptance of the independent remediation candidate. See [current evidence and blockers](phase-6-independent-review.md).

**Status:** Engineering delivery through Phase 6 is **COMPLETE** for the scoped
BNPL surfaces below. **No production release** is claimed. Dual-read/backfill
are out of scope.

Persian: [`production-readiness.fa.md`](production-readiness.fa.md).

Companions:

- [`final-architecture-audit.md`](final-architecture-audit.md)
- [`performance-report.md`](performance-report.md)
- [`../integration/external-services-checklist.md`](../integration/external-services-checklist.md)
- [`roadmap-final-report.md`](roadmap-final-report.md)

## Phase map

| Phase | Theme | Delivery / architecture | Status |
| --- | --- | --- | --- |
| 1–2 | Core credit / schema / early APIs | `doc/architecture/credit-*`, database docs | Delivered earlier; still no prod cutover |
| 3 | Merchant participation & agreements | `merchant-participation-agreements.md`, Phase 3 delivery notes | Complete (engineering) |
| 4 | Fees & settlement | `phase-4-fees-and-settlement.md`, `fees-and-settlement.md` | Complete (engineering) |
| 5 | Checkout Session (online/POS) | `phase-5-checkout.md`, `checkout-architecture.md` | Complete (engineering) |
| 6 | Payment links + hardening | `phase-6-payment-links.md`, `payment-link.md` | Complete (engineering) |
| 7+ | — | — | **Not started** |

## Hardening checklist

| Area | State |
| --- | --- |
| Unit + integration (`make test-all`) | Required gate for Phase 6 close |
| Race smoke (`checkoutsessionuc`, `merchantpaymentlinkuc`, `merchantsettlementuc`) | Required gate |
| Swagger for merchant + public payment-link APIs | Regenerated |
| Secrets in git | `.env.*` gitignored (includes `.env.hamravesh`); `build/bin/*` ignored; Hamravesh secrets in Darkoob panel only |
| FC sole financial truth | Locked across Phases 4–6 |
| Fail-closed external deps | See `external-services-checklist.md` |
| Startup validation | Prod rejects noop for task/messaging/logger/http client/PDF/FC/customer/credit-assessment/notification/**merchant**; prod requires payment-link `resolve_rate_limit.enabled` + non-noop cache |
| Health / readiness | `GET /healthz/live`, `GET /healthz/ready` |
| Docker / Hamravesh | `deploy/bnpl/hamravesh/` compose + `secrets.example`; payment-link rate-limit env mirrored; Redis ACL fields unmangled |
| Load: Policy Maker 10k/30k rpm | **Measured** — `performance-report.md` |
| Load: credit eligibility import batch 1000 | Harness `scripts/test/credit-eligibility-import-load/`; HTTP not run (no live BNPL) |
| Load: payment-link resolve | Harness `scripts/test/payment-link-load/`; HTTP not run |
| Load: checkout Hosted GET | Harness `scripts/test/checkout-load/`; HTTP not run |

## Noop / provider policy (startup)

| Provider | Production | Notes |
| --- | --- | --- |
| Cache | **noop rejected** when resolve rate limit is enabled (always required in production) | Use Redis; Increment must retain counters across replicas |
| Task / messaging / logger / http client / PDF | noop **rejected** | Correctness |
| External customer / FC / credit assessment / notification | noop **rejected** | Fail closed at boot |
| External merchant | noop **rejected** | Noop clients block all admission |
| Identity organization | noop **allowed** | Proposed RPC; intentional fail-closed until Identity ships |
| FC merchant settlement payout | noop **allowed** | Proposed RPC; no fake payout |

## Verification log (roadmap close)

| Check | Result |
| --- | --- |
| `make test` (unit) | **PASS** — see latest `make test-all` |
| `make test-integration` (docker) | **PASS** — Gotenberg skips only when renderer unavailable |
| Race: checkout / payment-link / settlement | **PASS** |
| Policy Maker smoke 10k/30k on local Postgres | **PASS** — 0 errors; see `performance-report.md` |
| Import prevalidation bench (1000 rows) | **PASS** — ~0.72 ms/op |
| Merchant noop rejected in production (unit) | **PASS** |
| Resolve rate limit enabled + Redis required in production (unit) | **PASS** |
| Payment-link expiry task registered in ScheduledTasks | **PASS** |
| Payment-link / import / checkout HTTP load | Harnesses present; **not executed** (no BNPL HTTP process / tokens) |
| Secrets / binaries | `.env.hamravesh` gitignored & untracked; binaries under ignored `build/bin/` |
| Architecture audit | [`final-architecture-audit.md`](final-architecture-audit.md) |

## Remaining gaps

### BNPL-fixable code defects (category-2)

**None remaining** that block engineering roadmap close.

### Environment-bound / ops follow-up (not untreated product defects)

1. Run HTTP soaks once a live BNPL stack + tokens exist; record into `performance-report.md`.
2. Optional: 1M credit-group member Policy Maker profile on adequate hardware.
3. Production cutover: `CACHE_PROVIDER=redis`, enable resolve rate limit (+ proxy proof if client bucket on), real external providers, Gateway grants, Hamravesh Darkoob secrets.

### External-team / ops cutover (category-3)

1. Identity Organization RPC still proposed — keep org provider noop until shipped.
2. FC Merchant Settlement RPC still proposed — keep payout noop until shipped.
3. Switch Merchant / CRS / FC / Notification / Assessment to `grpc` (or equivalent) with fail-closed wiring.
4. Gateway permission grants + Hamravesh secret panel / cutover runbooks.
5. Observability SLOs — dashboards/alerts for automatic completion lag and rotation conflicts.
6. **No Phase 7** — do not expand scope until explicitly requested.

### Phase 6 local engineering evidence

The final local candidate passed 134 E2E records, both builds, the unit/integration suites and targeted native Redis/Race. This supersedes older local E2E counts, not the production decision. Shared ingress/TLS/ACL, live Financial Core/Merchant/Identity contracts, browser acceptance, managed Redis, sustained load, and rollout remain unverified. See [final Phase 6 evidence](phase-6-independent-review.md#final-local-candidate-including-the-added-active-flows).
