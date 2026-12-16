# Policy Maker load profile

Measures `policymanagementuc.Runtime` (the Dynamic Policy runtime) against a real
PostgreSQL: seeded policy volume, mixed resolve workload, throughput, latency
percentiles, SQL statement counts and `EXPLAIN (ANALYZE, BUFFERS)` plans.

The driver is a Go integration test
(`pkg/core/usecase/policymanagementuc/load_integration_test.go`, build tags
`development && integration`). The shell script only sets presets.

Results and the measured numbers belong in
[`doc/architecture/policy-maker-performance.md`](../../../doc/architecture/policy-maker-performance.md).
Nothing here is a capacity claim until that document records a measurement.

## Requirements

- A **disposable** PostgreSQL (18.x like CI). The test creates a unique schema
  `policy_it_<uuid>` from `000_schema.sql` and drops it afterwards.
- By default a disposable PostgreSQL container starts and is cleaned up by
  the integration harness. Docker or Podman and access to the configured
  image are required.
- To use an already isolated database, supply `COLLECTIONS_TEST_DATABASE_URL`
  and explicitly set `POLICY_LOAD_CONFIRM_ISOLATED=1`. Never use a shared or
  production database.

Copy `.env.example` to `.env` for suite-local overrides, or pass
`--env-file PATH` from any working directory. The explicit `smoke` or `full`
argument takes precedence over `POLICY_LOAD_FULL`; process environment takes
precedence over the suite file. This is a PostgreSQL integration benchmark,
not an HTTP client.

## Run

```bash
# CI-sized: 50 policies/family, 3s phases at 10k and 30k requests/minute
scripts/test/policy-maker-load/run_load_test.sh

# Full: 1000 policies/family, 30s phases at 10k, 30k and unthrottled ("max")
scripts/test/policy-maker-load/run_load_test.sh full

# Add credit-group membership volume (OwnerScopes lookups + membership fence)
POLICY_LOAD_MEMBERS=100000 scripts/test/policy-maker-load/run_load_test.sh full
```

The run prints a JSON summary and writes
`scripts/test/policy-maker-load/results/<mode>-<timestamp>.json` plus a sibling
`.explain.txt` with all `EXPLAIN (ANALYZE, BUFFERS)` plans. Result files are
git-ignored because they are machine specific.

## Configuration

| Variable | Default | Meaning |
| --- | --- | --- |
| `POLICY_LOAD_CONFIRM_ISOLATED` | 0 | Required only when supplying a disposable database URL. |
| `POLICY_LOAD_FULL` | unset | `1` selects the full preset (1000 policies, 30s, `max` phase, 64 workers). |
| `POLICY_LOAD_POLICIES` | 50 (full: 1000) | Published policies per family (global scope). Hard maximum 1000, the per-scope runtime candidate cap. |
| `POLICY_LOAD_MEMBERS` | 0 | Credit owners placed in the `load_test_group` group. Requests then call `FenceMembership` + `OwnerScopes`. Seeded with set-based SQL in batches of 50k. |
| `POLICY_LOAD_DURATION` | 3s (full: 30s) | Duration of each phase. |
| `POLICY_LOAD_PHASES` | `10000,30000` (full adds `max`) | Requests/minute per phase; `max` is an unthrottled closed loop. |
| `POLICY_LOAD_WORKERS` | 32 (full: 64) | Concurrent request goroutines (pool connections = min(workers, 48)). |
| `POLICY_LOAD_P99_MS` | unset | Optional: fail a paced phase if response p99 exceeds this. |
| `POLICY_LOAD_OUTPUT` | `results/latest.json` | Result file path. |

### Heaviness and limits

- `POLICY_LOAD_MEMBERS=1000000` is supported but heavy: it inserts three rows per
  member (owner, eligibility entry, membership) and needs several GB of disk and
  minutes of seeding. Prefer 10k–100k on small machines and say so in the
  report. The number actually used is stored in the result `config`.
- Only a sample (about 5000) of member owners is used as request subjects, so the
  membership lookup is index-driven but the sampled rows stay cache-hot. Treat
  membership latency as a lower bound for a cold, 1M-row working set.
- The load generator runs on the same host as PostgreSQL unless the URL points
  elsewhere; the result `environment` block records this.

## Workload mix

| Share | Request | What it exercises |
| --- | --- | --- |
| 40% | `Resolve` `repayment_reminder`, global | Family lock + revision read; compiled global snapshot is cached. |
| 30% | `Resolve` `initial_credit_limit`, owner with 3 owner-scope assignments | Uncached `RuntimeCandidates` for the owner scope on every request. |
| 25% | `Resolve` `initial_credit_limit`, owner without assignments (or a group member when members > 0) | Empty owner scope; with members also `FenceMembership` + `OwnerScopes`. |
| 5% | `Historical` lookup | Immutable version load; process cache is bounded to 512 entries. |

Every request is its own transaction (`Conn` → `Tx`), validates that the
expected highest-priority assignment won, and counts as an error otherwise.

## Method

- **Paced phases** are open loop: arrivals are scheduled at fixed intervals and
  latency is measured from the *scheduled* arrival (response time), so queueing
  delay is included and coordinated omission is avoided. Service latency
  (excluding queue wait) is reported separately.
- **`max`** is a closed loop that runs until the deadline; it reports the
  throughput the host sustained, not a target.
- `target_met` means achieved ≥ 98% of the target rate with zero errors.
- `sql_statements_per_request` counts every statement pgx sent on the load pool
  (a pgx `QueryTracer`), including `BEGIN` and `COMMIT`.
- The family lock is held until commit, so these numbers include lock traffic.

## EXPLAIN helper

The Go profile always writes plans for `RuntimeRevision`, `RuntimeCandidates`
(global, owner, credit group), historical lookup, receipt editor lookup,
priority conflict check, optional `OwnerGroup`, and the late-fee claim.

The late-fee claim SQL is a constant inside
`installmentrp.ClaimOverdueForLateFee`; the profile runs it once through the
tracer, captures the statement and replays it under `EXPLAIN`. This profile does
not seed installments, so that plan shows the anti-join shape on an empty table,
**not** its real-data cost.

For ad-hoc inspection use [`explain.sql`](explain.sql) with `psql`.
