# Merchant participation, eligibility, and agreements (Phase 3)

## Scope

Phase 3 makes **BNPL the system of record** for merchant commercial onboarding
into BNPL sales, cooperation/guarantee agreements, and financing/channel
eligibility. Merchant Reference remains the source of commercial/operational
facts for an outlet; it no longer authorizes BNPL credit via allow predicates.

This document is English. Persian summary:
[`merchant-participation-agreements.fa.md`](merchant-participation-agreements.fa.md).

## Authority split

| Concern | Owner | Notes |
| --- | --- | --- |
| Outlet commercial status, presence, order-preparation-only | Merchant Reference | `GetOutlet` commercial facts only |
| Participation request lifecycle | BNPL | HTTP panel + admin; outbox notify optional |
| Cooperation / guarantee agreements + PDF | BNPL | Templates, acceptances, SigningAuthority |
| Financing plan & purchase-channel eligibility | BNPL | Request → admin approve/reject/suspend/revoke |
| Whether new credit may originate | BNPL-local gates | Profile ACTIVE, agreement, eligibility, guarantee capacity |
| Signing Authority | BNPL | Distinct from AuthZ / panel roles |

Admission (`pkg/core/external/merchant/admission.go`) fails closed unless the
outlet is ACTIVE, not order-preparation-only, versions are coherent, and the
requested purchase channel matches outlet presences. Merchant
`BnplOutletAccess` allow flags are **ignored**.

## Participation

Use case: `merchantparticipationuc`. HTTP: `merchantparticipationrs`.

| Actor | Surface |
| --- | --- |
| Merchant panel | `POST/GET /api/v1/merchant/participation-requests`, `GET .../{id}` |
| Admin | `GET/POST /api/v1/admin/merchant/participation-requests`, `.../{id}/review\|approve\|reject` |

- Merchant identity always comes from gateway `AuthContext`, never the body.
- Admin proxy submit records `actor_kind=admin` and the real admin subject.
- Transitions: `submitted` → `under_review` → `approved` \| `rejected`.
- Approve/Reject record immutable Decisions with structured reason codes.
- Approve may create/link the BNPL merchant profile; it **does not** alone
  enable credit sales.
- Kafka **participation request** consumption and `ReportProgress` delivery
  callbacks are removed. Lifecycle materialization from Merchant Reference
  Kafka may still update commercial projections.

### Merchant Product Onboarding boundary

Merchant Service owns base registration, commercial/legal identity,
authoritative settlement facts, Outlet/Presence and workspace membership.
BNPL validates the authenticated actor, required permission and trusted
Merchant Workspace separately. Merchant-wide application and eligibility
commands require `ALL_OUTLETS`; empty `SELECTED_OUTLETS` never widens scope.
Admin proxy submission validates the explicit target while preserving the
admin actor. Check current authorization before replaying a command.

`merchant_profiles.id` is BNPL-owned, `external_merchant_id` is Merchant-owned,
and nullable `external_subject_id` is Identity-owned. Do not infer the
merchant's subject from its manager or use it for workspace authorization.
A pre-profile Participation may legitimately carry the verified external
merchant target. Internal owning relations use local keys where available.

Initial submission can omit all outlets. Neither application nor approval
authorizes sales. Activation still requires a valid selling Outlet,
approved Participation, governing Agreement and the existing version fences.
`GET /api/v1/merchant/participation/status` is a read-only projection of
canonical local state, not another lifecycle or a production readiness signal.
No application/profile is a successful empty business state. Expose unknown
settlement readiness as unknown; the missing authoritative contract blocks
target production onboarding and applicable new origination.

## Eligibility

Use case: `merchanteligibilityuc`. HTTP: `merchanteligibilityrs`.

| Kind | Merchant | Admin |
| --- | --- | --- |
| Financing plan | `GET/POST /api/v1/merchant/financing-eligibilities` | `.../admin/merchant/financing-eligibilities/{merchant_profile_id}/financing-plans/{financing_plan_id}/{approve\|reject\|suspend\|revoke}` |
| Purchase channel | `GET/POST /api/v1/merchant/purchase-channel-eligibilities` | `.../admin/merchant/purchase-channel-eligibilities/{merchant_profile_id}/channels/{purchase_channel}/...` |

Catalog defaults (until admin-owned flags exist): pay-in-4 is requestable but
not auto-active; pay-next-month ("monthly") is visible only. Approved
eligibility is necessary but not sufficient for sales.

