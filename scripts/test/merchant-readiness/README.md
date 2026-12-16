# Merchant readiness

Configure the [local test target](../README.md#local-test-target) and copy this suite's
`.env.example` to `.env`. The file is resolved beside the script, regardless of
working directory. Use `--env-file PATH` to override it. Configuration precedence
is CLI, process environment, suite file, then safe defaults.

Run `./scripts/test/merchant-readiness/run_readiness_flow.sh --help`, then select
`status` using the CLI. Set `BNPL_BASE_URL` to a verified isolated local
BNPL instance and configure the Merchant fixture actor.

The script uses `GET /api/v1/merchant/participation/status`. The caller needs
`bnpl:merchant:participations:read:merchant` and an ALL_OUTLETS workspace.
It prints participation, profile, agreement, approved/current financing,
channel eligibility, outlet readiness, settlement readiness, blockers, and
next actions as provided by the server. A missing participation still returns
HTTP 200; a positive local read is not purchase authorization.

- `MERCHANT_COMMERCIAL_TERMS_REQUIRED`: complete approved terms are missing.
- `FINANCING_TENURE_EXCEEDS_COMMERCIAL_TERMS`: no otherwise qualifying plan fits the repayment cap.
- `FINANCING_ELIGIBILITY_REQUIRED`: no qualifying financing approval is available.
- `SETTLEMENT_READINESS_UNCONFIRMED`: settlement readiness is not established.

The request is read-only and repeatable. Reread the API to check current status.
The same endpoint applies with real/fake reference providers, but its local
projection does not verify external settlement readiness in either case.
