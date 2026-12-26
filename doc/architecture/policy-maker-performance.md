# Policy Maker performance verification

This document records what was **actually measured** for the Policy Maker
Dynamic Policy runtime (`policymanagementuc.Runtime`, `dynamicpolicy` resolver,
`managedpolicyrp`). It is not a capacity statement for production. Numbers apply
only to the hardware and configuration below. Anything not listed under
"Measured" was **not measured**.

Design and semantics (composition strategies, scope and priority resolution,
revision fencing, historical resolution) are described in
[Policy Maker architecture](policy-maker.md); this document only records
measurements. All registered families use `first_match`. `collect_matches`
(`BenchmarkSelectCollectMatches`) and `deny_overrides` (not benchmarked) are
strategies that no registered family uses yet; the collect benchmark runs over a
synthetic benchmark family.

Reproduce with:

```bash
go test -tags=development ./pkg/core/policy/dynamicpolicy/ -bench=. -benchmem -count=1 -run '^$'

COLLECTIONS_TEST_DATABASE_URL=postgres://... \
  scripts/test/policy-maker-load/run_load_test.sh full
```

See [`scripts/test/policy-maker-load/README.md`](../../scripts/test/policy-maker-load/README.md)
for every knob.

## Hardware and software discovery

Measured on 2026-12-05, a developer workstation. The load generator, the Go
benchmarks and PostgreSQL ran **on the same host**, which was also running a
desktop session and other applications.

| Item | Value |
| --- | --- |
| `uname -a` | `Linux masoud-heydari 7.0.0-44-generic #44~24.04.1-Ubuntu SMP PREEMPT_DYNAMIC Tue Nov 10 20:33:11 UTC 2 x86_64 x86_64 GNU/Linux` |
| `nproc` | 8 (Intel Core i7-8565U, 4 cores / 8 threads, 1.8 GHz base, 4.6 GHz max; 63% scaling at sampling time) |
| `free -h` | 7.6 GiB RAM, about 5.9 GiB already used and about 1.7 GiB available before the run; 15 GiB swap with about 7.5 GiB in use. The host was memory-pressured. |
| Disk | NVMe |
| Go | go1.26.2 linux/amd64 |
| PostgreSQL | 18.7 (`PostgreSQL 18.7 on x86_64-pc-linux-gnu, compiled by gcc 7.5.0`), Zonky embedded binaries started with `initdb` defaults plus `fsync=off`, `max_connections=300`; `shared_buffers=128MB` (default) |
| PostgreSQL placement | local, TCP `127.0.0.1`, no network hop |

Why an ad-hoc server: the standard `make test-integration` runner needs a
Docker daemon, which was not running on this machine. The PostgreSQL 18.7
binaries were fetched from Maven Central and run in a temporary directory.
`fsync=off` flatters write paths; the measured workload is almost entirely
reads under a shared advisory lock, so the effect on these numbers is expected
to be small, but it was not isolated.

## Targets

| Target | Statement |
| --- | --- |
| In-memory evaluator | p99 < 5 ms for a resolve over a loaded snapshot (documentation target) |
| Steady load | 10,000 requests/minute (about 167 requests/s) |
| Stress load | 30,000 requests/minute (500 requests/s) |

## Measured: in-memory evaluator (Go benchmarks)

`resolver_bench_test.go`; compiled predicates over an already-built `Snapshot`;
no SQL, no JSON decode of rows. Each snapshot has the stated number of
candidates in **each** of two scopes (global and one owner), each with a
6-node condition (`all`/`any`/`not`, integer comparison, string `eq` and `in`).
One candidate in five matches. p50/p99 are from 20,000 individually timed calls
taken after the throughput loop (so per-call clock reads do not inflate
`ns/op`).

```text
goos: linux
goarch: amd64
pkg: github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy
cpu: Intel(R) Core(TM) i7-8565U CPU @ 1.80GHz
BenchmarkResolveFirstMatch/candidates_per_scope=10-8         	  236661	      4874 ns/op	    130583 max-ns	      3688 p50-ns	     12455 p99-ns	    1944 B/op	       8 allocs/op
BenchmarkResolveFirstMatch/candidates_per_scope=100-8        	   33916	     34965 ns/op	    346540 max-ns	     32662 p50-ns	    116241 p99-ns	   16024 B/op	      11 allocs/op
BenchmarkResolveFirstMatch/candidates_per_scope=1000-8       	    2337	    557259 ns/op	  14765513 max-ns	    369612 p50-ns	   1701327 p99-ns	  253592 B/op	      15 allocs/op
BenchmarkSelectCollectMatches/candidates_per_scope=10-8      	  258146	      7610 ns/op	    176718 max-ns	      4459 p50-ns	     17357 p99-ns	    2696 B/op	      11 allocs/op
BenchmarkSelectCollectMatches/candidates_per_scope=100-8     	   20188	     56926 ns/op	   3036434 max-ns	     41490 p50-ns	    210889 p99-ns	   24648 B/op	      50 allocs/op
BenchmarkSelectCollectMatches/candidates_per_scope=1000-8    	    2137	    762655 ns/op	  22815378 max-ns	    410708 p50-ns	   2413817 p99-ns	  341704 B/op	     414 allocs/op
BenchmarkConditionMatch-8                                    	 8073668	       157.0 ns/op	      7737 max-ns	       171.0 p50-ns	       255.0 p99-ns	       0 B/op	       0 allocs/op
PASS
ok  	github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy	89.403s
```

