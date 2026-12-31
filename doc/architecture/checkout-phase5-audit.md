# Phase 5 — Checkout Architecture Audit

Persian summary: [`checkout-phase5-audit.fa.md`](checkout-phase5-audit.fa.md).
Living architecture: [`checkout-architecture.md`](checkout-architecture.md).

Inputs: `tmp/06_PHASE_5_CHECKOUT.fa.md`, `tmp/08_CROSS_CUTTING_RULES.fa.md`,
`tmp/09_ACCEPTANCE_AND_DELIVERY.fa.md`, `doc/architecture/fees-and-settlement.md`,
`doc/architecture/financing-plan.md`, `doc/architecture/merchant-participation-agreements.md`,
`doc/api-consolidation-prerequisites.md`, `AGENTS.md` (identity boundaries).
Baseline: `HEAD = d7ffa36c Phase 4`.

## Historical implementation status

This section records the original delivery. See [the independent remediation](../delivery/phase-5-independent-review.md) for the current finding-by-finding state.

Locked answers: **Q1=C**, **Q2=yes**, **Q3=B**, **Q4=A**. Delivery:
[`../delivery/phase-5-checkout.md`](../delivery/phase-5-checkout.md).
Phase 6 (`payment_link` issuance) is **not started**.

| Area | Status |
| --- | --- |
| Frozen `financing_plan_code` for customer fee + merchant commission/settlement | **Done** — origination uses allocation/contract freeze; `FinancingPlanCodeForInstallmentCount` removed from origination |
| `OfferPreparationMode` + preparation observer events | **Done** — model/API/events removed |
| Confirm re-check of Phase 3 plan + channel + cooperation agreement | **Done** — `RevalidateCheckoutOffer` → `frozenOriginationGatesStillHonorable` |
| Partner POS via Checkout Session (Q4=A) | **Done** — channel from terminal; POS uses session + `external_pos_gps_id` |
| Customer `PUT .../selection` + Hosted `credit_options` | **Done** — Decision/Offer only after customer selection; `POST .../start` removed |
| Ordered financing-plan resolution (Q1=C) | **Done** — `financing_plan_codes` first-fit |
| Delete legacy merchant credit-kind toggle (Q2=yes) | **Done** — admin routes + gate removed; Phase 3 eligibilities authoritative |
| Delete direct POS decision/contract routes | **Done** — `POST /checkout-decisions` and `.../contracts` removed |
| Wire `financing_plan` on checkout surfaces | **Done** on Hosted/Partner checkout responses; residual `repayment_plan` on some older customer list DTOs may remain until a later cleanup |
| Phone + OTP for online/POS (Q3=B) | **Done** — `payment_link` normal-login path deferred to Phase 6 |
| Swagger / `doc/api.md` / partner + frontend docs | **Done** for Phase 5 delivery |

## 0. User-locked decisions (not re-opened here)

- Merchant `PUT .../credit-kind` stays. It becomes **PreferredCreditKind**
  (UI default only, only if still valid). It is never **SelectedCreditKind**
  and never restricts the customer's options.
- No Offer/Decision before the customer's final selection. `OfferPreparationMode`
  paths that pre-build offers are deleted.
- `PurchaseChannel` ∈ {`online`, `pos`, `payment_link`}; server-trusted. Payment
  link issuance is Phase 6 (plumbing only now).
- FC is financial truth: `payment_pending` before redirect, activation only on
  authoritative FC result; existing event/reconcile/recovery kept.
- Phase 2 FinancingPlan is the source of installment count / upfront / schedule.
  Installment count ≠ CreditKind. The exact plan **version** is frozen on
  Decision/Offer/Contract.
- Phase 4 commission/fee/settlement/guarantee integrate into checkout; no
  recalculation from current policy for historical rows.
- No public release: delete obsolete APIs/models; no dual-read/backfill.
- Fail closed when a required `customer_financing_fee` policy is missing for a
  new purchase (zero only when a policy explicitly says zero). Historical
  repayment is unaffected.

