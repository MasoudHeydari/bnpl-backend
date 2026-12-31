# Phase 3 delivery report — Merchant Participation & Agreements

**Status:** Complete (stop before Phase 4)  
**Verified:** `make build-development`, `make build-production`, `make test-all`
(unit + integration; 2026-12-06)

## Delivered

| Area | Outcome |
| --- | --- |
| Schema | Participation/eligibility/signing/agreements tables; outlet `commercial_status`; privilege/invariant SHAs refreshed |
| Agreements | Templates → HTML→PDF via dedicated Gotenberg (Vazirmatn/RTL) → object storage; multi-signer acceptances; SigningAuthority ≠ AuthZ; historical document serve |
| PDF infra | `core/pdf.Renderer` + `pkg/adapter/infrastructure/pdf/gotenberg`; Chromium not in BNPL image; local/Hamravesh Gotenberg images pinned to 8.20.1 |
| Guarantee | `agreementuc.GuaranteeValidator` wired into `businesspartneruc`; capacity via credit exposure (no parallel ledger) |
| Capacity enforce | Activate/transfer: `ValidatePartnerForCredit` → `EnsureActiveGuarantee`; allocate: `AssertForOwner(delta)`; checkout: `Guard` → `AssertForOwner(0)` |
| Participation HTTP | Merchant + admin panel routes; outbox notify; Kafka **request** consumer + `ReportProgress` removed |
| Eligibility | Financing plan + purchase-channel request/approve/reject/suspend/revoke |
| Admission | Merchant Reference commercial facts only; `BnplOutletAccess` allow flags ignored |
| Routes | Hierarchical no-kebab: `/admin/merchant/participation-requests`, `/admin/business-partners`, eligibility & agreement surfaces; permission contract covered |
| Docs | EN/FA architecture: `merchant-participation-agreements.md` (+ `.fa.md`); partner/guarantee + Merchant README/Kafka notes updated |

## Key packages

- Use cases: `merchantparticipationuc`, `merchanteligibilityuc`, `agreementuc`
- HTTP: `merchantparticipationrs`, `merchanteligibilityrs`, `agreementrs`
- Admission: `pkg/core/external/merchant/admission.go`
- Capacity: `agreementuc/guarantee.go`, `agreementuc/owner_capacity.go`, `purchasegate/guard.go`

## Explicitly out of scope

Phase 4+ organizational payer settlement; Merchant-owned BNPL allow predicates as authorization; BC/backfill of historical commercial records.
