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

```bash
export BNPL_BASE_URL=http://127.0.0.1:7080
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

Also loads unset keys from the repo `.env` via `setdefault`. Set the origin
explicitly. The optional Confirm POST is not a load test of many independent
purchases; it reuses one checkout. Never run it against shared systems.
