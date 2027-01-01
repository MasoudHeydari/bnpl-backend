# Credit group management (Policy Maker alignment)

## What “credit group” means

A **credit group** is a named, versioned eligibility bucket used by:

1. **Credit allocation** — who receives which fixed-limit (or future risk-based)
   grant per `credit_kind`.
2. **Policy Maker** — optional `credit_group` scope on `checkout` and
   `initial_credit_limit` policy assignments.

There is **no** hardcoded trusted-customer list or CSV import under `assets/`.
Group membership is administered through the credit allocation APIs and stored in
`credit_eligibility_entries` with immutable revision history.

See operational detail in [`doc/credit-allocation.md`](../credit-allocation.md)
and evaluator scope rules in [`policy-maker.md`](policy-maker.md).

## Credit allocation groups

| Concept | Storage / API |
| --- | --- |
| Group definition | `PUT /api/v1/admin/credits/groups/{group_code}` |
| Group membership | `PUT /api/v1/admin/credits/eligibility-entries` or bulk `POST .../eligibility/import` |
| Per-group limits | `PUT /api/v1/admin/credits/allocation/rules` with `scope=group` |
| Public default | `PUT /api/v1/admin/credits/allocation/defaults` (disabled at launch) |

Membership keys off **verified national code + canonical mobile** (CRS-checked
when processing grants). A person has at most one **current** group at a time;
`group_code: null` ends membership. Individual overrides use `scope=individual`
with an `eligibility_id`.

Resolution order at grant time: **individual** rule → **group** rule →
**default** rule. `disabled` on a named rule does **not** fall through to public
allocation.

## Batch import limits

`POST /api/v1/admin/credits/eligibility-entries/import` accepts a JSON array (not CSV).

| Setting | Env / config | Default |
| --- | --- | --- |
| Max items | `CREDIT_ELIGIBILITY_IMPORT_MAX_ITEMS` | 1000 |
| Max body | `CREDIT_ELIGIBILITY_IMPORT_MAX_BODY_BYTES` | 2 MiB |

The import is **atomic**: validation failure rolls back the whole batch.
The batch endpoint, single eligibility write and group metadata write require a
canonical nonzero UUID in `Idempotency-Key`. Reuse it for retries with the
same actor and ordered input. The first successful execution stores its exact
result in `admin_command_receipts`, in the transaction that appends group
membership and writes the audit outbox. A replay does not add history, enqueue
work or change the current group, even after a later removal or transfer.
Changing the actor, operation or payload for the same key returns
`409 IDEMPOTENCY_CONFLICT`. A genuinely new mutation uses a new UUID.
Configure via `configs/runtime.yaml` → `credit_eligibility.import_*`.

## Policy Maker `credit_group` scope

For checkout and initial-credit policies, callers supply applicable scopes from
trusted facts:

- `credit_owner` (internal `CreditOwnerID`)
- `credit_group` (existing group **code** from eligibility history)
- `merchant_profile` where supported
- always `global` / `*`

The runtime loads the owner's **current verified group** while holding the
allocation control fence (Phase 1); Phase 2 continues to use that lookup — it
does **not** substitute BusinessPartner or CreditScope as a policy scope.

Implications:

- Changing group membership or group rules may wake pending credit requests but
  does **not** automatically resize active accounts.
- Checkout policy still owns installment count / TTL / ceilings for matched
  assignments; FinancingPlan remains independent (see [`financing-plan.md`](financing-plan.md)).

## Permissions

Credit allocation admin routes require:

- `bnpl:credit:allocations:read:any`
- `bnpl:credit:allocations:manage:any`
- `bnpl:credit:requests:read:any` (request inbox)

Provision codes in Identity before enabling routes in production.

## Distinction from organizational credit

| Mechanism | Purpose |
| --- | --- |
| Credit group | Policy and allocation targeting for **personal** (and shared) credit programs |
| BusinessPartner membership + CreditScope | **Organizational** sponsorship pool |

A bank employee group for higher personal limits is orthogonal to joining an
employer's organizational credit program. An owner cannot hold open org
membership while treating credit as purely personal; scope transfer and
membership activation enforce exclusivity.

## Operations

- Named group or rule changes trigger re-evaluation of affected **pending**
  credit requests (worker lease); they do not rewrite active limits.
- Default public allocation stays **disabled** until risk-based assessor exists;
  `fixed_limit` is the only grant strategy in production configuration.
- PII: national code and mobile appear only on privileged admin paths; never in
  customer credit responses or audit payloads exposed to browsers.