# Phase 6 delivery — Merchant Payment Links & production hardening

> Earlier delivery record, preserved for history. Its completion labels and counts are not evidence for the independent remediation candidate. See the [current Phase 6 report](phase-6-independent-review.md).

**Status:** Phase 6 **COMPLETE**. Do **not** start Phase 7 without an explicit
instruction. No production release yet.

Persian summary: [`phase-6-payment-links.fa.md`](phase-6-payment-links.fa.md).

Architecture: [`../architecture/payment-link.md`](../architecture/payment-link.md)
(FA: [`payment-link.fa.md`](../architecture/payment-link.fa.md)).

Audit (locked Q&A):
[`../architecture/payment-link-phase6-audit.md`](../architecture/payment-link-phase6-audit.md).

Production readiness (all phases):
[`production-readiness.md`](production-readiness.md).

External services checklist:
[`../integration/external-services-checklist.md`](../integration/external-services-checklist.md).

## Locked decisions

| # | Topic | Locked |
| --- | --- | --- |
| Q1 | Auto-complete | **B** — `completed` + `completion_method=automatic` on durable FC success |
| Q2 | Presence | **B** — stable presence identity projected in BNPL |
| Q3 | Merchant visibility | **A+B** — outbox/Kafka + SQL-filtered `list_sales` |
| Q4 | Customer APIs | **A** — `/api/v1/payment/links/{token}/...`, JWT login, no checkout OTP |

## What was implemented

- Schema + UC for `merchant_payment_links` with self-referencing versions,
  create / rotate / revoke / history, show-once `public_token`, grace rotation.
- Merchant HTTP: `/api/v1/merchant/payment/links` (+ swagger annotations).
- Public resolve + authenticated nested checkout under
  `/api/v1/payment/links/{token}/...` reusing Phase 5 selection/confirm paths.
- FC success for `payment_link` → `MarkCompletedAutomatic` (skips
  `verify_pending`).
- `GET /merchant/sales?purchase_channel=...` filter applied **in SQL** for list
  and count so page totals / keyset `HasNext` stay correct.
- Permissions: `bnpl:merchantpaymentlinks:read|manage:merchant`.

## Test results (Phase 6 close)

| Check | Result |
| --- | --- |
| `make test` (unit) | **PASS** — 3232 tests, 3 skipped |
| `make test-integration` (docker) | **PASS** — 3428 tests, 6 skipped (gotenberg unavailable ×4; Phase 5 preview skips ×2) |
| `make test-all` | **PASS** (unit then integration) |
| `go test -race -tags 'go_json nomsgpack development'` `checkoutsessionuc` | **PASS** |
| same race `merchantpaymentlinkuc` | **PASS** |
| same race `merchantsettlementuc` | **PASS** |

Payment-link resolve load: harness present at `scripts/test/payment-link-load/`;
not run against a live production-like base URL in this close (no target token /
env). Documented as Known Limitation.

## Load testing note

| Harness | Status |
| --- | --- |
| `scripts/test/policy-maker-load/` | Exists — Policy Maker resolve rpm (10k/30k phases) |
| Credit group import 1k HTTP load | **Missing** as a sustained load suite; import max items config = 1000 |
| Payment-link resolve HTTP load | Minimal harness: `scripts/test/payment-link-load/` |

## Known limitations (honest)

- No production cutover, dual-read, or backfill.
- Abuse/rate-limit productization for public resolve not done.
- Full 10k/30k rpm goals not claimed for payment-link or credit import.
- Credit eligibility group import lacks a dedicated sustained HTTP load suite.
- Payment-link resolve soak at Policy Maker–class rpm not run; only minimal harness exists.
- `.env.hamravesh` must remain gitignored / untracked.