## Agreements

Use case: `agreementuc`. HTTP: `agreementrs`.

| Type | Party | Purpose |
| --- | --- | --- |
| `merchant_cooperation` | Merchant profile | Legal cooperation to sell BNPL |
| `organizational_credit_guarantee` | Business partner | Ceiling for organizational credit |

Flow:

1. Admin drafts/publishes/activates **agreement templates** (versioned HTML).
2. Admin **generates** an agreement from the active published version: HTML is
   rendered with frozen snapshots via Go `html/template`, converted
   **HTML→PDF** by the dedicated **Gotenberg** service
   (`POST /forms/chromium/convert/html`, multipart `index.html` + Vazirmatn
   fonts), stored once in object storage (`PutIfAbsent`), SHA-256 recorded on
   the exact PDF bytes. Chromium is **not** installed in the BNPL image; Core
   depends only on `core/pdf.Renderer`.
3. Required signers **accept** the exact document hash under a currently valid
   **SigningAuthority**. Panel auth alone never implies signing power.
4. Historical documents are served from the stored blob only (never re-rendered).

PDF rendering is outside any database transaction. A Gotenberg failure must not
create an agreement row with a missing/invalid document. See
[`deploy/infrastructure/local/gotenberg/README.md`](../../deploy/infrastructure/local/gotenberg/README.md)
and the Hamravesh sibling README for ops, health, fonts, and security defaults.

Surfaces include `/api/v1/admin/agreement-templates`, `/api/v1/admin/agreements`,
`/api/v1/merchant/agreements`, and
`/api/v1/admin/business-partners/{business_partner_id}/agreements`.

## Guarantee capacity

Production wires `agreementuc.NewGuaranteeValidator` into
`businesspartneruc.GuaranteeValidator`.

- `EnsureActiveGuarantee` = `AssertCapacity(..., 0)`.
- Capacity = guarantee ceiling minus conservative commitment of members'
  organizational credit accounts (`model.ComputeGuaranteeCapacity`): usable
  accounts reserve their full limit (or higher exposure); expired/revoked
  reserve outstanding exposure only.
- Membership activate / transfer / eligibility-for-credit call
  `ValidatePartnerForCredit` → Identity ACTIVE org + active guarantee.
- Organizational **limit grants** call
  `purchasegate.OrganizationalGuarantee.AssertForOwner` with the additional
  minor units (`agreementuc.OwnerCapacityChecker` → `AssertCapacity`).
- Organizational **checkout** calls the same checker with amount `0` from
  `purchasegate.Guard.AssertNewCreditAllowed` after the scope gate allows.
- There is **no** parallel guarantee ledger.

## Credit sales readiness (BNPL-local)

New credit origination additionally requires, inside BNPL:

- Merchant profile ACTIVE (and related local status gates)
- Effective cooperation agreement (where enforced by product path)
- Approved financing + purchase-channel eligibility for the path in use
- Merchant Reference commercial admission for the outlet/channel
- For organizational credit: effective accepted guarantee with spare capacity

## Routes and permissions

Hierarchical paths (no kebab-case segments):

- `/api/v1/admin/merchant/participation-requests`
- `/api/v1/admin/business-partners`
- `/api/v1/merchant/financing-eligibilities`
- `/api/v1/merchant/purchase-channel-eligibilities`

Permission contract coverage lives in
`cmd/bnpl/bootstrap/permission_contract_test.go`. Empty list GETs return
HTTP 200 with `[]`.

## Out of scope (Phase 4+)

Organizational payer settlement, broader merchant commercial BC backfill, and
any reintroduction of Merchant-owned BNPL allow predicates as authorization.

## Current legal identity and historical evidence

New Agreement acceptance and activation use authoritative commercial Merchant evidence outside the transaction, then enforce the locked local party and durable version fence. Participation reuses its prepared Merchant/Outlet evidence and requires the immutable governing Agreement to match. The final origination fence rejects missing or mismatched legal attribution, regardless of earlier provisional offers. Issuance rechecks the injected clock after required locks and rejects at the exclusive expiry boundary. Snapshot-only reads report blocked readiness, not live settlement; protocol failure is technical, not commercial ineligibility. Authorized historical reads, completed receipts and committed obligations are unchanged. See [final remediation](../delivery/merchant-product-onboarding-final-remediation.md).
