# Merchant financing eligibility

Configure the [local test target](../README.md#local-test-target) and copy this suite's
`.env.example` to `.env`. The file is resolved beside the script, regardless of
working directory. Use `--env-file PATH` to override it. Configuration precedence
is CLI, process environment, suite file, then safe defaults.

`./scripts/test/merchant-financing-eligibility/run_financing_eligibility_flow.sh --help`

Use `run_financing_eligibility_flow.sh request-from-catalog --command-id <stable-uuid>`
for an interactive menu of only requestable plans. Add `--plan-code CODE
--non-interactive --confirm-write` for unattended use. This reads the actual
catalog and sends the exact published version. For explicit inputs, run
`catalog`, then select the desired plan's ID, code and
`financing_plan_version_id` from **that** response. The relevant flags are
`rule.requestable`, `approved`, and `enabled`; visibility and plan recognition
do not confer permission. Use `request` only for a requestable plan and pass
`plan_code`, exact `financing_plan_version_id` and a stable `command_id`.
Admin-managed products skip the merchant request; use an authorized admin
decision against the exact current plan/version. Do not resolve by choosing the
first item or assuming previous version IDs remain valid.

| Operations | Route under /api/v1 | Permission |
| --- | --- | --- |
| catalog; request | GET/POST merchant/financingeligibilities | Merchant `bnpl:merchant:financingeligibilities:read:merchant` or `request:merchant`; mutation requires ALL_OUTLETS |
| approve; reject; suspend; revoke | POST admin/merchant/financingeligibilities/profile/plans/plan/action | Checker `bnpl:merchant:financingeligibilities:manage:any` |

Admin operations require path parameters `merchant_profile_id` and
`financing_plan_id`, plus the exact version in the JSON body.

These wrappers only accept isolated loopback BNPL environments.
Use the [isolated direct-BNPL setup](../README.md#local-test-target) and this suite's `.env.example`.
The client constructs only the fixture actor's route-specific headers. It does not modify provider fixtures.

In an interactive terminal omit the operation to pick from the menu. For scripted
operations inspect `--help`, use `--non-interactive` with all required
parameters, and explicitly `--confirm-write` for changes. Supply body fields via
`--body-file` (a local JSON file) and path values through `--param KEY=VALUE`.
Use a separate local `--state-file` file per isolated test case if you want to reuse
returned IDs; the API remains the source of truth. Keep each write's original
body/command ID and header idempotency key unchanged on replay.
