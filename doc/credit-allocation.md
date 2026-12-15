# Credit allocation and durable credit requests

## Scope and ownership

`CreditOwner` remains the legal-person credit owner; `CustomerProfile` remains the account identity. Each product has its own CreditAccount, and another customer account may only enroll in existing usable shared credit. An import never creates an authoritative person, a CustomerProfile or a credit balance. Eligibility is indexed by national code; Customer supplies the verified code when processing. Do not put the raw code in customer responses, audit metadata or logs. The new administration endpoints are privileged; apply the deployment's existing PII access controls.

Both default rules are initially `disabled`. A person not covered by a configured rule can submit a request successfully; they do not receive a default limit. Group membership is single and versioned. An already bound verified person can use their person rule through another verified account. Ambiguous or missing Customer evidence fails closed. An individual rule wins over the current group rule and then the default rule. `inherit` removes the named override; `disabled` defers; `deny` terminates a request explicitly. Disabled groups do not fall through to public allocation. Group changes do not mutate active accounts.

`fixed_limit` is permitted only for group and individual scopes. `currency` is mandatory for allocation commands; only `IRR` is supported. `fixed_limit` uses the selected rule's amount subject to the selected managed initial-credit policy's currency, maximum and validity. `risk_based` is reserved and rejected at configuration time. Future work must use the existing `creditassessment.Client` port, fetch and validate signals outside transactions, calculate a governed versioned result, and recheck the rule and request lease before commit. The legacy policy preview is not risk scoring and is not used to grant requests. No default fixed amount is substituted for missing signals. Financial Core remains the payment/money authority.

## Customer Identity Trust Contract

The owning Customer Service team confirmed these semantic guarantees for
`CustomerReferenceService.ResolveCustomerBySubject`, consumed by the BNPL
Core `customer.SubjectResolver` port:

- Customer reads current Identity evidence on **every request**. It does not
  reuse stale identity data or derive the national code from a phone number.
- If present, the national code comes from Identity, is verified for the
  **exact requested Subject**, and is returned only while the verification is
  valid and the Subject has an active link to the natural person.
- Once that link is revoked, Customer does not return its former national code.
- Multiple verified Subjects actively linked to the same person receive the
  same national code, even if they have different Customer IDs.

Customer Service owns the accuracy, freshness, and revocation semantics of this
evidence. BNPL supplies the Subject from trusted authentication and relies on
Customer for national-code verification; it does not call Identity directly
to verify the code in this credit flow. BNPL still owns authorization,
eligibility, shared-credit scope, allocation, and denial. Missing evidence is
not an identity mismatch and must not grant credit or trigger a default rule.
Treat the code as sensitive and never log it or expose it to clients.

This consumer trust contract is not evidence that a deployed provider satisfies it. A passing BNPL
Fake test checks our reactions to configured replies, not the real Customer
and Identity behavior. Use the provider-supplied Customer Proto already in the repository. Validate freshness, revocation, and same-person behavior against the real services before claiming end-to-end conformance.

## Administration

All paths below have `/api/v1/admin` prefix. Gateway injects authenticated admin subject, tenant, context and permissions. Identity/FC must provision the three new permission codes before use. Never allow public access to these headers. Rules and memberships are immutable revisions, not in-place rewrites. Administrative writes create an audit outbox record with actor and resource identifiers.

| Method | Path | Permission |
|---|---|---|
| GET | `/credits/groups` | `bnpl:credit:allocations:read:any` |
| PUT | `/credits/groups/{group_code}` | `bnpl:credit:allocations:manage:any` |
| GET | `/credits/eligibility` | `bnpl:credit:allocations:read:any` |
| GET | `/credits/eligibility/{eligibility_id}` | `bnpl:credit:allocations:read:any` |
| PUT | `/credits/eligibility` | `bnpl:credit:allocations:manage:any` |
| POST | `/credits/eligibility/import` | `bnpl:credit:allocations:manage:any` |
| GET | `/credits/allocation/rules` | `bnpl:credit:allocations:read:any` |
| PUT | `/credits/allocation/rules` | `bnpl:credit:allocations:manage:any` |
| GET | `/credits/allocation/defaults` | `bnpl:credit:allocations:read:any` |
| PUT | `/credits/allocation/defaults` | `bnpl:credit:allocations:manage:any` |
| GET | `/credits/requests` | `bnpl:credit:requests:read:any` |

Create group `bank_employees` with `PUT /credits/groups/bank_employees`:

```json
{"name":"Bank employees","enabled":true}
```

Set its installment credit to 50 million toman (500 million IRR):

```json
{"scope":"group","group_code":"bank_employees","credit_kind":"pay_in_installments","currency":"IRR","strategy":"fixed_limit","fixed_amount_minor":500000000}
```

Use a separate rule for `pay_next_month`. No inference between products. A group without a rule for a product inherits the default unless disabled. A single-person `PUT /credits/eligibility` takes `national_code` and nullable `group_code`; null ends membership. `POST /credits/eligibility/import` accepts a JSON array, not CSV or multipart. The default limits are 1,000 items and 2 MiB; configure `CREDIT_ELIGIBILITY_IMPORT_MAX_ITEMS` and `CREDIT_ELIGIBILITY_IMPORT_MAX_BODY_BYTES`. The whole import is atomic. Group metadata writes, single eligibility writes
and batch imports also require a canonical nonzero UUID in `Idempotency-Key`;
replay with the same key preserves later membership revisions and never repeats
an audit event. Use a new key for an intentional change.

