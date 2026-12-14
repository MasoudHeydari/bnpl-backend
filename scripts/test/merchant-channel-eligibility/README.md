# Merchant purchase channel eligibility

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

These wrappers only accept isolated loopback BNPL environments. Use
`--base-url http://127.0.0.1:<gateway-port>` (or configure the shared CLI's base
URL variable). Authenticate with genuine JWTs from the actual local Gateway.
Supply the role's `BNPL_<ROLE>_JWT` securely in the environment or through the
CLI's concealed prompt; do not paste tokens into shell arguments or JSON.
Merchant and signer JWTs must resolve to the intended workspace through Gateway.
Neither direct trusted-header injection nor provider fixture mutation is performed.

In an interactive terminal omit the operation to pick from the menu. For scripted
operations inspect `--help`, use `--non-interactive` with all required
parameters, and explicitly `--confirm-write` for changes. Supply body fields via
`--body-file` (a local JSON file) and path values through `--param KEY=VALUE`.
Use a separate local `--state-file` file per isolated test case if you want to reuse
returned IDs; the API remains the source of truth. Keep each write's original
body/command ID and header idempotency key unchanged on replay.
