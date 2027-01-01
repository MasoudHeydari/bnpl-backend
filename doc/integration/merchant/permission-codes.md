# BNPL permission codes

The wire code is a colon-delimited sequence of nonempty segments. Each segment
uses only lowercase ASCII letters `a-z` and digits `0-9`. Hyphens, underscores,
whitespace and uppercase letters are not permitted. The catalog in
`pkg/core/permission` is authoritative; unknown codes do not grant permissions.

Examples: `bnpl:merchantprofile:read:merchant`,
`bnpl:merchantterminals:manage:merchant`, `bnpl:checkoutsessions:create:merchant`.

Identity/FC must issue the exact catalog codes; old hyphenated codes are not
aliases. Regenerate API documentation after changing source annotations.

## Catalog in this phase

```text
bnpl:agreements:accept:businesspartner
bnpl:agreements:accept:merchant
bnpl:agreements:manage:any
bnpl:agreements:read:any
bnpl:agreements:read:businesspartner
bnpl:agreements:read:merchant
bnpl:audits:read:any
bnpl:businesspartners:manage:any
bnpl:businesspartners:memberships:manage:any
bnpl:businesspartners:read:any
bnpl:checkoutreturndestinations:manage:merchant
bnpl:checkoutsessions:create:merchant
bnpl:checkoutsessions:create:outlet
bnpl:checkoutsessions:read:merchant
bnpl:checkoutsessions:read:outlet
bnpl:checkoutsessions:read:self
bnpl:checkoutsessions:start:self
bnpl:consents:create:self
bnpl:consents:read:self
bnpl:contracts:approve
bnpl:contracts:cancel:any
bnpl:contracts:cancel:self
bnpl:contracts:create:onbehalf
bnpl:contracts:override:any
bnpl:contracts:read:any
bnpl:contracts:read:merchant
bnpl:contracts:read:outlet
bnpl:contracts:read:self
bnpl:contracts:reject
bnpl:contracts:submit:onbehalf
bnpl:contracts:submit:self
bnpl:credit:allocations:manage:any
bnpl:credit:allocations:read:any
bnpl:credit:requests:read:any
bnpl:creditlimits:create:self
bnpl:creditlimits:read:any
bnpl:creditlimits:read:self
bnpl:creditlimits:update:any
bnpl:customers:block:any
bnpl:customers:read:any
bnpl:customers:unblock:any
bnpl:decisions:create:onbehalf
bnpl:decisions:override:any
bnpl:decisions:read:any
bnpl:decisions:read:self
bnpl:financingplans:manage:any
bnpl:financingplans:read:any
bnpl:installments:read:any
bnpl:installments:read:self
bnpl:installments:reschedule:any
bnpl:merchant:financingeligibilities:manage:any
bnpl:merchant:financingeligibilities:read:any
bnpl:merchant:financingeligibilities:read:merchant
bnpl:merchant:financingeligibilities:request:merchant
bnpl:merchant:participations:manage:any
bnpl:merchant:participations:read:any
bnpl:merchant:participations:read:merchant
bnpl:merchant:participations:submit:any
bnpl:merchant:participations:submit:merchant
bnpl:merchant:purchasechanneleligibilities:manage:any
bnpl:merchant:purchasechanneleligibilities:read:any
bnpl:merchant:purchasechanneleligibilities:read:merchant
bnpl:merchant:purchasechanneleligibilities:request:merchant
bnpl:merchantcommissions:read:any
bnpl:merchantcommissions:read:merchant
bnpl:merchantprofile:read:merchant
bnpl:merchants:read:any
bnpl:merchantsettlements:read:any
bnpl:merchantsettlements:read:merchant
bnpl:merchantterminals:manage:merchant
bnpl:merchantterminals:read:merchant
bnpl:obligations:read:businesspartner
bnpl:outlets:read:any
bnpl:outlets:read:merchant
bnpl:outlets:read:outlet
bnpl:payments:read:any
bnpl:payments:read:merchant
bnpl:payments:read:outlet
bnpl:payments:read:self
bnpl:payments:refund:any
bnpl:payments:start:businesspartner
bnpl:payments:start:self
bnpl:policies:activate:any
bnpl:policies:manage:any
bnpl:policies:publish:any
bnpl:policies:read:any
bnpl:repaymentplans:read:any
bnpl:repaymentplans:read:self
bnpl:reports:export:any
bnpl:reports:read:any
bnpl:reports:read:merchant
bnpl:settlements:read:merchant
bnpl:signingauthorities:manage:any
bnpl:signingauthorities:read:any
bnpl:signingauthorities:review:any
bnpl:signingauthorities:review:any
bnpl:stores:read:any
bnpl:stores:read:merchant
```