## 1. Target flow (12 steps)

Consolidated from the phase brief and the locked decisions:

1. Merchant creates a Checkout Session (Partner API, terminal-authenticated).
   `purchase_channel` is set from trusted server context, never from the body.
2. Merchant optionally PUTs a **preferred** credit kind (stored only).
3. Customer is redirected to BNPL and authenticates.
4. BNPL binds the customer identity (identity boundaries in `AGENTS.md`).
5. BNPL lists **every** registered/enabled CreditKind of the customer's single
   active CreditScope with remaining amount, `spendable_amount_minor`,
   `purchase_allowed`, and a status/reason. No Decision, no exposure claim.
6. The preference is pre-selected in the UI only if that option is currently
   available; otherwise no default.
7. Customer selects one CreditKind and continues (idempotent, generation-fenced).
8. BNPL resolves the governing checkout policy + **one** FinancingPlan version
   for that kind (scope/merchant/channel/amount), the customer fee policy
   (fail closed), and merchant gates (agreement, plan + channel eligibility).
9. BNPL creates the Decision and Offer (allocation + installments + charges)
   freezing plan version, policy refs, channel, and fee rates.
10. Customer confirms: suspend/eligibility/admission re-checked; Contract is
    created `payment_pending`; PaymentAttempt + FC `CreatePayment`; redirect.
11. Only an authoritative FC result (Kafka / reconciliation) activates the
    Contract; commission, settlement plan and merchant entitlement follow.
12. Browser return is informational; merchant Verify / expiry / recovery /
    reconciliation finish the session lifecycle.

## 2. Reusable existing capabilities

