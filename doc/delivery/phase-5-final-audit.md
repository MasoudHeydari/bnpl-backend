# Phase 5 Final Audit — Checkout (source + tests)

**Date:** 2026-12-07  
**Scope:** BNPL checkout Phase 5 invariants (online + POS).  
**Inputs:** `tmp/06_PHASE_5_CHECKOUT.fa.md`, `doc/architecture/checkout-architecture.md`,
`doc/delivery/phase-5-checkout.md`, `doc/architecture/checkout-phase5-audit.md`,
graphify query on Preferred/Selected credit kind, selection, Confirm,
OfferPreparation, FinancingPlanFreeze, purchase_channel, OTP.  
**Persian summary:** [`phase-5-final-audit.fa.md`](phase-5-final-audit.fa.md).

**Verdict:** Phase 5 checkout invariants are **substantially PASS**. Two residual
**GAP** items remain (internal `Start` leftover; empty skips for partner
`credit_kinds` preview). Safe fixes applied in this audit (no git commit).

## Checklist

| # | Item | Result | Evidence |
| --- | --- | --- | --- |
| 1 | PreferredCreditKind independent of SelectedCreditKind | **PASS** | Model fields separate (`checkout_session.go`); Partner `SelectCreditKind` → `SetPreferredCreditKind` only (`partner_select_credit_kind.go`, `product_query.go`); customer `SelectSelection` → `ReplaceSelectedCreditKindAndInvalidateEvaluation`; preference PUT never bumps generation / clears Decision. Tests: `TestSelectCreditKind_StoresPreferredOnly`. |
| 2 | No Offer before customer final selection | **PASS** | Partner Create binds customer, returns no Offer (`create_partner.go`, `toPartnerCreateResponse`); Hosted GET omits Offer until `SelectedCreditKind` + `DecisionID` (`external_get.go` L133–137); Offer created only in `SelectSelection` → `prepareExternalOffer`. |
| 3 | Old Offer not confirmable after selection change (generation fencing) | **PASS** | Different kind clears `decision_id` and bumps `evaluation_generation` once (`product_query.go`); Confirm / OTP / ConfirmExternal fence on `EvaluationGeneration` (`confirm.go`, `external_confirm.go`); stale generation → `reconfirm_required` before MarkConfirming. Tests: `TestSelectSelection_ReplaceDifferentKindBumpsGenerationOnce`, `TestSelectSelection_StaleGenerationIsRejected`, confirm revalidate suite. |
| 4 | Deterministic FinancingPlan from ordered policy codes (fail-closed on technical errors) | **PASS** | `ResolveCheckoutFinancingPlan` walks `financing_plan_codes`; storage errors do not continue to next code; business skips may continue (`resolve_checkout_financing_plan.go`). Tests: `TestResolveCheckoutFinancingPlan_*`. |
| 5 | Freeze FinancingPlanVersion, Commission, Customer Fee, Agreement on Decision/Offer/Contract | **PASS** (with design nuance) | Plan id/version/code + `InitialPaymentRequired` freeze on allocation (`CheckoutFinancingPlanFreeze`) and denorm on contract. Customer fees persist as installment charges at Decision. Commission pinned at activation via `MerchantCommissionQuote` using **frozen** `financing_plan_code` (not recalculated from count). Cooperation **agreement** is re-checked for effectiveness at Confirm (`frozenOriginationGatesStillHonorable`) rather than storing `agreement_id` on allocation — matches Phase 5 architecture. |
| 6 | Eligibility + Guarantee Capacity at Create and Confirm | **PASS** | Decision Create: `newCreditUsageGuard.AssertNewCreditAllowed` (`decisionuc/create.go`). Confirm: purchase gate + `RevalidateCheckoutOffer` (guard + Phase 3 plan/channel + agreement) (`confirm.go`, `revalidate.go`). Partner Create admits merchant outlet/channel via Merchant Reference (`admission.go`). |
| 7 | No customer credit facts leaked to Merchant APIs | **PASS** | Partner Create/Status schemas exclude Offer, spendable, remaining (`serdser.go` `partnerCreateResponse`, `statusResponse`). Hosted zeros `AvailableCreditMinor` on GET (`external_get.go`). |
| 8 | Phone+OTP preserved for online/POS | **PASS** | Routes: `POST .../otp-challenges`, `POST .../confirm` (`resource.go`); `RequestHostedExternalOTP` / `ConfirmExternal` keep SMS OTP; verification type `sms_otp` on Hosted GET. |
| 9 | PurchaseChannel not forgeable (from terminal) | **PASS** | `createPartnerRequest` has **no** body `purchase_channel`; adapter sets `PurchaseChannel: principal.Channel` (`serdser.go` `toCreatePartnerInput`); body outlet mismatch rejected. |
| 10 | Race: Select vs Confirm, Suspend vs Confirm, Policy update | **PASS** | Select/Confirm generation CAS + confirming claim ownership (`select_credit_kind.go`, `confirm.go`, `external_confirm.go`). Suspend/new-credit gate at Confirm + revalidate. Policy updates cannot rewrite honorable Decision: revalidate uses persisted PolicyID/Version (`revalidate.go`). Tests: confirm_revalidate, admission_race, select fencing. |
| 11 | FC sole financial authority | **PASS** | Contract created `payment_pending`; activation via `financialcorepaymentresultuc` / authoritative checkout lookup (`checkout_authority.go`); browser return informational only. |
| 12 | Upfront and no-upfront purchase paths correct | **PASS** | Plan freeze carries `InitialPaymentRequired`; allocation `UpfrontAmountMinor`; checkout action / payment_required derived from plan (`decisionuc/checkout_action.go`); offer projects down payment from allocation. |
| 13 | Policy change does not rewrite historical contracts | **PASS** | Origination/activation/settlement use `HistoricalCheckout` + frozen `financing_plan_code` on contract (`contractuc/*`, `merchantsettlementuc/activation.go`). Revalidate never consults today's Active() assignment for the existing offer. |
| 14 | Obsolete paths fully deleted | **GAP** (mostly deleted) | **Deleted:** HTTP `POST .../start`, `POST /checkout-decisions`, `.../contracts`, admin merchant credit-kind routes, `OfferPreparationMode` (no Go refs), `FinancingPlanCodeForInstallmentCount` (no Go refs), `StartExternal`. Route absence tested (`route_test.go`, `hosted_external_test.go`). **Residual:** internal `UseCase.Start` remains (no HTTP; still used by a few unit/e2e helpers). Empty `t.Skip("Phase 5…")` stubs for partner `credit_kinds` preview remain (2). |

