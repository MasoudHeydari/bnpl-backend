# Credit scope lifecycle

## Purpose

**CreditScope** (`personal` | `organizational`) is an internal BNPL concept that
records which credit pool may fund **new** originations for a **CreditOwner**
(Iranian legal person). It is not a customer-facing product switch and must not
appear on public customer APIs or UIs.

| Scope | Meaning |
| --- | --- |
| `personal` | The owner draws from personal credit accounts on linked customer profiles. |
| `organizational` | The owner draws from organizational credit sponsored by a **BusinessPartner** through an **open membership**. |

See also [`credit-architecture.md`](credit-architecture.md) and
`pkg/core/model/credit_scope.go`.

## Persistence and invariants

Mutable scope state lives on `credit_owners`:

- `credit_scope` — `personal`, `organizational`, or `NULL` (never explicitly assigned; treated as personal while no open membership exists).
- `open_membership_id` — non-`NULL` while a membership is **open** (`pending`, `active`, `suspended`, `pending_termination`).

PostgreSQL enforces:

- `organizational` scope requires a non-`NULL` `open_membership_id`.
- At most one open membership per credit owner (application + unique constraints on memberships).

`CreditOwnerCreditState` (`pkg/core/model/credit_owner.go`) is the joined read model
used by the purchase gate and admin flows. It must pass `Validate()` before purchases
are allowed; inconsistent scope/membership pairs fail closed.

## Mutual exclusivity: personal vs organizational

Personal and organizational credit are **never active together** for the same
legal person:

- **Activation** or **scope transfer** to organizational expires the owner's
  active **personal** credit accounts before organizational scope is set
  (`businesspartnermembershipuc.Activate`, `Transfer`).
- **Termination** expires organizational credit accounts and returns scope to
  `personal` when obligations are cleared.

While an open membership exists (even `pending` or `suspended`), the owner cannot
join another organization or transfer scope. Only `terminated` memberships are closed.

## Purchase gate (read path)

`pkg/core/purchasegate` evaluates scope + open membership status:

| State | New purchases |
| --- | --- |
| No open membership | Allowed (personal) |
| Open + `active` + organizational scope | Allowed |
| Open + `pending` | Blocked (`membership_pending`) |
| Open + `suspended` | Blocked (`membership_suspended`) |
| Open + `pending_termination` | Blocked (`membership_pending_termination`) |
| Scope inconsistent with membership | Blocked (`scope_inconsistent`) |

Blocked purchases surface to customers only as generic
`credit_usage.status=restricted` with `reason=credit_usage_restricted` on credit
summary APIs. Internal reason codes must not be shown verbatim.

**Repayment** of existing installments is independent of the purchase gate unless
separate collections restrictions apply.

Customer credit summary (`customercredituc.GetSummary`) applies the gate after
building account capacity: `purchase_allowed` and `spendable_amount_minor` reflect
whether new credit use is permitted; see [`bnpl-frontend.en.md`](../frontend/bnpl-frontend.en.md).

## Governed scope transfer

Moving a credit owner from personal to organizational scope is an admin command:

- `POST /api/v1/admin/business-partners/{business_partner_id}/memberships/transfer-to-organizational-credit`
- Requires an approved **eligibility** decision for the credit owner.
- Blocked while `CreditOwnerObligations` reports open contracts, unpaid
  installments, in-flight payment attempts, or non-zero financed exposure
  (`pkg/core/model/credit_owner_obligations.go`).

Each successful transfer records a **`credit_scope`** decision on the credit owner
with reason `CREDIT_SCOPE_TRANSFERRED_TO_ORGANIZATIONAL`. Denied transfers record
`CREDIT_SCOPE_TRANSFER_DENIED_OPEN_OBLIGATIONS`.

Scope transfer is impossible while any membership is open except via the
membership lifecycle (submit → activate path).

## After organizational membership ends

When a membership **terminates** and organizational credit accounts are no longer
active, `purchasegate.Assess` may set `OrganizationalCreditEnded`. The customer
credit summary then presents organizational product rows that are not `active` as
**`not_assigned`** (not expired personal limits), so the UI does not imply a
usable organizational limit after the org relationship closed.

## Relationship to Financing Plan and Policy Maker

- **FinancingPlan** defines repayment arrangement per `credit_kind`; it does not
  reference CreditScope (see [`financing-plan.md`](financing-plan.md)).
- **Policy Maker** `credit_group` scope on checkout and initial-credit policies
  still keys off Policy Maker eligibility groups (`doc/credit-allocation.md`), not
  CreditScope. Scope chooses **which credit accounts** fund checkout; policies
  choose **terms and ceilings** within that pool.

## Phase boundaries

Phase 2 covers scope persistence, membership coupling, purchase gating, and
scope decisions. Phase 3 agreements and Phase 4 organizational payer settlement
are out of scope here; debtor/payer split is documented in
[`credit-architecture.md`](credit-architecture.md) and the proposed FC contract.