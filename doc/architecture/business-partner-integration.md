# Business partner integration

## Role in BNPL

A **BusinessPartner** is a legal-entity **organization** that may sponsor
**organizational credit** for employees or members. It is intentionally separate
from **MerchantProfile**; the same legal entity may be both, but lifecycles and
identifiers are independent.

| Identifier | Meaning |
| --- | --- |
| `BusinessPartnerID` | Internal BNPL primary key. All FKs and admin URLs use this id. |
| `ExternalOrganizationID` | Identity Service organization UUID (`business_partners.external_organization_id`). |

Customers and merchants never supply `BusinessPartnerID` on public APIs. Partner
terminals and checkout continue to use merchant/outlet identity; organizational
sponsorship is resolved through the credit owner's membership and scope server-side.

## Identity Organization (authority)

BNPL does **not** create or mutate organizations. Before persisting a partner,
`businesspartneruc.Create` calls the Identity Organization port:

- Wire contract (proposed): [`doc/integration/identity/organization-contract.md`](../integration/identity/organization-contract.md)
- Implementation: `pkg/adapter/external/identityorg` (`grpc` | `noop`)

**Fail-closed semantics:**

- Validation runs **outside** any database transaction.
- Only Identity status `ACTIVE` may become a business partner.
- Any transport error, malformed response, or non-OK status persists **no** partner.
- Default `noop` provider always returns not-found — production must keep
  `provider: noop` until Identity ships gRPC, or organizational onboarding
  cannot succeed.

Create is **idempotent** on `external_organization_id`: an existing row is
returned with `Created=false`.

## Partner record

`model.BusinessPartner` (`pkg/core/model/business_partner.go`):

| Field | Notes |
| --- | --- |
| `display_name` | Copied from Identity on create; BNPL-owned projection. |
| `status` | `active` \| `suspended` \| `terminated` (partner-level, distinct from membership). |

`businesspartneruc.ValidatePartnerForCredit` loads the partner and rejects
suspended or terminated partners before membership activation, scope transfer,
or other credit operations.

## Guarantee extension point

Organizational credit activation requires an active **guarantee** agreement
backing the partner:

```text
businesspartneruc.GuaranteeValidator.EnsureActiveGuarantee(ctx, businessPartnerID)
```

- Port: `pkg/core/usecase/businesspartneruc/guarantee.go`
- Production: `agreementuc.NewGuaranteeValidator` (effective accepted guarantee +
  spare capacity via `AssertCapacity`; see
  [`merchant-participation-agreements.md`](merchant-participation-agreements.md)).
- Fail-closed placeholder: `RequireGuarantee`.
- Tests: `guaranteefixture.AlwaysValidGuarantee`.

## Membership and HTTP surface (admin)

Membership commands live under:

`/api/v1/admin/business/partners/{id}/memberships/...`

(`pkg/adapter/restful/gin/businesspartnerrs`). Permissions:

- `bnpl:businesspartners:read:any` — list memberships
- `bnpl:businesspartners:memberships:manage:any` — submit, lifecycle, transfer

Path parameter `{id}` is **`BusinessPartnerID`**, not `ExternalOrganizationID`.

Actor identity comes from gateway headers (`x-auth-subject-id`, …), never from
request bodies.

See [`membership-lifecycle.md`](membership-lifecycle.md) for status machine and
commands.

## Composition root

Bootstrap wires:

- `identityorg` client from `external.identity_organization` config
- `businesspartneruc.UseCase` with `RequireGuarantee`
- `businesspartnermembershipuc.UseCase` with partner validator + guarantee checks
- `purchasegate.Gate` on `customercredituc` and checkout paths that must block
  purchases when scope/membership disallows them

## Related documentation

- Credit scope: [`credit-scope-lifecycle.md`](credit-scope-lifecycle.md)
- Decisions: [`decision-architecture.md`](decision-architecture.md)
- Payer/debtor (Phase 4): [`doc/integration/financial-core/payer-debtor-contract.md`](../integration/financial-core/payer-debtor-contract.md)