# Phase 6 FINAL AUDIT — Merchant Payment Links (source + tests)

> Historical pre-remediation audit. Its verdict is superseded for the current candidate by the [independent review remediation report](phase-6-independent-review.md).

**Date:** 2026-03-07  
**Scope:** Phase 6 payment-link delivery only (no Phase 7).  
**Inputs:** `doc/delivery/phase-6-payment-links.md`, `doc/architecture/payment-link.md`,
`tmp/07_PHASE_6_PAYMENT_LINKS_AND_HARDENING.fa.md`, graphify query
`payment link rotate revoke expire grace current version presence completed automatic agreement freeze`.  
**Git:** no commit created by this audit. `.env.hamravesh` remains untracked.

Persian: [`phase-6-final-audit.fa.md`](phase-6-final-audit.fa.md).

## Verdict

| # | Checklist item | Result |
| --- | --- | --- |
| 1 | Lifecycle + rotation history (self-ref, versions preserved) | **PASS** |
| 2 | Grace period + expiration (config + use-time validation, not job-only) | **PASS** |
| 3 | Concurrent rotate/revoke | **PASS** (tests added) |
| 4 | Single current version per root constraint | **PASS** |
| 5 | Presence attributable to merchant+outlet (fail-closed) | **PASS** |
| 6 | Scope isolation / authorization | **PASS** |
| 7 | Token not logged in log/trace/telemetry | **PASS** (FAIL fixed) |
| 8 | No terminal/API key/OTP for payment-link customer flow | **PASS** |
| 9 | Auto-complete only after authoritative FC | **PASS** |
| 10 | No fake merchant verification | **PASS** |
| 11 | Upfront and no-upfront paths | **PASS** |
| 12 | Agreement + FinancingPlan version freeze | **PASS** |
| 13 | Confirm cannot silently change offer financial terms | **PASS** |
| 14 | No regression online/POS (`verify_pending` → merchant verify) | **PASS** |

**Overall:** **PASS** after Phase-6-scoped fixes below.

## Evidence by checklist item

### 1. Lifecycle + rotation history — PASS

- Model self-ref: `pkg/core/model/merchant_payment_link.go` (`RootLinkID`, `PreviousLinkID`, `Version`, statuses `active|retiring|expired|revoked`).
- Schema chain checks: `pkg/adapter/db/postgres/migrationsrp/000_schema.sql` (`chk_merchant_payment_links_chain`, `uq_merchant_payment_links_root_version`).
- Rotate preserves prior row: `pkg/core/usecase/merchantpaymentlinkuc/rotate.go` (`MarkRetiring` / `MarkExpired`, then `Create` next version).
- History API/UC: `history.go`, HTTP `GET /merchant/payment-links/:payment_link_id/history`.
- Tests: `rotate_test.go` (`TestRotateCreatesNextVersionAndRetiresPrevious`, history retained in-memory).

### 2. Grace + expiration — PASS

- Config: `pkg/adapter/config/merchant_payment_link.go` (`DefaultGracePeriod`, `MaxGracePeriod`).
- Use-time gate: `MerchantPaymentLink.IsAcceptableAt` + `LoadUsableByPublicToken` (`resolve.go`) rejects expired/revoked without waiting for a job.
- Job path: `ExpireDue` + `pkg/adapter/infrastructure/task/jobs/merchantpaymentlink/expire.go`.
- Tests: `TestRotateZeroGraceExpiresPreviousImmediately`, `TestLoadUsableByPublicToken_ExpiredRetiringTokenIsNotFound`, `TestRotateAllowedAfterGraceElapsed`.

### 3. Concurrent rotate/revoke — PASS

- Both paths lock root versions in one Tx (`LockVersionsForRotation`).
- Tests: `TestRotateConcurrentSameKeyIsIdempotent`; added `TestRevokeConcurrentIsIdempotentOnChain`, `TestRevokeInvalidatesActiveAndRetiringVersions` in `revoke_test.go`.

### 4. Single current version per root — PASS

- Partial unique index `uq_merchant_payment_links_active_root` (+ retiring unique) in `000_schema.sql`.
- UC refuses rotate while grace still running (`rotationInProgressError`).
- Fake + test assert one active after concurrent rotate.

### 5. Presence attributable merchant+outlet — PASS

- Fail-closed admission: `pkg/core/external/merchant/presence.go` `AdmitPaymentLinkCreate` (`BelongsTo`).
- Create re-checks projected presence attribution: `create.go`.
- FK composite presence/outlet/merchant constraints in schema.
- Tests: `presence_test.go` (`TestAdmitPaymentLinkCreateFailClosedOnMismatchedOutlet`).

### 6. Scope isolation / authorization — PASS

