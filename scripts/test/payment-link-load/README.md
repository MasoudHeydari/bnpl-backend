# Payment-link public resolve — HTTP load harness

Concurrent GET harness against `GET /api/v1/payment/links/{token}`.

Supports **fixed** request counts and **paced** open-loop arrivals aimed at
documentation targets (10k rpm sustained / 30k rpm stress). Meeting those rates
requires an authorized disposable local BNPL process, a usable public token, and a host that can
actually sustain the open-loop schedule — document honest results only.

## Inventory context

| Goal | Status |
| --- | --- |
| Policy Maker resolve 10k/30k rpm | Exists: `../policy-maker-load/` (Go + PostgreSQL) |
| Credit eligibility import batch 1000 | Exists: `../credit-eligibility-import-load/` |
| Checkout Hosted GET / optional confirm | Exists: `../checkout-load/` |
| Payment-link resolve paced/fixed HTTP | This folder |

## Run

Copy the suite's `.env.example` to an ignored `.env` and supply its settings.
The file is resolved beside the script independent of working directory. To
choose a different file use `--env-file PATH`. Precedence is CLI, process
environment, suite file, then defaults. A missing file is harmless unless its
path was explicit. Never commit actual actor IDs or credentials.

The direct BNPL origin defaults to `http://127.0.0.1:7080`.
Use a dedicated local BNPL process with `APP_ENVIRONMENT=test`, a disposable
database and `BNPL_TEST_ISOLATED=1`. The client discovers the listener PID
on Linux; set `BNPL_TEST_PID` only to select it explicitly.
Requests do not use proxies or redirects. Latency percentiles measure only
the HTTP exchange for usable responses. A rejected target or failed request
counts as an error, not a latency sample. Wall time and throughput still
include per-request target checks and client work.


Create an eligible merchant and issue its link first; Development init does not
seed a merchant, outlet, terminal, or link. Do not print the issued token.

```bash
export BNPL_BASE_URL=http://127.0.0.1:7080
export BNPL_TEST_ISOLATED=1
export BNPL_PAYMENT_LINK_TOKEN=mpl_...
# fixed (default):
export BNPL_LOAD_CONCURRENCY=8
export BNPL_LOAD_REQUESTS=200

./scripts/test/payment-link-load/run_resolve_load.sh
```

Paced (best-effort open loop):

```bash
export BNPL_LOAD_MODE=paced
export BNPL_LOAD_TARGET_RPM=10000
export BNPL_LOAD_DURATION_SEC=3
export BNPL_LOAD_CONCURRENCY=64
export BNPL_LOAD_OUTPUT=results/latest.json
./scripts/test/payment-link-load/run_resolve_load.sh
```

The public route does not need actor credentials. Use the existing isolated
Development rate-limit settings; this runner neither fabricates trusted
client proof nor weakens configured rate limits. A server requiring gateway
client context will fail closed.

Exit non-zero on transport errors or unexpected statuses (default allows
`200`/`404`; set `BNPL_LOAD_EXPECT_OK=1` to require all `200`).
