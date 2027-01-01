# Decision architecture (Phase 2 extensions)

## Two decision families (unchanged from Phase 1)

Policy Maker Phase 1 established a split documented in
[`policy-maker.md`](policy-maker.md#decision-architecture):

| Kind | Purpose | Examples |
| --- | --- | --- |
| **Governance decisions** | Who changed policy configuration | publish, activate, reorder |
| **Business decisions** | Authoritative outcomes for origination and credit | checkout approval, limit grant, restriction |

Phase 2 **reuses** the same `decisions` table, outbox, and admin evidence APIs.
It does **not** record a Decision for every SQL statement, retry, or technical
command receipt.

**Not decisions:** policy command receipts, simulation, draft edits, predicate-only
checks, internal transaction boundaries.

## When Phase 2 writes a Decision

Record a business Decision when the outcome **changes durable customer or owner
state** that other subsystems must cite later:

| Domain | Decision types | Outcomes |
| --- | --- | --- |
| Credit allocation / requests | `credit_limit`, `eligibility` | `limit_set`, `approved`, `denied`, … |
| Collections / usage | `restriction` | `restricted`, `unrestricted` |
| Checkout / contracts | `contract_approval`, `eligibility` | `approved`, `denied`, … |
| Membership lifecycle | `eligibility`, `restriction`, `membership` | see below |
| Credit scope | `credit_scope` | `approved`, `denied` |
| Policy admin | `policy_governance` | governance only |

### Membership mapping (reuse vs new type)

`pkg/core/model/decision.go` documents the mapping:

- Submit / accept membership → **`eligibility`** (`approved` / `denied`)
- Suspend / reactivate → **`restriction`** (`restricted` / `unrestricted`)
- Credit limit expiry tied to org exit → **`credit_limit`** where applicable
- `pending_termination`, final **`terminated`**, termination denied for open
  obligations → **`membership`** with `approved` or `denied` and stable reason codes

Reason codes for Phase 2 lifecycle live in `pkg/core/model/membership_reason_code.go`
(for example `MEMBERSHIP_SUSPENDED`, `MEMBERSHIP_TERMINATION_DENIED_OPEN_OBLIGATIONS`,
`CREDIT_SCOPE_TRANSFERRED_TO_ORGANIZATIONAL`).

### Credit scope decisions

- **Target type:** `credit_owner` (`CreditOwnerID`)
- **Type:** `credit_scope`
- **Outcomes:** `approved` | `denied` only

Scope decisions are **internal**. They are not exposed on customer APIs; customer
impact is projected via credit summary and purchase gate only.

## Target types (Phase 2 additions)

| `DecisionTargetType` | Entity |
| --- | --- |
| `business_partner` | `BusinessPartnerID` |
| `business_partner_membership` | `BusinessPartnerMembershipID` |
| `credit_owner` | `CreditOwnerID` (scope transfers) |

Existing target types (`customer_profile`, `contract`, `checkout_key`, …) are
unchanged.

## Policy identity on business decisions

Checkout, limit grants, and collection default entry continue to persist managed
policy references (`policy_id` + `policy_version`) on the same Decision row for
historical re-resolution (`Runtime.PolicyResolver` in policy-maker doc).

Membership and credit_scope decisions may reference eligibility or restriction
decisions by id (for example `EligibilityDecisionID` on submit) without
replacing managed policy evidence where applicable.

## Idempotency

Membership management commands accept a **`command_id`**. The use case stores a
fingerprint and returns the prior `Decision` + membership state on replay
(`businesspartnermembershipuc` + decision query helpers).

Credit request grants and checkout decisions retain their existing idempotency
keys from Phase 1.

## Fail closed

- Unknown decision type, outcome, or target → reject at persistence boundary.
- Policy resolution failure during origination → operation fails; no implicit allow.
- Purchase blocked by scope → checkout may surface `CREDIT_SCOPE_PURCHASE_BLOCKED`
  on the decision reason channel server-side; public API remains generic.

## What readers should use where

| Question | Source |
| --- | --- |
| Checkout denial / offer terms | Checkout `contract_approval` / eligibility decisions + policy evidence |
| Why limit was granted | `credit_limit` decision + `credit_transactions` journal |
| Why purchases blocked | `restriction` decisions + live collections evaluation + **purchase gate** (may not always have a fresh Decision per read) |
| Why membership changed | `membership` / `restriction` / `eligibility` decisions with membership reason codes |
| Why scope moved | `credit_scope` decision on `credit_owner` |

Admin evidence: `bnpl:decisions:read:any` (unchanged). Customer-facing apps must
not call decision APIs for membership or scope detail.

## Related packages

- Model: `pkg/core/model/decision.go`, `membership_reason_code.go`
- Create/path: `pkg/core/usecase/decisionuc`
- Membership: `pkg/core/usecase/businesspartnermembershipuc`
- Grants: `pkg/core/usecase/customercredituc`, `creditallocationuc`
- Purchase enforcement: `pkg/core/purchasegate`