```json
[{"national_code":"0012345678","group_code":"bank_employees"}]
```

Use the returned entry ID in an individual rule (valid before registration):

```json
{"scope":"individual","eligibility_id":"00000000-0000-4000-8000-000000000001","credit_kind":"pay_in_installments","currency":"IRR","strategy":"fixed_limit","fixed_amount_minor":750000000}
```

The example ID is a placeholder. An `inherit` revision with zero amount removes the override. `GET /credits/eligibility?group_code=bank_employees&limit=100&after=<uuid>` uses the last entry ID as cursor. `GET /credits/requests?credit_kind=pay_in_installments&limit=100&before=<RFC3339>` returns pending/processing requests; timestamp filtering is inclusive, not a unique cursor.

## Customer request lifecycle

`POST /api/v1/customer-credit/initiate` submits both offered registry products; `?credit_kind=...` submits one. At most one request is open per owner, currency and product. Every request freezes the funding scope, its generation, and the organizational membership when applicable. These are not public fields. The originating account receives only the request ID, status, requested time, and safe reason, where applicable. Another account never sees that request's details. `GET /api/v1/customer-credit` returns the real stored application and independently reads current credit. A mixed initiation response is 201 for any new grant, 202 for a newly pending request, or 200 for a replay or terminal response.

Claim and finalization verify the scope under the owner row lock. After any external identity call, the authoritative lease and scope are checked again. An effective scope or organizational membership change atomically closes the superseded open requests. They report `canceled` and `CREDIT_REQUEST_SUPERSEDED`, not a credit denial or a still-pending application; any further grant needs a new request. Suspension does not advance the generation; processing defers without calling CRS, and reactivation permits reevaluation subject to the backoff. Termination never restores a pre-membership personal application.

Workers load the authenticated account’s immutable original Subject from its profile and resolve it again through Customer outside the claim transaction. A successful response without a verified national code cancels the originating request with an identity-evidence reason and creates no financial Decision. A verified identity mismatch or not-found remains a terminal identity result, not a financial decision; temporary errors defer with backoff. An invalid provider response is an external contract failure, not evidence that the identity is absent. A verified second account may submit its own request after the first account's invalid stale request is closed; the original request is never reassigned. A dormant request with valid evidence may continue waiting for its allocation policy; it is not subject to a blanket expiration policy. Replenishable guarantee-capacity shortfalls, missing guarantees, temporary membership restrictions and a missing managed origination policy defer instead of putting a permanent rejection on the customer. Infrastructure errors remain errors; the existing lease can expire or be released to retry after a recovery write. Attempts use request-specific jitter with a 30-minute cap. The exact allocation rule records a terminal denial when it applies; replay binds to the same scope generation, rule and originating account and returns the original Decision. An effective, explicit `deny` disallows new enrollment into existing shared credit. Submit and worker finalization resolve the current rule under the shared allocation-configuration fence and the owner fence. Under an effective deny, they can only return a still-usable, current-period account already enrolled to the exact authenticated profile, without modifying that enrollment or its grant. A policy publication does not revoke existing credit. Increases and renewals go through the current governing allocation policy; servicing and reconciliation of existing obligations continue using their original account and payer and do not consult allocation policy.

Credit summaries use the originating customer's enrollment and the current-generation CreditAccount in one repeatable, read-only snapshot, without resolving current allocation terms or writing expiry on GET. Limits, outstanding and remaining come from the account; a blocked purchase or unavailable guarantee clears only spendable amounts. Technical guarantee failures are not reported as absence of credit. Superseded organizational accounts are not selected as current personal credit.

## Rollout and operations

Named eligibility or rule changes wake affected pending requests. Public credit is disabled initially. The default command takes only product, currency and an enabled flag; it never accepts an amount:

```json
{"credit_kind":"pay_in_installments","currency":"IRR","enabled":false}
```

PUT `/credits/allocation/defaults`. Enabling is rejected until the real risk-based assessor exists. Once implemented, new requests and dormant requests will be assessed automatically, with no administrator approval or amount assignment and no separate rollout operation. The worker selects a bounded oldest-first batch under the configuration fence and revalidates the original Subject, Customer ID, national code, and current rules before grant. A disabled named override must not fall through to the public rule. The current risk-based path cannot grant credit and never substitutes a fixed amount. Worker processes up to 100 due requests per run, default 30 seconds, lease 2 minutes, base retry 1 minute (temporary policy/guarantee/membership waits start at 5 minutes), and capped backoff up to 30 minutes. Active accounts are not automatically resized. Configure `TASK_CREDIT_REQUEST_PROCESSING_*` using the example settings. TODO: coordinate credit-granted notification types and template variables with the Notification team; do not emit any new notification command yet. Existing audit outbox remains unchanged.

Pre-production: reset/reinitialize the schema using the existing destructive dev workflow after backing up any dev data you want to keep. No incremental migration is included. The reviewed Runtime privileges and schema digest are updated. Do not run the reset on production. Regenerate Swagger using the repository's existing Makefile target and run `make test-all` in a Go 1.26.2 environment before merge; older grant tests require adapting their fixtures to explicit allocation rules rather than expecting default credit.