A first run on the same host, taken while PostgreSQL was also being seeded,
gave the same shape: first-match at 1000 per scope p99 1.81 ms, collect at 1000
per scope p99 2.77 ms, condition match p99 468 ns.

Reading the numbers:

- At the largest admitted snapshot (1000 candidates per scope, 2000 conditions
  evaluated worst case) the measured p99 was about 1.7 ms (first match) and
  2.4 ms (collect matches), under the 5 ms target **on this host**.
- `max` values (15-23 ms) are single outliers in a 20,000-call sample on a
  loaded desktop (GC and scheduling); the p99 target is not a max target. They
  show the target has little headroom on a noisy host for `collect_matches` at
  full size.
- Cost grows linearly with candidates evaluated, as expected for an unindexed
  per-scope scan of compiled predicates. A condition match itself is about
  160 ns with zero allocations.
- Not benchmarked: `NewSnapshot` compilation of 1000 rows (happens only on a
  revision change), `compileRows` JSON decoding, `deny_overrides`
  (`ClassifyEffect`).

## Measured: PostgreSQL-backed Runtime (load profile)

`load_integration_test.go`, run with `POLICY_LOAD_FULL=1 POLICY_LOAD_MEMBERS=100000`.

Dataset: 1000 published policies in each of `repayment_reminder` and
`initial_credit_limit` (global scope, priorities 1..1000, i.e. exactly the
1000-candidate cap); 200 owners with 3 owner-scope assignments each; 3
credit-group assignments; **100,000** credit-group members (not 1,000,000, see
below).

Workload mix (per request, one transaction each, 64 workers, 48 pool
connections):

| Share | Request |
| --- | --- |
| 40% | `Resolve` `repayment_reminder` (global, cached snapshot) |
| 30% | `Resolve` `initial_credit_limit` for an owner with owner-scope assignments (+ `FenceMembership` + `OwnerScopes`) |
| 25% | `Resolve` `initial_credit_limit` for a group member (`FenceMembership` + `OwnerScopes`, owner and group candidate loads) |
| 5% | `Historical` published-version lookup |

Every request verified that the expected highest-priority assignment won; all
phases had **0 errors**.

| Phase | Target | Achieved | Completed | Response p50 / p95 / p99 / max (ms) | Service p99 (ms) | SQL statements/request |
| --- | --- | --- | --- | --- | --- | --- |
| Steady, 30 s | 10,000 rpm | 10,002 rpm | 5,000 | 1.52 / 2.72 / 4.52 / 43.6 | 3.73 | 5.72 |
| Stress, 30 s | 30,000 rpm | 30,001 rpm | 15,000 | 1.34 / 2.73 / 7.29 / 35.1 | 6.35 | 5.75 |
| Unthrottled (closed loop), 30 s | none | 190,154 rpm (about 3,170 req/s) | 95,117 | 17.96 / 42.26 / 59.23 / 136.9 | 59.23 | 5.74 |

- "Response" is measured from the scheduled arrival (open loop), so queueing is
  included. "Service" excludes queue wait.
- SQL statements/request counts every statement pgx sent, including `BEGIN`
  and `COMMIT`.
- The unthrottled row is the throughput this host sustained for 30 s with load
  generator and PostgreSQL contending for the same 8 threads; it saturated the
  48-connection pool and CPU, hence the high latency. It is a ceiling for this
  host, not a production capacity.
- On the 10k-rpm and 30k-rpm phases the p99 response time was 4.52 ms and
  7.29 ms. The 30k-rpm p99 **exceeds** 5 ms on this loaded host; the 5 ms
  target is documented for the in-memory evaluator only, and no SQL-inclusive
  latency SLO was asserted.

A smaller CI-sized run (50 policies per family, no members, 3 s phases) also
met both targets with 0 errors: p99 response 1.96 ms at 10k rpm and 1.78 ms at
30k rpm, 4.3 statements/request. It is too short to support any conclusion
beyond "the harness works".

## EXPLAIN (ANALYZE, BUFFERS)

Plans are written by the profile to `scripts/test/policy-maker-load/results/*.explain.txt`
(git-ignored). Observed on the dataset above (all buffer reads were shared hits;
tables fit in `shared_buffers`):

