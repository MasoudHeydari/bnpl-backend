# Merchant commercial terms: BNPL operator API

This interface is for trusted platform operations, not Merchant, Terminal,
customer, Hosted Checkout, or simulation credentials. Operators authenticate
through the existing BNPL gateway with an Identity access token. The gateway
injects the trusted actor, tenant, authorizing context, and permissions; do not
supply `X-Auth-*` yourself or pass actor identity in the request body. The
`/api/v1/admin/merchants/{merchant_profile_id}/commercial-terms/proposals` route is registered for ingress. Its ordinary
Policy Maker grants do not authorize either of these operations.

## Create a pending proposal

`POST /api/v1/admin/merchants/{merchant_profile_id}/commercial-terms/proposals`

Grant: `bnpl:merchantcommercialterms:propose:any`. The path parameter is the
**BNPL-owned** Merchant Profile UUID, not the Merchant Service identifier or the
actor's Identity UUID. Send `Content-Type: application/json`:

```json
{
  "command_id": "10000000-0000-4000-8000-000000000001",
  "agreement_id": "20000000-0000-4000-8000-000000000002",
  "financing_plan_version_id": "30000000-0000-4000-8000-000000000003",
  "purchase_channel": "online",
  "terms": {
    "funding_models": ["platform_funded"],
    "settlement_models": ["direct"],
    "currencies": ["IRR"],
    "risk_tier": "low",
    "max_purchase_amount_minor": 9000000,
    "currency": "IRR",
    "max_tenure_months": 4
  },
  "reason": "Provision the reviewed initial terms."
}
```

All fields are required. The initial workflow is deliberately limited to
platform funding, direct settlement, and one matching supported currency
(currently IRR). The profile must be the active, not-yet-provisioned participant.
Use the governing signed agreement and exact eligible published plan version,
an approved channel (`online`, `pos`, or `payment_link`), and a finite positive
amount and supported tenure consistent with the accepted terms and effective
checkout, commission, and settlement policies. Plans with or without payment at
purchase follow the same admission checks. `max_tenure_months` measures the
latest due date, not the installment count: four installments starting at
purchase and three installments starting next month both span three months.
A payment at the start of the next Jalali month occupies one calendar month.
`risk_tier` is `low`, `medium`,
or `high`. Reason is trimmed and limited to 512 UTF-8 bytes.

A new proposal returns HTTP **201**, with `data.status=pending` and
`meta.code=MERCHANT_COMMERCIAL_TERMS_PROPOSED`. It changes no effective terms.
An exact idempotent retry returns **200**, with the original result and
`data.replayed=true`.

## Approve or reject a proposal

`POST /api/v1/admin/merchants/{merchant_profile_id}/commercial-terms/proposals/{proposal_id}/review`

Grant: `bnpl:merchantcommercialterms:review:any`. The reviewer must be a
different operator in the same authenticated tenant and authorization context.
The proposal UUID is the `proposal_id` from the maker's response, not an
Agreement UUID. The reviewer supplies no replacement terms:

```json
{
  "command_id": "40000000-0000-4000-8000-000000000004",
  "approve": true,
  "reason": "Verified signed terms, exact plan version and approved channel."
}
```

To reject, explicitly send `"approve": false`. Missing or null `approve` is
invalid, not rejection. Approval rechecks governance evidence transactionally
and atomically records the independent Decision and writes the initial terms.
The exact effective checkout, commission and settlement policy revisions must
still match the proposal. A change to a governing revision requires a fresh
proposal, even when the new terms are still within the signed ranges.
Rejection records a Decision without changing terms. A changed or no-longer
qualifying proposal must not be approved. A second command cannot review a
closed proposal; retry only the same review command to recover its receipt.

Successful review or its exact replay returns **200** and
`meta.code=MERCHANT_COMMERCIAL_TERMS_REVIEWED`. Both commands return the same
success data shape:

```json
{
  "proposal_id": "50000000-0000-4000-8000-000000000005",
  "merchant_profile_id": "60000000-0000-4000-8000-000000000006",
  "decision_id": "70000000-0000-4000-8000-000000000007",
  "status": "approved",
  "replayed": false
}
```

Proposal and decision IDs coincide on creation; review returns its distinct
review decision and keeps the original proposal ID. Status is `pending`,
`approved`, or `rejected`. The command UUID is in the JSON body; no separate
Idempotency-Key header is required. Repeat the original command, actor, and
normalized inputs for retries; use a different UUID for new intent. Malformed
input is **400**; missing trusted identity is **401**; missing grant or
self-review is **403**; cross-profile/unknown references fail closed; an
already reviewed proposal, stale evidence, or idempotency conflict is **409**;
invalid required body fields are **422**.

These operations do not enable a channel, grant merchant access, issue a
terminal, or activate a Contract. Proceed through those responsibilities'
existing, independently authenticated workflows. Approved terms belong to the
merchant profile; only plan/channel-specific eligibility, signed coverage and
policy checks need to be satisfied for a different product. Merchant operators
can read `readiness.commercial_terms_ready` (and the missing-terms blocker) on
`GET /api/v1/merchant/participation/status`; this read does not modify the profile
or confirm settlement.
