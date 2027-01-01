# Financing Plan

A **Financing Plan** is a first-class domain concept (Phase 2) describing one
repayment arrangement for a credit kind: how many installments, whether the
first one is due at purchase, and when each installment falls due.

It is intentionally **independent from Policy Maker**:

| Concern | Owner |
| --- | --- |
| What the repayment arrangement is (count, upfront, schedule) | Financing Plan |
| Who is eligible, which scope/group may use which terms | Policy Maker (checkout and initial-credit policies) |

## Model

- `FinancingPlan` (`financing_plans`): `id`, `code` (unique, `^[a-z][a-z0-9_]{0,63}$`),
  `name`, `credit_kind`, `status` (`draft` | `active` | `retired`),
  `current_version` (0 until first activation), `catalog_visible`,
  `catalog_requestable`, `created_at`, `updated_at`.
- `FinancingPlanVersion` (`financing_plan_versions`): `id`, `plan_id`, `version`
  (1, 2, ... per plan), `installment_count` (1..12), `initial_payment_required`,
  `schedule` (JSON), `created_by`, `created_at`, `published_at`, `published_by`.
- `FinancingSchedule`: one entry per installment with `sequence`, `due_kind`
  (`at_purchase`, `months_after_purchase` with `months`, `next_jalali_month_start`).
  When omitted at version creation the canonical monthly schedule is derived.

Typed IDs: `model.FinancingPlanID`, `model.FinancingPlanVersionID`.

### Examples (data, not hardcoded activation)

| Arrangement | Credit kind | `installment_count` | `initial_payment_required` | Derived schedule |
| --- | --- | --- | --- | --- |
| Monthly | `pay_next_month` | 1 | false | `next_jalali_month_start` |
| 3, no upfront | `pay_in_installments` | 3 | false | +1, +2, +3 months |
| 4, first at purchase | `pay_in_installments` | 4 | true | at purchase, +1, +2, +3 |
| 5, no upfront | `pay_in_installments` | 5 | false | +1 ... +5 months |
| 5, upfront | `pay_in_installments` | 5 | true | at purchase, +1 ... +4 |

Nothing is activated by code: every plan starts as a draft and an administrator
must publish a version and activate the plan.

`FinancingIdentityFromInstallmentCount` / `RepaymentPlanFromInstallmentCount`
now include 5 (`pay_in_5`). For built-in credit kinds a version's count must
project to a known financing identity of that kind (count 1 finances
`pay_next_month`; 3, 4, 5 finance `pay_in_installments`).

## Lifecycle and immutability

```text
draft plan --create version--> draft version --publish--> published version (immutable)
draft plan --activate(published version)--> active (current_version = N)
active --activate(newer published version)--> active (current_version = M)
draft | active --retire--> retired (terminal)
```

- A version is a draft until `PublishVersion`. Publication is one-time and
  records `published_at` / `published_by`; publishing again is a 409.
- Terms are never editable after insert (to change terms, create a new
  version). The trigger `guard_financing_plan_version_update` (same pattern as
  `guard_policy_version_update`) allows exactly one transition per row:
  `published_at` and `published_by` from NULL to set, with every other column
  unchanged. It is registered in the invariants registry with its function
  SHA-256. The Runtime role has no DELETE.
- `ActivatePlan` requires a published version of that plan, a plan that is not
  retired, and a credit kind that is financially enabled. It is repeatable to
  move an active plan to a newer published version and idempotent for the
  current version.
- Retire is terminal and idempotent; versions stay readable.
- Plan row locks (`SELECT ... FOR UPDATE`) serialize version numbering,
  publication, activation, and retirement. Each use case path is one
  `Conn` -> `Tx` unit of work.

## Credit kind registry

- `credit_kinds` table (`code`, `display_name`, `enabled`,
  `requires_evaluator_version`) is seeded in `000_schema.sql` with
  `pay_in_installments` and `pay_next_month`.
- Every `credit_kind` column (`credit_accounts`, `credit_requests`,
  `credit_allocation_rules`, `checkout_sessions`,
  `merchant_credit_kind_eligibilities`, `financing_plans`) now has a foreign key
  to `credit_kinds(code)` instead of `CHECK (credit_kind IN (...))`.
- `model/credit_kind_registry.go` is the in-process mirror.
  `CreditKind.IsValid()` means "registered"; `CreditKind.IsEnabled()` means
  "financially active". `RegisterCreditKind` adds kinds from code.
- Adding a new kind needs: (1) a `credit_kinds` row through a reviewed
  migration (Runtime has SELECT only), (2) `model.RegisterCreditKind` in
  application code, and (3) registration of its Checkout Policy evaluator
  **before** `Enabled` is set. A registered but disabled kind may be referenced
  by schema data and draft plans but cannot be activated (`ActivatePlan`
  returns 409) and cannot finance customers.