## Test-count investigation (Phase 4 → Phase 5)

| Source | Unit | Integration / all |
| --- | --- | --- |
| Phase 4 fees delivery | 3232 passed | — |
| Phase 4 final audit | — | `make test-all` **3451** |
| Phase 5 delivery | **3200** | **3396** (`make test-integration`) |

Approx unit drop (~32): intentional deletion of obsolete API tests and skips.

**Deleted test files** (Phase 5 commits `9ce79f5e` / `47354f80` vs Phase 4 `d7ffa36c`):

| File | Tests removed | Reason |
| --- | --- | --- |
| `decisionrs/serdser_test.go` | 5 | HTTP checkout-decisions deleted |
| `contractrs/serdser_test.go` | 2 | HTTP decision→contract deleted |
| `merchantuc/credit_kind_test.go` | 8 | Admin credit-kind toggle deleted |

**Previously empty Phase 5 skips (coverage risk):**

- 7× `TestStartExternal_*` — removed in this audit; replaced by real `SelectSelection_*` tests.
- 2× partner Create `credit_kinds` preview (`create_test.go`, `credit_kinds_preview_test.go`) — still `t.Skip`; Hosted GET / preview path partially covered elsewhere (`TestGetExternal_*`, resolve-plan tests). **Remaining GAP:** no dedicated Hosted credit-options unit test rewritten from the skipped Create preview.

**Invariant coverage:** fencing, freeze resolution, Confirm revalidate, Partner preference, channel-from-terminal, and route deletion remain covered. Business-invariant drop was mainly empty StartExternal skips (now restored as SelectSelection) plus obsolete HTTP serializer tests that no longer apply.

## Fixes applied in this audit (not committed)

1. Confirm internal error text: `call selection first` (`confirm.go`).
2. Stale Phase-4 comments on `Start` / `prepareExternalOffer` / confirmation-status pre-selection.
3. New `select_selection_test.go` (6 tests) covering same-kind replay without OTP, linked contract, internal origin, expiry, stale generation, different-kind generation bump.
4. Removed empty `TestStartExternal_*` Skip stubs.
5. Hardened `TestSelectCreditKind_RejectsConfirmingSession` to assert conflict key.

Focused verification:

```bash
go test -tags development ./pkg/core/usecase/checkoutsessionuc/ \
  -run 'TestSelectSelection_|TestSelectCreditKind_RejectsConfirming' -count=1
# ok
```

## Remaining gaps

| Gap | Severity | Note |
| --- | --- | --- |
| Internal `UseCase.Start` still present | Accepted | No HTTP route. Kept as the authenticated internal bind+offer helper for Phase 6 payment-link checkout (normal BNPL login, no OTP). Partner online/POS does not call it. |
| 2× skipped partner `credit_kinds` Create preview tests | Low | Prefer Hosted GET `credit_options` unit coverage instead of Skip placeholders. |
| Optional: pin commission quote earlier at Confirm | Non-blocking | Already noted in Phase 5 delivery follow-ups. |

## Related

- Delivery: [`phase-5-checkout.md`](phase-5-checkout.md)
- Architecture: [`../architecture/checkout-architecture.md`](../architecture/checkout-architecture.md)
- Prior locked audit: [`../architecture/checkout-phase5-audit.md`](../architecture/checkout-phase5-audit.md)
