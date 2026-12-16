# Merchant sales

Configure the [local test target](../README.md#local-test-target) and copy this suite's
`.env.example` to `.env`. The file is resolved beside the script, regardless of
working directory. Use `--env-file PATH` to override it. Configuration precedence
is CLI, process environment, suite file, then safe defaults.

Set the isolated Merchant fixture actor. The client sends only `bnpl:contracts:read:merchant`.

```sh
./scripts/test/merchant-sales/run_merchant_sales_flow.sh --pagination page --page 1 --limit 20
./scripts/test/merchant-sales/run_merchant_sales_flow.sh --pagination keyset --channel payment_link
```

The script calls `GET /api/v1/merchant/sales` for historically completed
sales within the current workspace's permitted outlets. It shows the
response data and pagination metadata. An empty page is still a successful
HTTP 200. Keyset mode accepts both `--after-id` and `--after-created-at` from
the previous page, or neither. Page mode uses `--page`. The server always
sorts newest first. Channel choices are `online`, `pos`, and `payment_link`.
This flow is read-only and safe to repeat. It reads persisted BNPL history
with either provider mode and does not confirm a live provider payment.
