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
| Submit | `POST .../memberships` | Creates `pending`; requires `credit_owner_id`, `eligibility_decision_id`, and `command_id` |
| Activate | `POST .../{membership_id}/activate` | `pending` → `active`; sets organizational scope; expires personal accounts |
| Suspend | `POST .../{membership_id}/suspend` | `active` → `suspended` |
| Reactivate | `POST .../{membership_id}/reactivate` | `suspended` → `active` |
| Request termination | `POST .../{membership_id}/request-termination` | → `pending_termination` |
| Cancel termination | `POST .../{membership_id}/cancel-termination` | → server-recorded prior `active` or `suspended`; no `restore_status` input |
| Terminate | `POST .../{membership_id}/terminate` | → `terminated` when obligations clear |
| Transfer scope | `POST .../transfer-to-organizational` | Personal → organizational when no open membership yet; separate eligibility decision |

All nine commands require a client **`command_id`** (UUID), including
approval, submission, request, and cancellation. The durable receipt hashes
the actor, partner, action, target, and other material inputs and stores the
exact original result. A repeated command returns that result, not a relabelled
version of the current membership. Changed inputs conflict. An authorization
check still applies on replay. A recorded denial about open obligations is
replayed from its stored outcome; technical failures are not receipts.

Eligibility is bound to the exact **CreditOwner and BusinessPartner** and is
consumed by one membership, even after termination. A fresh approval is needed
for a future membership. Admins cannot supply the prior status of a termination
request: entering the drain captures the actual current status; cancellation
restores it and clears the request metadata atomically.

## Preconditions (fail closed)

Eligibility approval, activation, transfer, and reactivation check Identity
outside the database transaction. A successful replay skips that check. Before
committing, the use case revalidates the BNPL partner and its guarantee under
the same partner fence used for capacity changes. Cancellation restoring an
active state also rechecks local validity. Row fences are acquired in order:
command, owner, partner, membership; credit-account mutation follows those
fences. No Identity call occurs inside a transaction.

Open obligations block activation, transfer, and termination. Release and
repayment do not depend on achieving a newly active membership. Membership
identity and state progression are guarded in PostgreSQL. At commit the
partial unique index and reciprocal deferred checks allow exactly one
matching open membership, aligned with the owner's current scope. Closed
memberships and their original eligibility cannot be rewritten.

## Decisions recorded

| Transition | Decision type | Typical outcome / reason |
| --- | --- | --- |
| Approve eligibility | `eligibility` | approved for the exact owner and partner |
| Submit membership | no new Decision | consumes the existing approval |
| Activate | `membership` | approved (`MEMBERSHIP_ACTIVATED`) |
| Activate denied (obligations) | `membership` | denied (`MEMBERSHIP_ACTIVATION_DENIED_OPEN_OBLIGATIONS`) |
| Suspend | `restriction` | `restricted` (`MEMBERSHIP_SUSPENDED`) |
| Reactivate | `restriction` | `unrestricted` (`MEMBERSHIP_REACTIVATED`) |
| Request / cancel termination from or to active | `restriction` | `restricted` / `unrestricted`; suspended-only moves leave purchase permission unchanged |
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
## خلاصهٔ عملیاتی

هر فرمان عضویت `command_id` مستقل دارد. تکرار همان فرمان با همان مدیر و
ورودی‌ها، نتیجهٔ ثبت‌شدهٔ همان فرمان را برمی‌گرداند؛ وضعیت فعلی عضویت را
به جای پاسخ قبلی نمی‌نشاند. تأیید صلاحیت فقط برای همان شخص و همان شریک
معتبر است، یک بار مصرف می‌شود و بعد از خاتمه هم آزاد نمی‌شود. لغو خاتمه
فقط وضعیت ثبت‌شده پیش از درخواست را برمی‌گرداند و تعلیق را رفع نمی‌کند.
اعتبارسنجی هویت بیرون تراکنش است، اما فعال‌بودن شریک و اعتبار ضمانت پیش از
ثبت، زیر قفل همان شریک دوباره بررسی می‌شود.
