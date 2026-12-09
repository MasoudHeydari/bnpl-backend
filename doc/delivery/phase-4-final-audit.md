# Phase 4 Final Audit — Delivery Report

> Historical checkpoint. For the revised Phase 4 semantics, current verification
> and remaining external dependencies, see the
> [Phase 4 independent review](phase-4-independent-review.md) and
> [coordination register](../coordination/README.md).

**Stop here:** Phase 5 must not start without an explicit instruction.

Companion financial detail:
[`phase-4-final-audit-financial.md`](phase-4-final-audit-financial.md).

Architecture: [`fees-and-settlement.md`](../architecture/fees-and-settlement.md),
[`pdf-renderer.md`](../architecture/pdf-renderer.md).

## §1 PDF Renderer configuration — FIXED

Old `infrastructure.gotenberg` removed. New provider-based shape matches ADR 0009
(cache / object_storage / messaging):

```yaml
infrastructure:
  renderer:
    provider: ${PDF_RENDERER_PROVIDER}  # noop | gotenberg
    noop:
    gotenberg:
      base_url: ${PDF_GOTENBERG_BASE_URL}
      …
```

| Scenario | Status | Evidence |
| --- | --- | --- |
| Dev + noop → startup OK | PASS | `TestRenderer_NewPDFRenderer_NoopDevelopment` |
| Dev + noop + Render → semantic error | PASS | `core/pdf.ErrUnavailable` → `cerr.CodePDFRendererUnavailable` (`PDF_RENDERER_UNAVAILABLE`); i18n `error.pdf_renderer_unavailable`; HTTP 503 |
| Dev + gotenberg valid config | PASS | `TestRenderer_NewPDFRenderer_GotenbergRequiresConfig` |
| Prod + noop → startup failure | PASS | `TestRenderer_ProductionRejectsNoop` |
| Prod + gotenberg valid | PASS | `TestRendererValidate` |
| Unknown / empty provider | PASS | same |
| Incomplete Gotenberg when selected | PASS | same |
| Empty Gotenberg with noop in dev | PASS | `TestRenderer_NewPDFRenderer_NoopAllowsEmptyGotenberg` |
| Gotenberg disconnect / bad response | PASS | existing gotenberg unit tests + live integration |
| No fake PDF / no empty success | PASS | noop returns `nil, ErrUnavailable` |
| Use cases unaware of provider | PASS | `agreementuc` only maps `errors.Is(..., pdf.ErrUnavailable)` |

Files: `pkg/adapter/config/{infrastructure,validate,load,renderer_test}.go`,
`pkg/adapter/infrastructure/pdf/{provider.go,noop/}`, `cmd/bnpl/bootstrap/agreement_pdf.go`,
`.env.example`, `configs/runtime.yaml`, `deploy/bnpl/hamravesh/compose.yaml`,
local/Hamravesh Gotenberg READMEs, ADR 0009 amendment.

## §2–9 Financial / settlement / BP / policy / DB

See [`phase-4-final-audit-financial.md`](phase-4-final-audit-financial.md).

Summary of BNPL defects **fixed in this audit** (not only reported):

1. Settlement `ClaimDue` SQL ambiguous `id` on real PostgreSQL
2. Commission re-resolved on entitlement retry → insert-only `merchant_commission_quotes` pin
3. Financing plan code omitted from commission/settlement policy facts
4. Small-net multi-share allocation underflow
5. Late FC success after cancel → recoverable amount
6. BP payer without FC support no longer leaves orphan payment attempt

New PostgreSQL concurrency suite covers multi-replica claim, lease expiry +
same idempotency key, timeout ≠ terminal, succeeded immutable, reconcile,
refund-during-claim, cumulative refunds at historical rate.

## §10 Gotenberg integration tests — PASS (live)

Gotenberg started locally (`dpay-gotenberg-local:v0.1.0` on `127.0.0.1:3000`).

| Test | Result |
| --- | --- |
| `TestGotenbergIntegration_PersianMultiPage` | **PASS** (~5.5s) |
| `TestGotenbergIntegration_RejectsExternalResourceFetch` | **PASS** |
| `TestGotenbergIntegration_Timeout` | **PASS** |
| Unit: empty HTML, non-PDF, oversized, multipart, context timeout | **PASS** |
| `agreementuc` package with integration tag | **PASS** |

Not claimed as pass without a live service: earlier skipped runs when
`PDF_GOTENBERG_BASE_URL` pointed at a down host.

Object-storage immutability and incomplete-agreement refusal remain covered by
`agreementuc` unit/integration paths (fail closed on render / store errors).

## §11 Performance

Spot review only (no full load suite in this audit):

- Settlement claim uses `FOR UPDATE SKIP LOCKED` (no global lock)
- Commission quote pin is insert-once; no N+1 on retry path after pin
- Phase 2 hardening items (Credit Group Import load test, other sensitive TX
  concurrency) remain on the hardening backlog unless paths changed here —
  settlement concurrency was tested with real PostgreSQL in this audit

## §12 Verification commands

| Command | Result |
| --- | --- |
| `gofmt` (touched packages) | done |
| `make build-development` | **PASS** |
| `make build-production` | **PASS** |
| Gotenberg live integration | **PASS** (above) |
| Focused renderer/config/cerr/bootstrap unit | **PASS** |
| Financial PG concurrency (prior audit agent) | **PASS** under `make test-all` |
| `make test-all` | **PASS** — 3451 tests (Gotenberg live; no skips in final run) |
| DB invariants / privileges | schema fingerprint + privilege registry updated for `merchant_commission_quotes` (verified via integration suite / settler hashes) |

## External coordination (not BNPL defects)

| Team | Item |
| --- | --- |
| Financial Core | Confirm Option A fee semantics before `FinancialCoreFeeEnabled=true` |
| Financial Core | Ship Settlement Execute / GetStatus / Adjust |
| Financial Core | Accept `payer_type=business_partner` |
| Product / BNPL | Missing `customer_financing_fee` fails closed for new purchases; zero fee only via explicit policy |
| Identity / Gateway | Issue new settlement/BP permission codes; route `/api/v1/business/partners/**` |
| Ops | Set `PDF_RENDERER_PROVIDER=gotenberg` in every non-dev deploy |

## Explicitly out of scope

Phase 5 checkout redesign; Phase 6 payment links; holiday calendars;
cross-purchase merchant clawback; BNPL parallel ledger.
