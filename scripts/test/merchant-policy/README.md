# Merchant policy

Configure the [local test target](../README.md#local-test-target) and copy this suite's
`.env.example` to `.env`. The file is resolved beside the script, regardless of
working directory. Use `--env-file PATH` to override it. Configuration precedence
is CLI, process environment, suite file, then safe defaults.

`./scripts/test/merchant-policy/run_merchant_policy_flow.sh --help`

Use `create`, `create-version`, `publish`, then `assign` for each family
`checkout`, `merchant_commission`, and `merchant_settlement`. Create uses
`id,family,code,name`; draft version takes stable `id,command_id,version` and
the family-specific `configuration` JSON plus optional `conditions`. Use
the version's returned `revision` as publish `expected_revision`.
Assignments require `id,version_id,scope,subject_id,priority,valid_from,reason`.
Use `merchant_profile` scope and the approved **internal** BNPL profile ID.
Use deliberately reviewed local test terms, not speculative defaults.
A release configuration is not produced by this wrapper.

| Operations | Route under /api/v1 | Permission |
| --- | --- | --- |
| list/get/create | GET/POST admin/policies and GET item | Checker `bnpl:policies:read:any`; Maker `bnpl:policies:manage:any` |
| list-versions/get-version/create-version/edit-draft | GET/POST/PUT admin/policies/item/versions | Same role split |
| publish | POST admin/policies/item/versions/item/publish | Independent checker `bnpl:policies:publish:any` |
| list-assignments/assign/expire-assignment | GET/POST admin/policy/assignments; PUT item/expiration | Checker `bnpl:policies:read:any` or `bnpl:policies:activate:any` |

Success is HTTP 200. Each of the three family configurations is independently
validated on the server. If an operation has no command ID, keep its explicit
resource ID stable and GET/list the resource before retrying after uncertainty.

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