- Merchant routes require `bnpl:merchantpaymentlinks:read|manage:merchant` (`merchantpaymentlinkrs/resource.go`, `permission/catalog_merchant_panel.go`).
- UC ownership checks on rotate/revoke/get/history (`ExternalMerchantID` mismatch → forbidden).
- Customer nested routes bind session to JWT customer + payment-link id (`assertPaymentLinkSession`).
- Tests: `TestRevokeWrongMerchantIsForbidden`; `payment_link_session_test.go` ownership mismatch.

### 7. Token not logged — PASS (was FAIL; fixed)

**Finding (FAIL):** `SanitizeHTTPPathForLog` only redacted `cs_` tokens. 5xx error logs use raw `c.Request.URL.Path` after sanitize, so `mpl_` tokens in `/api/v1/payment-links/{token}` could leak. Payment-link routes also lacked `Referrer-Policy: no-referrer` / `Cache-Control: no-store`.

**Fix:**

- Redact `mpl_` in `pkg/adapter/restful/gin/middleware/path_sanitize.go` (+ tests).
- `PaymentLinkHardening` middleware; applied in `paymentlinkrs/resource.go` for public + customer groups.
- Access/trace already use `c.FullPath()` templates (no raw token); OTel HTTP middleware uses route templates only.

### 8. No terminal/API key/OTP — PASS

- Customer APIs under `/api/v1/payment-links/{token}/...` with BNPL JWT permissions (`CheckoutSessionsStartSelf` / `ReadSelf`).
- `ConfirmPaymentLink` calls internal `Confirm` with **no OTP** (`payment_link_session.go`).
- Swagger descriptions explicitly state no checkout OTP (`paymentlinkrs/handlers.go`).

### 9. Auto-complete only after authoritative FC — PASS

- `ApplyPaymentSucceeded` → `markCheckoutCompletedAutomatic` only after durable FC success (`financial_success.go`).
- Saga finalize uses the same channel rule (`confirm_saga.go`).
- Tests: `TestApplyPaymentSucceeded_PaymentLinkCompletesAutomatically`.

### 10. No fake merchant verification — PASS

- Payment-link path uses `completion_method=automatic` via `MarkCompletedAutomatic` (`checkoutsessionrp/query.go`), not `MarkCompletedByMerchant` / `VerifyByMerchant`.
- Online/POS still enter `verify_pending` (item 14).

### 11. Upfront and no-upfront — PASS

- Payment-link confirm reuses Phase 5 `Confirm` / confirmation saga, which branches on `contractRequiresInitialPayment` / merchant-funding vs initial-payment activation (`confirm.go`).
- No payment-link-specific fork that drops either path.

### 12. Agreement + FinancingPlan version freeze — PASS

- Contract persists frozen `agreement_id`, `agreement_template_version`, `financing_plan_version_id` from allocation (`model/contract.go`; `contractuc` create paths).
- Confirm claims Decision generation and revalidates material terms before confirming.

### 13. Confirm cannot silently change offer terms — PASS

- Stale/mismatched evaluation generation or material term change yields `reconfirm_required` / bump (`confirm.go`, `confirm_revalidate_test.go`), not silent rewrite.
- Payment-link confirm passes `EvaluationGeneration` through to `Confirm`.

### 14. No regression online/POS — PASS

- Channel branch: non-`payment_link` → `MarkVerifyPending` (`financial_success.go`).
- Tests: `TestApplyPaymentSucceeded_AdvancesInFlightSessionsToVerifyPending` and siblings in `payment_test.go`.

## Fixes applied in this audit

| Fix | Files | Tests |
| --- | --- | --- |
| Redact `mpl_` tokens in path/referer sanitize | `middleware/path_sanitize.go` | `path_sanitize_test.go` |
| Payment-link Cache-Control + Referrer-Policy | `middleware/hosted_hardening.go`, `paymentlinkrs/resource.go` | `hosted_hardening_test.go` |
| Revoke lifecycle / ownership / concurrency coverage | `merchantpaymentlinkuc/revoke_test.go` | same |

## Known limitations (not Phase-6 FAIL)

- No production release / dual-read / backfill.
- Public resolve abuse/rate-limit productization not done.
- Sustained payment-link resolve load (10k/30k rpm) not proven; harness only under `scripts/test/payment-link-load/`.

## Verification

| Check | Result |
| --- | --- |
| Targeted middleware + `merchantpaymentlinkuc` | **PASS** |
| `make test` (unit) | **PASS** — 3238 tests, 3 skipped |
| `make test-integration` (docker) | **PASS** — 3434 tests, 6 skipped (gotenberg unavailable ×4; Phase 5 preview skips ×2) |
| `graphify update .` | **PASS** |

`.env.hamravesh` remains gitignored / untracked. No git commit created.
