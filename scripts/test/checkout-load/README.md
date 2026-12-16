# Checkout evaluate/confirm — minimal HTTP load harness

Against an authorized disposable **local** BNPL process with a usable Hosted checkout token:

| Action | How |
| --- | --- |
| Hosted GET (default) | `BNPL_CHECKOUT_TOKEN=cs_...` |
| Confirmation status | `BNPL_CHECKOUT_CONFIRM_STATUS=1` |
| Confirm POST (opt-in) | `BNPL_CHECKOUT_CONFIRM=1` + body JSON |

Full Partner create → select → OTP → confirm under 10k/30k rpm is **not**
automated here: it needs terminal credentials, OTP delivery, and Financial Core.
Use `../checkout-flow/` for interactive smoke; use this folder only when a
session token already exists.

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


```bash
export BNPL_BASE_URL=http://127.0.0.1:7080
export BNPL_TEST_ISOLATED=1
export BNPL_CHECKOUT_TOKEN=cs_...
export BNPL_LOAD_REQUESTS=50
export BNPL_LOAD_CONCURRENCY=8

./scripts/test/checkout-load/run_checkout_load.sh
```

Paced:

```bash
export BNPL_LOAD_MODE=paced
export BNPL_LOAD_TARGET_RPM=1000
export BNPL_LOAD_DURATION_SEC=5
./scripts/test/checkout-load/run_checkout_load.sh
```

For authenticated Payment Link continuation reads or confirms, set
`BNPL_CHECKOUT_CHANNEL=payment_link` and the customer fixture's
`BNPL_CUSTOMER_{SUBJECT,TENANT,CONTEXT}_ID`. No identity headers are sent
for Hosted GET, confirmation-status, or OTP-based Hosted Confirm.

The optional Confirm POST is not a load test of many independent
purchases; it reuses one checkout. Never run it against shared systems.
