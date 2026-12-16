# Credit eligibility import — HTTP load harness

Exercises `POST /api/v1/admin/credits/eligibility/import` with a JSON array of
up to **1000** eligibility rows (API / config max).

Policy Maker resolve 10k/30k rpm is a different harness
(`../policy-maker-load/`). This script measures **batch import** HTTP calls
(one request = up to 1000 rows). Report both batch rpm and derived
`approx_rows_per_minute`.

## Requirements

- Disposable local BNPL with a loopback origin in `BNPL_BASE_URL`.
- An isolated admin fixture: `BNPL_ADMIN_{SUBJECT,TENANT,CONTEXT}_ID`.
  The tester uses the route's actual `bnpl:credit:allocations:manage:any` permission.
- Explicit `BNPL_CONFIRM_ISOLATED_IMPORT=1`: this load writes synthetic
  eligibility entries. A loopback TCP address alone cannot prove that the
  BNPL process uses a disposable database.
- Optional `BNPL_IMPORT_GROUP_CODE` for an existing isolated test group.
  A missing group code uses the API's unassigned/clear membership semantics.
- A fresh test database for reproducible counts. Synthetic row keys are
  deterministic per run; repeating a run on the same database is an upsert,
  not a measurement of fresh row inserts.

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
export BNPL_CONFIRM_ISOLATED_IMPORT=1
# Configure the isolated admin in the suite's private .env.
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

Every request has its own command UUID; there is
no automatic retry. The aggregate report contains counts and timings only.
Non-200 responses fail the harness by default; setting `BNPL_LOAD_EXPECT_OK=0`
allows collecting negative HTTP statuses without counting those as success.

## Local note

If no BNPL process is listening, the harness exits 2 / transport failure — that
is an environment limit, not a fabricated pass. In-process batch prevalidation
cost is covered by
`BenchmarkImportEligibilityPrevalidation` in
`pkg/core/usecase/creditallocationuc`.