| Capability | Location | Reuse note |
| --- | --- | --- |
| Session aggregate + status machine (`open → confirming → processing → verify_pending → verified_by_merchant`, cancel/expire/unavailable) | `pkg/core/model/checkout_session.go` | Keep as is. |
| Evaluation generation fencing, immutable per-generation Decisions (`checkout-session:<id>:g<n>`) | `checkoutsessionuc/evaluate.go`, `confirm.go` (`bumpEvaluationGenerationCAS`, `forceNewEvaluationGeneration`) | Reuse for **customer** re-selection. |
| Atomic "replace kind + clear decision + bump generation" | `repo.CheckoutSessionTxQueryer.ReplaceCreditKindAndInvalidateEvaluation` (`pkg/adapter/db/postgres/checkoutsessionrp`) | Repurpose for customer selection (rename column to `selected_credit_kind`). |
| Read-only per-kind availability preview (customer block, collections, scope gate, outlet, monthly cycle, account usable, capacity) | `checkoutsessionuc/credit_kinds_preview.go` | Base for step 5; extend with amounts and plan summary, iterate registry instead of hard list. |
| Scope / suspension gate | `pkg/core/purchasegate/gate.go`; called in preview, `decisionuc/create.go` (`CreditScopePurchaseBlockedDecisionReason`), and Confirm (`checkoutsessionuc/confirm.go` ~L217) | Already satisfies "re-check at Create and Confirm". |
| Spendable/remaining computation | `customercredituc/all_credits.go` (`GetAllSummaries`), `customercreditrs/serdser.go` | Reuse the same rules for checkout options. |
| Organizational guarantee check at checkout | `purchasegate.Guard.AssertNewCreditAllowed` → `AssertForOwner(0)` | Keep. |
| Decision creation (policy resolution, allocation, installments, charges, idempotency fingerprint) | `pkg/core/usecase/decisionuc/create.go`, `installments.go`, `fingerprint.go`, `idempotency.go` | Keep; feed plan version + channel. |
| Checkout policy runtime (first-match over owner/group/merchant scopes) | `policymanagementuc/checkout.go` (`CurrentCheckout`, `HistoricalCheckout`) | Keep; configuration shape changes (§3.6). |
| Activation-time schedule finalization reusing persisted fees | `contractuc/finalize_schedule.go` | Already "no recalculation"; feed FinancingSchedule. |
| Customer fee resolution per installment order with evidence | `policymanagementuc/customer_financing_fee.go` | Keep; change missing-policy behaviour (§3.7). |
| Commission quote pinning + settlement planning | `merchantsettlementuc/activation.go`, `model/merchant_commission_quote.go` | Keep; change plan-code source (§3.8). |
| Merchant Reference admission (outlet ACTIVE, channel presence) | `pkg/core/external/merchant/admission.go` (`AdmitNewCheckout`, `OutletRef.SupportsChannel` already maps `payment_link` → VIRTUAL) | Keep; pass real channel. |
| Purchase context (pos/online source resolution, outlet locking) | `decisionuc/purchase_context.go` | Extend for `payment_link`. |
| Confirmation saga, recovery, safe termination | `checkoutsessionuc/confirm_saga*.go`, `recover_confirming.go`, `terminate_safely.go`, `sagaexecutoruc` | Keep. |
| FC payment-pending contract, PaymentAttempt, CreatePayment, result consumer, reconciliation, expiry | `contractuc/create_payment_pending.go`, `checkout_payment_attempt.go`, `checkout_payment_session.go`, `financialcorepaymentresultuc/*`, `financialcorepaymentreconciliationuc/*`, `paymentattemptreconciliationuc`, `paymentattemptexpirationuc`, `contractuc/expire_payment_pending.go` | Keep untouched (locked). |
| Lifecycle outbox / inbox | `checkoutsessionuc/lifecycle_outbox.go`, `outboxpublisheruc`, `model/inbox.go` | Keep. |
| FinancingPlan + immutable versions + schedule DSL | `model/financing_plan.go`, `financingplanuc`, `financingplanrp`, admin `financingplanrs` | Source of plan terms. |
| Merchant financing-plan + channel eligibility (Phase 3) | `model/merchant_financing_eligibility.go`, `model/merchant_purchase_channel_eligibility.go`, `merchanteligibilityuc`, `merchantfinancingeligibilityrp`, `merchantpurchasechanneleligibilityrp` | Exists but **not enforced** at checkout (gap §3.5). |
| Agreement effectiveness | `model.Agreement.IsEffectiveAt`, `MerchantCooperationAgreementType` (`model/agreement.go`) | Needed for gate (§3.5). |
| Credit kind registry | `model/credit_kind_registry.go`, `credit_kinds` table | Use to enumerate options. |

## 3. Gaps vs target flow

> **Delivery note:** Gaps §3.1–§3.6, §3.8–§3.9, and §3.11 are **closed** in
> Phase 5. §3.7 was already closed as a Phase 4 leftover. §3.10 remains
> intentional (Q3=B: phone + OTP for online/POS). Text below is retained as the
> original audit evidence; do not treat struck items as open work.

### 3.1 Preference vs selection are conflated (steps 2, 6, 7) — ~~CLOSED~~

- `CheckoutSession.CreditKind` (`checkout_sessions.credit_kind`) is the single
  binding product, written only by the merchant via
  `checkoutsessionuc/partner_select_credit_kind.go` (`SelectCreditKind`).