Outlet-specific route and permission changes belong to the Outlet/Terminal refactoring; the list above reflects the current code, not the final Gateway route matrix.

### Phase 5 checkout notes

- Removed POS-direct codes: `bnpl:decisions:create:self`, `bnpl:contracts:create:self`,
  and `bnpl:merchants:creditkinds:update:any`. Online and POS origination use Partner
  Checkout Session (`bnpl:checkoutsessions:create:*`); do not call
  `POST /api/v1/checkout-decisions`.
- Hosted customer selection is `PUT /api/v1/checkout-sessions/{checkout_session_token}/selection`
  (token route; no merchant permission). Gateway already allowlists
  `/api/v1/checkout-sessions` via `path_separated_prefix`.

### Business Policy Maker (platform administration only)

These permissions are not merchant-terminal permissions. They must be issued to authorized platform administrators through the Identity/FC catalog: `bnpl:policies:read:any`, `bnpl:policies:manage:any`, `bnpl:policies:publish:any`, `bnpl:policies:activate:any`. See [Policy Maker](../../frontend/policy-maker.fa.md).

| Code | Covers |
| --- | --- |
| `bnpl:policies:read:any` | Family catalog (including each family's read-only `composition`), policies, versions, assignments |
| `bnpl:policies:manage:any` | Create policy, create/edit draft, validate, simulate (a dry-run that writes no Decision) |
| `bnpl:policies:publish:any` | Publish a version |
| `bnpl:policies:activate:any` | Activate, expire and reorder assignments (reorder is limited to one family and one scope/subject) |

### Business partners (platform administration only)

| Code | Covers |
| --- | --- |
| `bnpl:businesspartners:read:any` | Read business partners, list memberships, and list a partner's obligations (`GET /api/v1/admin/business-partners/{business_partner_id}/obligations`) |
| `bnpl:businesspartners:manage:any` | Onboard and manage business partners |
| `bnpl:businesspartners:memberships:manage:any` | Approve eligibility, submit, activate, suspend, reactivate, terminate, and transfer organizational memberships |

Architecture: [Business partner membership lifecycle](../../architecture/membership-lifecycle.md).

### Business partner panel (partner operators)

| Code | Covers |
| --- | --- |
| `bnpl:obligations:read:businesspartner` | List the obligations of contracts historically tied to the partner (`GET /api/v1/business-partners/{business_partner_id}/obligations`) |
| `bnpl:payments:start:businesspartner` | Start an installment repayment with the partner as payer (`POST /api/v1/business-partners/{business_partner_id}/contracts/{contract_id}/installments/{installment_id}/pay`) |

The permission alone is not enough: the operator (`x-auth-subject-id`) must
also hold an approved signing authority for the partner that is valid now,
otherwise the call is `403`. The customer stays the debtor; the partner is the
payer; the operator is only the actor.

### Financing Plans (platform administration only)

| Code | Covers |
| --- | --- |
| `bnpl:financingplans:read:any` | List and read financing plans and their versions |
| `bnpl:financingplans:manage:any` | Create plans, create/publish versions, activate and retire plans |

Architecture: [Financing Plan](../../architecture/financing-plan.md).

Composition (`first_match`, `collect_matches`, `deny_overrides`) is declared in code per family and has no permission: no role can change it. Reading the structured reasons of a Decision uses the separate `bnpl:decisions:read:any`. Architecture: [Policy Maker](../../architecture/policy-maker.md).

### Merchant commission and settlement (read-only)

| Code | Covers |
| --- | --- |
| `bnpl:merchantcommissions:read:any` | Admin: `GET /api/v1/admin/contracts/{contract_id}/merchant-commission` |
| `bnpl:merchantsettlements:read:any` | Admin: `GET /api/v1/admin/contracts/{contract_id}/merchant-settlement-plan` (plan + installments) |
| `bnpl:merchantcommissions:read:merchant` | Merchant panel: `GET /api/v1/merchant/contracts/{contract_id}/commission` |
| `bnpl:merchantsettlements:read:merchant` | Merchant panel: `GET /api/v1/merchant/contracts/{contract_id}/settlement-plan` (plan + installments) |

The `:merchant` routes also require the Gateway merchant workspace headers with a
merchant-wide outlet scope (`ALL_OUTLETS`); outlet-scoped grants are denied because
commission and settlement amounts are merchant-level data. Contracts of other
merchants are reported as `CONTRACT_NOT_FOUND`. The existing
`bnpl:settlements:read:merchant` code is not used by these routes.

Architecture: [Fees and settlement](../../architecture/fees-and-settlement.md).