| Statement | Execution time | Plan shape |
| --- | --- | --- |
| `RuntimeRevision` | 0.02 ms | index scan `policy_family_revisions_pkey` |
| `RuntimeCandidates`, owner scope (3 rows) | 0.08 ms | index scan `idx_policy_assignments_active_lookup`, hash join versions, nested loop policies |
| `RuntimeCandidates`, credit-group scope (3 rows) | 0.07 ms | same |
| `RuntimeCandidates`, global scope (1000 rows) | about 2.9 ms | bitmap scan on `idx_policy_assignments_active_lookup`, hash join, sort, `LIMIT 1001`; only paid on a cache miss |
| `OwnerGroup` membership lookup (100k members) | 0.06 ms | index scan on `credit_eligibility_entries_credit_owner_id_key`, lateral index probe on memberships |
| Historical published-version lookup | 0.03 ms | index scans on `policies_pkey` and `policy_versions_policy_id_version_key` |
| Receipt editor lookup (publish) | 0.01 ms | index-only scan `idx_policy_command_editors` |
| Priority conflict check (activate/reorder) | 0.04 ms | index scan `idx_managed_policy_assignment_scope` |

Observation, not a finding to act on yet: for `RuntimeCandidates` the planner
chose `idx_policy_assignments_active_lookup`, while the priority conflict check
used the managed-only `idx_managed_policy_assignment_scope`. At 1000 rows per
scope and these table sizes the candidate load is cheap; whether the managed
index is ever preferred for candidate loads at larger scale was not measured.

**Late-fee claim.** `installmentrp.ClaimOverdueForLateFee` is a constant inside
the function. The profile captures it through a pgx tracer and replays it under
`EXPLAIN`, but the profile seeds **no installments**. The recorded plan
(`late_fee_claim_empty_installments`) therefore only shows the anti-join
structure against `policy_versions`/`policies` for the `collections` family and
costs about 0.17 ms on an empty `installments` table. **Its cost on production
volumes was not measured.**

## Not measured in this environment

| Not measured | Reason |
| --- | --- |
| 1,000,000 credit-group members | Memory-pressured host (about 1.7 GiB available, swap in use) and three inserted rows per member; 100,000 was the measured scale. The profile supports `POLICY_LOAD_MEMBERS=1000000` but it has not been run. |
| Multi-replica or networked deployment | Single local PostgreSQL and a single process; no network latency, no connection pooler (PgBouncer), no replicas. |
| Cold cache / larger-than-memory working set | All data fit in `shared_buffers`; sampled member owners stay cache-hot. |
| Write paths under load (CreatePolicy, Publish, Activate, Reorder) | Correctness is covered by `lifecycle_integration_test.go`; throughput and exclusive family-lock contention against concurrent resolves were not load tested. |
| Effect of the shared family lock on readers during a long writer | Only correctness (a reader waits for an uncommitted writer) is tested. |
| Production hardware, `fsync=on`, real WAL | `fsync=off` development server. |
| Late-fee claim on realistic installment volume | No installment fixtures; see above. |
| Runtime cache invalidation across many replicas | The runtime re-reads the durable revision per request by design; multi-process behaviour was tested with two pools only. |
| `deny_overrides` evaluation | Not benchmarked. |

## Conclusions allowed by this data

- On this workstation, the PostgreSQL-backed Runtime sustained 10,000 and
  30,000 requests/minute for 30 s with zero errors and a p99 response time of
  4.5 ms and 7.3 ms respectively, with load generator and database sharing the
  host.
- The in-memory evaluator met the 5 ms p99 documentation target at the maximum
  admitted snapshot size, with limited headroom for `collect_matches`.
- No production capacity, headroom, or 1M-member scale claim is made.

## 2026-12-08 independent remediation: before/after Go-to-PostgreSQL

Measured with Go 1.26.10, PostgreSQL 17.12 on loopback, the shared AMD EPYC
Linux host, 1,000 policies per family, 1 million synthetic group members,
32 workers, 24 database connections, and 30 seconds per open-loop phase.
The request stream sampled a subset of the seeded membership population. Other
verification and build work also ran on this shared host; these are not
controlled comparative latency experiments.

| Target | Baseline completed / achieved RPM / response p99 | Updated completed / achieved RPM / response p99 |
| --- | --- | --- |
| 10,000 RPM | 5,000 / 9,997.85 / 85.10 ms | 5,000 / 10,001.11 / 162.11 ms |
| 30,000 RPM | 15,000 / 29,989.27 / 423.68 ms | 15,000 / 30,001.06 / 211.13 ms |

Zero functional errors in all four phases. The updated rollout averaged
5.709 and 5.761 SQL statements per request. Median improved on both runs;
the response tail did not move uniformly. Scoped candidate reads used the
managed-scope index and the published policy/version primary keys; the tiny
revision table used a sequential scan in this fixture. Metrics are for Go
Runtime and PostgreSQL, not HTTP end-to-end capacity.

At 1,000 candidates per scope, the updated in-memory resolver decreased
per-call allocations from 130,448 B to 4,992 B for `first_match` and from
471,680 B to 103,408 B for `collect_matches`, by copying only the returned
selection instead of intermediate matches. Updated p99 was 0.329 ms and
1.109 ms on a repeat, but 4.624 ms and 9.221 ms on the earlier shared-host run.
Thus both met 5 ms on the repeat, and `collect_matches` did not meet it
consistently under concurrent host activity. It is not a production SLO claim.
