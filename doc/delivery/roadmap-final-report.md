# Roadmap final report — Phases 1–6

**Status:** Six-phase engineering roadmap **closed**. No Phase 7. **No production
release claimed.**

Persian: [`roadmap-final-report.fa.md`](roadmap-final-report.fa.md).

Related:

- Phase 6 final audit: [`phase-6-final-audit.md`](phase-6-final-audit.md)
- Architecture audit: [`final-architecture-audit.md`](final-architecture-audit.md)
- Performance: [`performance-report.md`](performance-report.md)
- Production readiness: [`production-readiness.md`](production-readiness.md)
- External services: [`../integration/external-services-checklist.md`](../integration/external-services-checklist.md)

## Verification gate (close)

| Check | Result |
| --- | --- |
| `make test` | **PASS** — 3247 tests (1 Gotenberg skip when renderer down) |
| `make test-integration` | **PASS** — 3443 tests (4 Gotenberg skips) |
| Race: checkoutsessionuc / merchantpaymentlinkuc / merchantsettlementuc / config | **PASS** |
| Public resolve rate limit | Implemented (Redis `cache.Increment`; prod requires enabled + non-noop) |
| Payment-link expiry scheduled task | Wired into `ScheduledTasks` + Hamravesh/env examples |
| Policy Maker smoke 10k/30k rpm | Measured locally (see performance-report) |
| Secrets | `.env.hamravesh` gitignored / untracked |

---

## 1) Complete and verified BNPL capabilities

| Area | Capability |
| --- | --- |
| Credit / scopes | CreditScope, kinds, allocation, guarantee capacity gates |
| Merchant Phase 3 | Participation, agreements, plan/channel eligibility |
| Fees Phase 4 | Commission, customer financing fee (fail-closed), settlement claim |
| Checkout Phase 5 | Preference ≠ selection, offer after selection, plan freeze, OTP online/POS, terminal channel |
| Payment Link Phase 6 | Create/rotate/revoke/history, presence projection, JWT customer checkout, FC auto-complete (`completed` + `automatic`), grace expiry worker |
| Agreement freeze | Offer freezes cooperation agreement; Confirm requires same identity still effective |
| Security | Token sanitization in logs, Referrer/Cache hardening, resolve rate limit (token hash; Envoy-proven client optional) |
| Architecture | FC sole financial truth; no network-in-Tx for FC calls; typed IDs; fail-closed externals |

---

## 2) Remaining BNPL-side issues

**None blocking engineering close.**

Fixed in this final hardening pass:

- Public Payment Link resolve rate limiting + production startup enforcement
- Production rejects `external.merchant.provider=noop`
- `merchant_payment_link_expiry` was in `runtime.yaml` / job registry but **not** registered in `ScheduledTasks` / `getTaskDefinitions` — now wired
- Hamravesh compose: mangled Redis ACL env fixed; payment-link rate-limit + expiry task env mirrored
- Token leak of `mpl_` in 5xx path logs; revoke concurrency tests
- Empty Phase 5 `credit_kinds` Skip stubs replaced with Partner Create invariants

**Honest non-blocking / environment-bound items** (not untreated code defects):

| Item | Notes |
| --- | --- |
| HTTP soaks at 10k/30k for payment-link / checkout / import | Harnesses exist; need live BNPL + tokens/hardware |
| Policy Maker 1M members | Not run on this host (~7.6Gi RAM); prior profile used 100k |
| Observability SLOs / dashboards | Operational follow-up, not missing product code |

---

## 3) External dependencies and production prerequisites

| Team | Need | BNPL status | Production activation |
| --- | --- | --- | --- |
| **Identity** | Live JWT/`x-auth-*`; org RPC still proposed | JWT wired; org=noop | Real Identity + Gateway grants; enable org when shipped |
| **Merchant Service** | Outlet + **Presence** GetPresence; Kafka projection | Interfaces + proposed proto + fail-closed | `provider=grpc`; Presence attributable or Create link fails |
| **Financial Core** | Payment create/result/reconcile; settlement Execute | Wired; settlement RPC may be unsupported | Real FC; no fabricated success |
| **Gateway** | Auth, permissions, Envoy trusted payment-link headers | Config present | Prod grants for payment-link perms + proof secret |
| **Frontend** | Partner Hosted OTP; Payment Link JWT UX | Contracts in swagger/docs | FE release against final APIs |

**Fail-closed:** missing Presence attribution, Redis down with rate limit on, noop cache in prod with rate limit, merchant noop in prod, FC unavailable → no fake financial success.

---

## Explicit non-claims

- Not production-ready cutover.
- Not dual-read / backfill (no prior release).
- Not Phase 7.
- Load goals for payment-link/checkout/import HTTP soaks are **not** claimed as measured on live BNPL in this close.
