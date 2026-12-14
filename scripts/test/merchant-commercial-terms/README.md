# Merchant commercial terms

`./scripts/test/merchant-commercial-terms/run_commercial_terms_flow.sh --help`

After the merchant is active and lacks initial terms, propose terms for the
exact accepted agreement, plan version and approved channel. Use a maker JWT
with `bnpl:merchantcommercialterms:propose:any` and an independent checker
JWT with `bnpl:merchantcommercialterms:review:any`, in the intended tenant
and context. The API rejects self-approval. Do not substitute the maker for
the checker or attempt to recreate already approved initial terms.

| Operation | Route under /api/v1 |
| --- | --- |
| propose | POST admin/policy/merchant-commercial-terms/merchants/profile/proposals |
| approve; reject | POST same collection/item/review with fixed Boolean approve |

The proposal body is `command_id,agreement_id,financing_plan_version_id,channel,
reason,terms`. The review takes a separate stable `command_id` and `reason`.
Proposal success is 201, or 200 on replay; review success is 200.
After the decision verify readiness using the dedicated readiness script.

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
