# Business partner membership lifecycle

## Aggregate

`BusinessPartnerMembership` links one **CreditOwner** to one **BusinessPartner**
for organizational credit (`pkg/core/model/business_partner_membership.go`).

Rules:

- **At most one open membership** per credit owner (`IsOpen()` statuses below).
- Open membership **blocks** another org membership and **blocks credit scope
  transfer** until terminated.
- Personal and organizational credit accounts are **mutually exclusive** while
  scope is organizational; activation expires personal accounts.

`LastDecisionID` on the membership row points at the decision that produced the
current status when the transition recorded a Decision.

## Statuses

| Status | Open? | New purchases | Repayment / debt settlement |
| --- | --- | --- | --- |
| `pending` | yes | no | existing obligations only |
| `active` | yes | yes (when scope is organizational) | allowed |
| `suspended` | yes | no | allowed; credit summary may still show limit/remaining with `purchase_allowed=false` |
| `pending_termination` | yes | no | allowed while draining |
| `terminated` | no | no | historical; scope returns personal |

`PurchaseAllowed()` on the model is true **only** for `active`. Checkout and
`purchasegate` apply the same rule together with scope consistency.

### Allowed transitions (state machine)

```text
pending -> active | terminated
active -> suspended | pending_termination | terminated
suspended -> active | pending_termination | terminated
pending_termination -> active | suspended | terminated
terminated -> (final)
```

Moving to `terminated` additionally requires `CreditOwnerObligations` to be
empty (no open contracts, unpaid installments, in-flight payment attempts,
unreleased checkout claims, or exposure). That check is use-case logic, not
encoded in `CanTransitionTo`.

## Admin commands

Base path: `/api/v1/admin/business/partners/{business_partner_id}/memberships`

(`pkg/adapter/restful/gin/businesspartnerrs/resource.go`)

| Command | HTTP | Notes |
| --- | --- | --- |
| List | `GET .../memberships` | Empty list → `200` with `[]` |
| Approve eligibility | `POST .../memberships/eligibility` | Records an approved eligibility `Decision` targeting `credit_owner`; requires `credit_owner_id` + `command_id` |
| Submit | `POST .../memberships` | Creates `pending`; requires `credit_owner_id` + approved eligibility `decision_id` |
| Activate | `POST .../{membership_id}/activate` | `pending` → `active`; sets organizational scope; expires personal accounts |
| Suspend | `POST .../{membership_id}/suspend` | `active` → `suspended` |
| Reactivate | `POST .../{membership_id}/reactivate` | `suspended` → `active` |
| Request termination | `POST .../{membership_id}/request-termination` | → `pending_termination` |
| Cancel termination | `POST .../{membership_id}/cancel-termination` | → prior `active` or `suspended` |
| Terminate | `POST .../{membership_id}/terminate` | → `terminated` when obligations clear |
| Transfer scope | `POST .../transfer-to-organizational` | Personal → organizational when no open membership yet; separate eligibility decision |

Management commands that mutate status carry a client **`command_id`** (UUID) for
idempotency; replays return the stored outcome (`Output.Replayed`).

## Preconditions (fail closed)

Before activation or scope transfer, outside the DB transaction:

1. **Identity organization** for the partner remains valid (partner create-time
   validation; partner must be `active`).
2. **Guarantee**: `EnsureActiveGuarantee` must succeed (see
   [`business-partner-integration.md`](business-partner-integration.md)).
3. **Open obligations** on the credit owner must be zero for activation,
   termination, and scope transfer.

Inside the transaction: row locks on membership and credit owner, decision replay
fingerprints, and atomic persistence of membership + scope + decisions.

## Decisions recorded

| Transition | Decision type | Typical outcome / reason |
| --- | --- | --- |
| Submit membership | `eligibility` | approved / denied |
| Activate | `eligibility` | approved (`MEMBERSHIP_ACTIVATED`) |
| Activate denied (obligations) | `membership` | denied (`MEMBERSHIP_ACTIVATION_DENIED_OPEN_OBLIGATIONS`) |
| Suspend | `restriction` | `restricted` (`MEMBERSHIP_SUSPENDED`) |
| Reactivate | `restriction` | `unrestricted` (`MEMBERSHIP_REACTIVATED`) |
| Request / cancel termination | (status-only commands) | no Decision on some paths; membership decisions for terminal states |
| Terminate | `membership` | approved (`MEMBERSHIP_TERMINATED`, account expiry reasons) |
| Terminate denied (obligations) | `membership` | denied (`MEMBERSHIP_TERMINATION_DENIED_OPEN_OBLIGATIONS`) |
| Scope transfer | `credit_scope` | approved / denied (`CREDIT_SCOPE_*` reasons) |

Stable reason codes: `pkg/core/model/membership_reason_code.go`.

## Customer-visible effects

Public APIs **must not** expose membership status or CreditScope.

Effects are projected indirectly:

- **Purchase gate** → `purchase_allowed=false`, `credit_usage_restricted`, zero
  `spendable_amount_minor` while membership blocks purchases.
- **Suspension** → repayments still allowed; UI should not hide limit/remaining
  capacity for education (see frontend credit summary section).
- **After termination** → organizational credit rows trend to `not_assigned` on
  `GET /api/v1/customer-credit` when organizational credit ended.

## Use-case package

Implementation: `pkg/core/usecase/businesspartnermembershipuc` (`submit`,
`activate`, `suspend`, `termination`, …).

Tests rely on `guaranteefixture` and Identity noop/grpc fakes; integration tests
lock obligation counting against real Postgres where present.