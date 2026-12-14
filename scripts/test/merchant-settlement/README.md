# Merchant commission and settlement

Run `./scripts/test/merchant-settlement/run_merchant_settlement_flow.sh --help`.
Use the BNPL `contract_id` obtained after the checkout flow. Select the route
matching the authorized actor and supply the contract ID as a path parameter.
Use `BNPL_BASE_URL` plus `BNPL_MERCHANT_JWT` or `BNPL_ADMIN_JWT`.

| Operation | GET endpoint | Required permission |
|---|---|---|
| merchant-commission | /api/v1/merchant/contracts/{contract_id}/commission | bnpl:merchantcommissions:read:merchant |
| merchant-plan | /api/v1/merchant/contracts/{contract_id}/settlement-plan | bnpl:merchantsettlements:read:merchant |
| admin-commission | /api/v1/admin/contracts/{contract_id}/merchant-commission | bnpl:merchantcommissions:read:any |
| admin-plan | /api/v1/admin/contracts/{contract_id}/merchant-settlement-plan | bnpl:merchantsettlements:read:any |

The merchant route additionally requires the ALL_OUTLETS workspace; an
admin JWT is not substituted for a merchant JWT (or vice versa). Successful
reads show the persisted assessment or plan and installments. A 404 is not
a success or approval; the projection may not yet exist. No command asks
Financial Core to create money movement or simulates an outcome, even when
the test uses a fake provider. Re-run the same read to resume.