- Hosted START refuses to proceed without it and must never override it:
  `select_credit_kind.go` (`requireSelectedCreditKindForStart`),
  `external_start.go` (`StartExternal`), and `types.go`
  (`GetExternalOutput.CreditKind` comment: "Hosted surfaces must never accept a
  browser…").
- Merchant PUT currently requires `expected_evaluation_generation`, bumps the
  generation, clears the Decision, and (in `on_create`) builds the Offer.
- There is **no customer selection API**.

### 3.2 Offers are pre-built (locked: delete)

- `OfferPreparationMode` (`model/offer_preparation_mode.go`) on
  `MerchantOutlet` and snapshotted on `CheckoutSession`; `on_create` builds the
  Decision/Offer inside the merchant PUT (`SelectCreditKind` →
  `prepareExternalOffer`), and START builds it for `on_start` before the
  customer has chosen anything (`ensureOfferPreparedForStartSession`).
- `CreatePartnerOutput.Offer` / `SelectCreditKindOutput.Offer` return offers to
  the merchant.

### 3.3 Checkout ignores Phase 2 FinancingPlan (steps 8, 9)

- Terms come from the checkout policy configuration
  (`policy/dynamicpolicy/checkout/configured/configuration.go`): inline
  `installment_count` (schema enum `[1,3,4]`, decoder accepts only 3/4 for
  installments, 1 for monthly) and `initial_payment_required`, which also picks
  the compiled evaluator (`v1` upfront, `v2` no-upfront, `v3` monthly).
- Schedules are hard-coded per evaluator (`checkout/v1|v2|v3/schedule.go`), not
  driven by `FinancingSchedule` (`at_purchase`, `months_after_purchase`,
  `next_jalali_month_start`). A published 5-installment plan cannot be sold.
- `doc/architecture/financing-plan.md` explicitly defers this integration to
  Phase 5 (`financing_plan_code` on the checkout configuration).
- No row stores which plan/version financed a purchase:
  `checkout_decision_allocations`, `decisions`, `contracts` have only
  `installment_count`.

### 3.4 Plan identity is derived from installment count (hard-coded)

- `model/repayment_plan_kind.go`: `RepaymentPlanFromInstallmentCount`,
  `FinancingIdentityFromInstallmentCount` (1 → monthly, 3/4/5 → installments),
  `FinancingPlanCodeForInstallmentCount` (→ `"pay_in_4"`, etc.).
- That derived code is the `financing_plan_code` fact for customer fee
  (`decisionuc/installments.go` L196), merchant commission and settlement
  (`merchantsettlementuc/activation.go` L161). Real plan codes are free-form
  (`pay_in_4_upfront`), so plan-scoped policy conditions written against real
  codes **never match**; two plans with the same count are indistinguishable.
- `model/merchant_financing_catalog.go`: only count 4 is requestable
  (`PayInFourInstallmentCount`); monthly is visible but never requestable.
- `model.ValidateFinancingPlanTerms` forces built-in kinds onto the count map.
- Wire labels `repayment_plan: pay_in_3|pay_in_4` in
  `checkoutsessionrs/serdser.go`, `hosted_external.go`, `swagger_schema.go`,
  `customerrs/serdser.go`, `customerrs/list_active_contracts.go`.

### 3.5 Merchant gates documented but not enforced (step 8)

- Checkout/Decision check only the legacy per-kind toggle
  `merchant_credit_kind_eligibilities` (`decisionuc/merchant_products.go`,
  `MerchantProfileQueryer.IsCreditKindEnabled`, admin
  `PUT /api/v1/admin/merchants/{id}/credit-kinds/{kind}` in `merchantrs`).
- Phase 3 `merchant_financing_eligibilities` and
  `merchant_purchase_channel_eligibilities` are only read/written by
  `merchanteligibilityuc`; no checkout path consults them, despite
  `external/merchant/admission.go` and
  `merchant-participation-agreements.md` ("Credit sales readiness") saying they
  gate origination.
- No effective `merchant_cooperation` agreement check exists anywhere in
  `decisionuc` / `checkoutsessionuc` / `contractuc`.

### 3.6 Purchase channel not trusted / not persisted end-to-end

- Partner checkout hard-codes `model.OnlinePurchaseChannel` in
  `checkoutsessionuc/evaluate.go` L92 and `admission.go` L124, L170.
- `checkout_sessions` has no `purchase_channel`; `contracts` has none either.
  Only `checkout_decision_allocations.purchase_channel` exists, constrained to
  `('pos','online')`.
- `model.MerchantTerminal` has no channel, so the server cannot tell an online
  integration terminal from a POS terminal.
- POS today runs through the direct `POST /api/v1/checkout-decisions` where the
  **client** supplies `purchase_context.type` and `external_pos_gps_id`
  (`decisionrs/serdser.go`), followed by
  `POST /api/v1/checkout-decisions/{id}/contracts` (`contractrs`). See
  `doc/api-consolidation-prerequisites.md`.
- `decisionuc.PurchaseContext.validate/sourceID/resolveMerchantOutlet` have no
  `payment_link` branch.

### 3.7 Customer fee fail-closed (Phase 4 leftover — closed)

`CurrentCustomerFinancingFees` now fails closed on `ErrNotConfigured`. Zero fee
requires an explicit effective policy. Historical repayment remains on
persisted `BaseFeeAmountMinor` / `installment_charges` and does not re-resolve
live fee policy.

### 3.8 Phase 4 integration points

- Commission/settlement policies resolve at activation
  (`merchantsettlementuc.QuoteActivation` → `assessCurrentQuote`) using
  `FinancingPlanCodeForInstallmentCount`. A missing commission/settlement
  policy is discovered only **after** FC payment success. Pre-validating these
  before the customer pays (Decision/Confirm) is required for fail-closed UX.
  The pinned-quote mechanism itself is correct and reusable.
- `merchant_commissions`, `merchant_commission_quotes`, and settlement plans
  carry `financing_plan_code`; the value must come from the frozen plan version.

### 3.9 Options UI data (step 5)

- `CreditKindPreview` returns only `Available`, `Reason`, `RepaymentPlan`,
  `InstallmentCount` — no remaining/spendable amounts or `purchase_allowed`.
- Kinds are hard-coded (`previewCreditKinds` in `credit_kinds_preview.go`,
  literal list in `external_get.go` L70) instead of the registry.
- Preview reports `MERCHANT_CREDIT_KIND_DISABLED` from the legacy toggle.

### 3.10 Customer authentication shape (step 3)

The hosted surface is unauthenticated (`/api/v1/checkout-sessions/:token`,
`checkoutsessionrs.RegisterCustomerToken`); identity comes from the
merchant-supplied phone (`CreatePartnerInput.CustomerPhone`, CRS
`ResolveByMobile`, `bindExternalCustomer`) and a checkout OTP that authorizes
the exact offer generation (`external_otp_*.go`, `external_confirm.go`). The
brief's step 3 says "normal login". See blocking question Q3.

### 3.11 Dead / legacy paths

- Internal-origin `UseCase.Start` / `UseCase.Get` (`start.go`, `get.go`) have no
  HTTP route; `InternalCheckoutSessionOrigin` exists only for them.
- `CheckoutSessionRequest.CreditKind` is documented as unused on Partner Create.
- `model.EffectiveCreditKind` silently defaults empty → installments.

## 4. Model and table changes

Schema edits go into `pkg/adapter/db/postgres/migrationsrp/000_schema.sql`
(no release → edit baseline; update `000_dev.sql` seed, invariants and
privilege registries, baseline checksum).

| Table / model | Change |
| --- | --- |
| `checkout_sessions` / `model.CheckoutSession` | Add `purchase_channel text NOT NULL CHECK (IN ('online','pos','payment_link'))`. Rename `credit_kind` → `selected_credit_kind` (NULL until customer selection; FK `credit_kinds`). Add `preferred_credit_kind text NULL` (FK `credit_kinds`) + `preferred_at`. Add `selected_at`. Drop `offer_preparation_mode` + `chk_checkout_sessions_offer_preparation_mode` + comment. `customer_phone_*` become optional or are dropped depending on Q3. POS source column (`external_pos_gps_id` or resolved only to `merchant_outlet_id`) per Q4. |
| `merchant_outlets` / `model.MerchantOutlet` | Drop `offer_preparation_mode` column, constraint, comment, `EffectiveOfferPreparationMode`. |
| `checkout_decision_allocations` / `model.CheckoutDecisionAllocation` | Add `credit_kind NOT NULL`, `financing_plan_id NOT NULL`, `financing_plan_version_id NOT NULL` (FK `financing_plan_versions`), `financing_plan_code` snapshot, `initial_payment_required`. Extend `purchase_channel` CHECK with `payment_link`. Keep `installment_count` with a constraint/trigger that it equals the version's count. This 1:1 checkout extension is where "frozen on Decision/Offer" lives — the generic `decisions` table keeps `policy_id/policy_version` only. |
| `contracts` / `model.Contract` | Add `purchase_channel NOT NULL`, `financing_plan_version_id NOT NULL` (FK), `credit_kind NOT NULL` (denormalized; must match credit account). |
| `merchant_commission_quotes`, `merchant_commissions`, `merchant_settlement_plans` | Add `financing_plan_version_id`; `financing_plan_code` filled from the frozen version. |
| `merchant_terminals` / `model.MerchantTerminal` | Add `channel` (`online`/`pos`) if Q4 option A is chosen. |
| `financing_plans` | Add admin-owned `merchant_requestable` (and, if Q1 option C, `priority`) to replace the hard-coded catalog rule. |
| `merchant_credit_kind_eligibilities` | Delete if Q2 confirms Phase 3 eligibilities are authoritative. |
| Checkout policy configuration (`configured.Configuration`, family schema) | Replace `installment_count` + `initial_payment_required` with `financing_plan_code` (Q1 A) or ordered `financing_plan_codes` (Q1 C). Keep TTL, window, max financed, grace, reminder. Evaluator choice derived from the plan version. |
| Checkout evaluators (`checkout/v1|v2|v3`) | Replace hard-coded schedules with one builder driven by `FinancingSchedule`; keep allocation math and activation-mode mapping (`initial_payment_required` → `after_initial_payment`, else `after_merchant_funding`). |
| `decisionuc.CreateInput` / fingerprint | Add plan version id and channel to inputs and `fingerprint.go`. |

## 5. API changes

### Keep (semantic change)

- `PUT /api/v1/partner/checkout-sessions/{checkout_session_id}/credit-kind`
  (the path parameter carries the public token) → stores
  `preferred_credit_kind` only. No generation bump, no Decision invalidation,
  no Offer, no `expected_evaluation_generation`. Allowed while the session is
  open; after customer selection it is stored but has no effect. Response no
  longer contains `offer`. Path is kept unchanged.

### Change

- `POST /api/v1/partner/checkout-sessions`: no `offer` in the response;
  `credit_kinds` preview removed from the merchant response (customer credit
  facts belong to the hosted boundary). Channel is derived server-side (Q4).
  `customer_phone` requirement depends on Q3.
- `GET /api/v1/partner/checkout-sessions/{checkout_session_id}`: expose `purchase_channel`,
  `preferred_credit_kind`; never customer credit facts.
- Hosted `GET /api/v1/checkout-sessions/{token}` (or its authenticated
  replacement per Q3): returns `credit_options[]` (`credit_kind`, `status`,
  public `reason`, `remaining_amount_minor`, `spendable_amount_minor`,
  `purchase_allowed`, plan summary: `financing_plan.code/name/installment_count/initial_payment_required`),
  `default_credit_kind` (= preference if available, else null),
  `selected_credit_kind`, `evaluation_generation`, and `offer` only after selection.
- Replace `repayment_plan` (`pay_in_N`) with a `financing_plan` object in
  checkout, contract, and customer contract-list responses.

### Add

- Customer selection: `PUT /api/v1/checkout-sessions/{token}/selection`
  (hierarchical, no dash) body `{ credit_kind, expected_evaluation_generation }`
  → validates availability, resolves plan, creates Decision/Offer, returns
  offer + new generation. Same kind is idempotent; a different kind bumps the
  generation (prior Decision stays immutable). Rejected while confirming or
  contract-linked.

### Remove

- `POST /api/v1/checkout-sessions/{token}/start` (START existed only to build
  the deferred offer; its read part merges into GET).
- Admin outlet offer-preparation surface (`merchantoutletrp.UpdateOfferPreparationMode`
  and any exposure in `merchantrs`/`merchantuc`).
- `GET|PUT /api/v1/admin/merchants/{id}/credit-kinds[/{kind}]` if Q2 = Phase 3 tables.
- `POST /api/v1/checkout-decisions` and
  `POST /api/v1/checkout-decisions/{id}/contracts` once POS runs through Checkout
  Session (Q4); their exclusive permissions and Swagger with them.
- OTP routes (`/{token}/otp-challenges`) only if Q3 = normal login for all channels.

Swagger (`gen/`), gateway allow-list, `doc/integration/partner-checkout*.md`,
`doc/frontend/bnpl-frontend*.md`, `doc/api.md` must be regenerated/updated.

## 6. Obsolete paths to delete

| Path | Files |
| --- | --- |
| OfferPreparationMode | `model/offer_preparation_mode.go`; fields/methods in `model/checkout_session.go`, `model/merchant_outlet.go`; `repo/merchant_outletrp.go` + `merchantoutletrp/{repo,query}.go` `UpdateOfferPreparationMode`; `checkoutsessionrp/query.go`; `merchantuc/{types,list_outlets}.go`; `merchantrs/{serdser,list_outlets}.go`; `checkoutsessionuc/{session,types,external_get,observer}.go`; `log/observer/checkout_session.go`, `log/event/checkout.go` (`OfferPreparation*` events); `invariants/privilege_registry.go`; `000_schema.sql`, `000_dev.sql`; related tests (`create_test.go`, `create_phone_test.go`, `partner_select_credit_kind_test.go`, `harness_test.go`, `product_query_integration_test.go`, `return_destination_constraint_integration_test.go`, `test/e2e/*`). |
| Merchant-side offer building | `SelectCreditKind` → `prepareExternalOffer`, `SelectCreditKindOutput.Offer`, `CreatePartnerOutput.Offer`, `ensureOfferPreparedForStart*`, `requireSelectedCreditKindForStart` (`select_credit_kind.go`), START use case (`external_start.go` `StartExternal`). |
| Count-derived plan identity | `model/repayment_plan_kind.go` (`RepaymentPlanKind`, `RepaymentPlanFromInstallmentCount`, `FinancingIdentityFromInstallmentCount`, `FinancingPlanCodeForInstallmentCount`); count coupling in `ValidateFinancingPlanTerms`; `PayInFourInstallmentCount` + `CatalogRuleForFinancingPlan` (`merchant_financing_catalog.go`); `checkout.RepaymentPlan` / `attachOfferFinancingIdentity`; `checkout.Registry.ForCreditKind` (installment-vs-monthly special case). |
| Hard-coded kind lists | `previewCreditKinds` (`credit_kinds_preview.go`), literal list in `external_get.go`. |
| Inline checkout terms | `installment_count` enum `[1,3,4]` / `initial_payment_required` in `configured/configuration.go`; per-evaluator hard-coded schedules in `v1|v2|v3/schedule.go`. |
| Legacy defaults | `model.EffectiveCreditKind`; `CheckoutSessionRequest.CreditKind`. |
| Unrouted internal origin | `checkoutsessionuc/start.go`, `get.go`, internal branches in `session.go`, `InternalCheckoutSessionOrigin` (verify no non-test caller first). |
| Legacy compiled checkout catalog | `checkout/catalog/*`, `resolveLegacyCheckout` in `policymanagementuc/checkout.go` — candidate: delete if no seed/test data references compiled refs (no dual-read). |
| Legacy merchant kind toggle | `merchant_credit_kind_eligibilities`, `repo/merchant_credit_kinds.go`, `merchantprofilerp/credit_kind_query.go`, `merchantuc/credit_kind_{list,set}.go`, `decisionuc/merchant_products.go` — subject to Q2. |
| Direct POS decision/contract APIs | `decisionrs`, `contractrs` `checkout-decisions` routes — subject to Q4. |

## 7. Non-blocking recommendations

- Pin the commission quote at Contract creation (Confirm, before FC) instead of
  activation, and pre-validate commission/settlement/customer-fee resolvability
  when building the Decision. Settlement **due date** anchor stays activation.
- Fail-closed customer fee (done as Phase 4 leftover): `ErrNotConfigured`
  refuses new purchase offer creation; map to a product-scoped Decision denial
  (e.g. `CUSTOMER_FINANCING_FEE_NOT_CONFIGURED`) so the customer may pick
  another kind.
- Enforce an effective `merchant_cooperation` agreement and approved channel
  eligibility in `decisionuc.Create` and the Confirm claim transaction
  (BNPL-local, inside Tx; Merchant Reference stays outside Tx).
- Add a concurrency test for customer re-selection racing Confirm, and for
  merchant preference PUT racing customer selection.

## 8. Blocking questions — LOCKED

These answers are locked for Phase 5 implementation. Do not re-open them.

**Q1 — Several FinancingPlans valid for one CreditKind: how is one chosen?**
**LOCKED = C** — Ordered candidate list, deterministic. Checkout policy lists
ordered `financing_plan_codes`; BNPL picks the first that is ACTIVE,
merchant-approved for this channel, and fits amount bounds; none → kind
unavailable. (A is the one-element case of C.)

**Q2 — Merchant gate source of truth.**
**LOCKED = yes** — Phase 3 `merchant_financing_eligibilities` (approved per
plan) + `merchant_purchase_channel_eligibilities` are authoritative. Delete the
legacy `merchant_credit_kind_eligibilities` toggle and its admin routes. The
hard-coded "only pay-in-4 is requestable, monthly never" rule becomes admin
flags; monthly requires an approved plan eligibility per merchant.

**Q3 — Customer authentication for online/POS checkout.**
**LOCKED = B** — Keep phone + checkout OTP for online/POS; normal login only
for `payment_link` (Phase 6).

**Q4 — Trusted channel source and POS scope.**
**LOCKED = A** — Add `channel` (`online`|`pos`) to `merchant_terminals` at
provisioning; Partner Create derives channel from the authenticated terminal;
POS sessions also carry `external_pos_gps_id`, mapped via the existing outlet
PHYSICAL mapping. `payment_link` is set only by Phase 6 issuance. POS moves
into Checkout Session in Phase 5 (delete direct `POST /api/v1/checkout-decisions`
and `.../contracts`).

---

## Complete vs remaining (delivery)

**Phase 5 delivery — COMPLETE** (locked Q1=C, Q2=yes, Q3=B, Q4=A)

- Origination fee/commission/settlement wired to frozen plan code.
- OfferPreparationMode remnants and `OfferPreparation*` observer events removed.
- Confirm revalidates Phase 3 plan/channel eligibility and cooperation agreement.
- Customer selection API (`PUT .../selection`); Partner preference-only credit-kind PUT.
- Partner POS via Checkout Session; terminal-derived `purchase_channel`.
- Direct `POST /checkout-decisions` (+ contracts) **deleted**.
- Legacy `merchant_credit_kind_eligibilities` admin surface **deleted**.
- Hosted `POST .../start` **deleted**; OTP retained for online/POS.
- Docs: architecture, audit, partner, frontend, delivery report updated.

~~Strike — previously listed as remaining, now done:~~

- ~~Finish Partner docs/frontend removal of `offer_preparation_mode` / START semantics.~~
- ~~Delete legacy `merchant_credit_kind_eligibilities` admin surface (Q2).~~
- ~~Remove deprecated `checkout-decisions` routes.~~
- ~~Regenerate swagger / refresh `doc/api.md`.~~
- ~~Bring fixtures onto `purchase_channel` / `selected_credit_kind`.~~

**Explicitly out of Phase 5 (Phase 6 — not started)**

- `payment_link` issuance and normal-login Hosted path for that channel.

**Optional follow-ups (non-blocking)**

- Finish residual customer-list `repayment_plan` → `financing_plan` wire migration.
- Pin commission quote earlier at Confirm (recommendation §7).
