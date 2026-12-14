# Credit eligibility import — HTTP load harness

Exercises `POST /api/v1/admin/credits/eligibility/import` with a JSON array of
up to **1000** eligibility rows (API / config max).

Policy Maker resolve 10k/30k rpm is a different harness
(`../policy-maker-load/`). This script measures **batch import** HTTP calls
(one request = up to 1000 rows). Report both batch rpm and derived
`approx_rows_per_minute`.

## Requirements

- Disposable local BNPL Gateway with a loopback origin in `BNPL_BASE_URL`.
- A valid `BNPL_ADMIN_JWT` with `bnpl:credit:allocations:manage:any`.
  Use no manually injected authorization headers.
- Explicit `BNPL_CONFIRM_ISOLATED_IMPORT=1`: this load writes synthetic
  eligibility entries. A loopback TCP address alone cannot prove that the
  gateway uses a disposable database.
- Optional `BNPL_IMPORT_GROUP_CODE` for an existing isolated test group.
  A missing group code uses the API's unassigned/clear membership semantics.
- A fresh test database for reproducible counts. Synthetic row keys are
  deterministic per run; repeating a run on the same database is an upsert,
  not a measurement of fresh row inserts.

## Run

```bash
export BNPL_BASE_URL=http://127.0.0.1:8080
export BNPL_CONFIRM_ISOLATED_IMPORT=1
# Supply BNPL_ADMIN_JWT from a private environment, not a committed file.
# optional:
export BNPL_IMPORT_BATCH_SIZE=1000
export BNPL_LOAD_REQUESTS=5
export BNPL_LOAD_CONCURRENCY=4
export BNPL_LOAD_EXPECT_OK=1
export BNPL_LOAD_OUTPUT=results/latest.json

./scripts/test/credit-eligibility-import-load/run_import_load.sh
```

Paced mode (batch posts per minute):

```bash
export BNPL_LOAD_MODE=paced
export BNPL_LOAD_TARGET_RPM=60
export BNPL_LOAD_DURATION_SEC=30
./scripts/test/credit-eligibility-import-load/run_import_load.sh
```

Also loads unset keys from the repo `.env` via `setdefault`. The base must
still pass the loopback guard. Every request has its own command UUID; there is
no automatic retry. The aggregate report contains counts and timings only.
Non-200 responses fail the harness by default; setting `BNPL_LOAD_EXPECT_OK=0`
allows collecting negative HTTP statuses without counting those as success.

## Local note

If no BNPL process is listening, the harness exits 2 / transport failure — that
is an environment limit, not a fabricated pass. In-process batch prevalidation
cost is covered by
`BenchmarkImportEligibilityPrevalidation` in
`pkg/core/usecase/creditallocationuc`.
