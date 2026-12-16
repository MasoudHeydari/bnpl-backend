# Merchant participation

Configure the [local test target](../README.md#local-test-target) and copy this suite's
`.env.example` to `.env`. The file is resolved beside the script, regardless of
working directory. Use `--env-file PATH` to override it. Configuration precedence
is CLI, process environment, suite file, then safe defaults.

`./scripts/test/merchant-participation/run_participation_flow.sh --help`

Start by viewing status and obtaining an actual local Merchant workspace and
the Merchant Service's outlet reference. Supply `command_id`,
`requested_financing_plan_codes`, `requested_purchase_channels`,
and relevant `requested_external_outlet_ids` when submitting. Only the separate
`admin-submit` path takes `external_merchant_id` in its JSON body.

| Operations | Route under /api/v1 | Actor / permission |
| --- | --- | --- |
| submit; list; get; status | POST/GET merchant/participations; GET item; GET merchant/participation/status | Merchant: `bnpl:merchant:participations:submit:merchant` or `read:merchant`; ALL_OUTLETS |
| admin-submit; admin-list; admin-get | POST/GET admin/merchant/participations; GET item | Maker `bnpl:merchant:participations:submit:any`; checker `read:any` |
| review; approve; reject; activate; suspend | POST admin participations item/action | Checker `bnpl:merchant:participations:manage:any` |

A typical lab sequence is submit → review → approve, then install policies and
accept the governing agreement before attempting activation with exact external
`outlet_id`. Approval and activation are different outcomes. Exercise rejection
on a different request, not after approving the same request. The domain has a
`withdrawn` status but the router exposes no withdrawal operation; this wrapper
does not invent a route or simulate it. An initial 201 or idempotent replay 200
is accepted for submission.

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
