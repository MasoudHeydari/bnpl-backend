# Credit eligibility import — HTTP load harness

Exercises `POST /api/v1/admin/credits/eligibility/import` with a JSON array of
up to **1000** eligibility rows (API / config max).

Policy Maker resolve 10k/30k rpm is a different harness
(`../policy-maker-load/`). This script measures **batch import** HTTP calls
(one request = up to 1000 rows). Report both batch rpm and derived
`approx_rows_per_minute`.

## Requirements

- Live BNPL HTTP base URL (`BNPL_BASE_URL`)
- Gateway-style admin headers:
  - `BNPL_AUTH_SUBJECT_ID`
  - `BNPL_AUTH_TENANT_ID`
  - `BNPL_AUTH_CONTEXT_ID`
  - `BNPL_AUTH_PERMISSIONS` (default `bnpl:credit:allocations:manage:any`)
- Optional `BNPL_IMPORT_GROUP_CODE` — when set, memberships are written for an
  existing group code; when unset, `group_code` is omitted (null → clear
  membership semantics per API).

## Run

```bash
export BNPL_BASE_URL=https://bnpl.example
export BNPL_AUTH_SUBJECT_ID=...
export BNPL_AUTH_TENANT_ID=...
export BNPL_AUTH_CONTEXT_ID=...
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

Also loads unset keys from the repo `.env` via `setdefault`.

## Local note

If no BNPL process is listening, the harness exits 2 / transport failure — that
is an environment limit, not a fabricated pass. In-process batch prevalidation
cost is covered by
`BenchmarkImportEligibilityPrevalidation` in
`pkg/core/usecase/creditallocationuc`.
