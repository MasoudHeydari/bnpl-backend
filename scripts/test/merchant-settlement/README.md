# Merchant commission and settlement

Configure the [local test target](../README.md#local-test-target) and copy this suite's
`.env.example` to `.env`. The file is resolved beside the script, regardless of
working directory. Use `--env-file PATH` to override it. Configuration precedence
is CLI, process environment, suite file, then safe defaults.

Run `./scripts/test/merchant-settlement/run_merchant_settlement_flow.sh --help`.
Use the BNPL `contract_id` obtained after the checkout flow. Select the route
matching the authorized actor and supply the contract ID as a path parameter.
Use `BNPL_BASE_URL` plus the isolated Merchant or Admin fixture actor.

| Operation | GET endpoint | Required permission |
|---|---|---|
| merchant-commission | /api/v1/merchant/contracts/{contract_id}/commission | bnpl:merchantcommissions:read:merchant |
| merchant-plan | /api/v1/merchant/contracts/{contract_id}/settlement-plan | bnpl:merchantsettlements:read:merchant |
| admin-commission | /api/v1/admin/contracts/{contract_id}/merchant-commission | bnpl:merchantcommissions:read:any |
| admin-plan | /api/v1/admin/contracts/{contract_id}/merchant-settlement-plan | bnpl:merchantsettlements:read:any |

The merchant route additionally requires the ALL_OUTLETS workspace; an
admin actor is not substituted for a merchant actor (or vice versa). Successful
reads show the persisted assessment or plan and installments. A 404 is not
a success or approval; the projection may not yet exist. No command asks
Financial Core to create money movement or simulates an outcome, even when
the test uses a fake provider. Re-run the same read to resume.