- Phase 2 ships the registry + FK foundation with **two built-in financially
  active products** (`pay_in_installments`, `pay_next_month`). Checkout Policy
  evaluator wiring, merchant credit-kind preview, and some allocation helpers
  still assume those two products. A third product is therefore a reviewed
  migration **plus** evaluator/API work — not a registry-only flip. Full
  product-surface genericity remains a later phase; FinancingPlan admin can
  already model installment counts 1–12 for enabled kinds.

## HTTP API (admin, `/api/v1/admin/financing-plans`)

| Method | Path | Permission |
| --- | --- | --- |
| GET | `/admin/financing-plans` (`status`, `credit_kind`, `limit` 1-100, `after`) | `bnpl:financingplans:read:any` |
| POST | `/admin/financing-plans` | `bnpl:financingplans:manage:any` |
| GET | `/admin/financing-plans/{financing_plan_id}` | read |
| POST | `/admin/financing-plans/{financing_plan_id}/versions` | manage |
| GET | `/admin/financing-plans/{financing_plan_id}/versions/{financing_plan_version_id}` | read |
| POST | `/admin/financing-plans/{financing_plan_id}/versions/{financing_plan_version_id}/publish` | manage |
| POST | `/admin/financing-plans/{financing_plan_id}/versions/{financing_plan_version_id}/activate` | manage |
| POST | `/admin/financing-plans/{financing_plan_id}/retire` | manage |

Actors come from the authenticated context (`x-auth-subject-id`), never from
bodies. Every mutation above requires a canonical nonzero UUID in
`Idempotency-Key`. Command receipt lookup is fenced before plan row locks.
Publication, activation, retirement and draft creation save their exact result
in the same transaction. An exact retry is independent of later plan state.
In particular, retrying an earlier activation cannot reset the current version;
an intentional move to another still-eligible published version requires a new
key. Conflicting reuse returns `409 IDEMPOTENCY_CONFLICT`. An empty list is `200` with `plans: []`. See the frontend note in
[`doc/frontend/financing-plan.fa.md`](../frontend/financing-plan.fa.md).

The gateway route allow-list does not enumerate individual admin routes in this
repository (no per-path admin entries exist for policies or credit allocation
either), so no Envoy change is required; Identity/FC must add the two new
permission codes to its catalog.

## Integration with Policy Maker and checkout

The plan defines the repayment terms, while existing Policy Maker evaluations
still decide eligibility for the customer, credit scope and purchase. No new
dynamic policy family was added. The same merchant/version approval is checked
for online, POS and Payment Link purchases. Purchase-channel admission is
additionally required; approving a financing plan alone does not open a channel.

- Discovery and application are separate plan settings. A hidden plan cannot
  be requestable. An active published plan can be visible without being
  requestable (including the seeded monthly plan). The installment count
  does not grant catalog privileges. Trusted staff can explicitly provision
  the active version of a visible, non-self-service plan. This still records
  a merchant-specific approval and does not override checkout policy.
- An eligibility application carries the plan code and exact
  `financing_plan_version_id` reviewed by the merchant. Admin decisions
  name the merchant profile, plan and same version. Both mutations take a
  nonzero `command_id` and preserve the original result on exact retry.
- A merchant can be approved for an exact version without being locally
  purchase-ready. The catalog reports `visible`, `requestable`, `approved`,
  and `enabled` separately. `enabled` describes local readiness, not a
  specific offer or customer decision; new commitments recheck current
  Policy Maker, commercial, channel and outlet conditions.
- Changing only the plan display label does not change the pinned version.
  Activating a different version never inherits approval, even with identical
  terms; a change to count, upfront amount semantics or cadence requires
  current approval. Old approvals, decisions, receipts and contracts are
  readable and remain bound to the original version.
- New activations and commitments require a schedule implemented by the
  registered checkout evaluator. The current supported schedules are
  consecutive Jalali monthly terms (with the optional first immediate
  payment) and one payment at the start of the next Jalali month. Merely
  storing an authored schedule does not make it executable. Unsupported
  published schedules fail closed for new purchases; this does not rewrite
  historical terms.

## Checkout public identity

Managed checkout projects `financing_plan.code`, `version`, `installment_count` and `initial_payment_required` from the exact selected or frozen financing version. Contract reads use the version referenced by the historical contract; later publication or activation does not alter prior offers or contracts. No internal version UUID is added to the Hosted payload. A legacy offer without an authoritative version omits plan identity rather than inventing it from a count. Projecting a version does not activate additional credit products or new schedule semantics.
