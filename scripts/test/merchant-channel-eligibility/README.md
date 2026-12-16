# Merchant purchase channel eligibility

Configure the [local test target](../README.md#local-test-target) and copy this suite's
`.env.example` to `.env`. The file is resolved beside the script, regardless of
working directory. Use `--env-file PATH` to override it. Configuration precedence
is CLI, process environment, suite file, then safe defaults.

`./scripts/test/merchant-channel-eligibility/run_channel_eligibility_flow.sh --help`

Use `list` first and select a channel actually available to the workspace.
The API model enumerates `online`, `pos`, and `payment_link`; not every
channel is eligible for a given outlet or merchant. Submit `request` with
`{"channel":"online"}` only when the actual catalog allows it.
Supply an explicit stable Idempotency-Key for replaying the request.

| Operations | Route under /api/v1 | Permission |
| --- | --- | --- |
| list; request | GET/POST merchant/purchasechanneleligibilities | Merchant `bnpl:merchant:purchasechanneleligibilities:read:merchant` or `request:merchant`; mutation requires ALL_OUTLETS |
| approve; reject; suspend; revoke | POST admin/merchant/purchasechanneleligibilities/profile/channels/channel/action | Checker `bnpl:merchant:purchasechanneleligibilities:manage:any` |

Admin decisions require path profile and channel, and a stable command ID in
the body. Channel approval does not replace outlet or financing approval.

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
