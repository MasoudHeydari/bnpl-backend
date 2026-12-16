# Merchant payment link management

Configure the [local test target](../README.md#local-test-target) and copy this suite's
`.env.example` to `.env`. The file is resolved beside the script, regardless of
working directory. Use `--env-file PATH` to override it. Configuration precedence
is CLI, process environment, suite file, then safe defaults.

Use an isolated local BNPL instance with a configured Merchant fixture workspace that owns the chosen outlet.
`bnpl:merchantpaymentlinks:read:merchant` covers list/get/history;
`bnpl:merchantpaymentlinks:manage:merchant` covers create/rotate/revoke.
Use a real external outlet ID from the Merchant workspace, not a seeded BNPL
ID. Merchant payment-link rights/eligibility are checked by the API.

```bash
p=scripts/test/merchant-payment-link/run_payment_link_flow.sh
"$p" --help
"$p" list
"$p" create --outlet-id "$EXTERNAL_OUTLET_ID" --token-output scripts/test/.local/link-token.txt
"$p" get --link-id "$LINK_ID"
"$p" rotate --link-id "$LINK_ID" --grace-seconds 60 --token-output scripts/test/.local/rotated-token.txt
"$p" history --link-id "$LINK_ID"
"$p" revoke --link-id "$LINK_ID"
```

Create the private directory first (`mkdir -m 700 -p scripts/test/.local`).
For automatic command replay, set `BNPL_FLOW_STATE_FILE=scripts/test/.local/merchant.json`
or generate and preserve your own UUID before the command and pass `--replay-key`.

The base path is `/api/v1/merchant/payment/links`: GET/POST on the collection,
GET on a version, POST on `/{id}/rotate` or `/{id}/revoke`, and GET on
`/{id}/history`. Rotate issues a new link version. Revoke closes the logical
chain, so do not use it on a real merchant's checkout. Writes require approval.
Create/rotate issue 201; replay of the same command may return 200. For a retry,
reuse the original command key with `--replay-key` and identical inputs
within the API's replay window. Read operations are safe to repeat.

A token is never printed or stored in shared context. An explicit
`--token-output` writes a new 0600 file in the ignored private directory; use a
new filename for each output. Use that token privately in
`../checkout-flow/payment_link_checkout_flow.py`, then delete the private file.
The ordinary result contains the safe link ID and version, not the public token.

There is no direct-provider fallback: fake/real dependencies must be configured
on the isolated server. These commands test management; buying through the link
is a separate flow.
