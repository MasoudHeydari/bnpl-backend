# Performance report — Phases 1–6 close

> Earlier measurements have their original scope and are not production Payment Link HTTP or shared Redis capacity. See the current addendum.

**Date:** 2026-12-07  
**Persian:** [`performance-report.fa.md`](performance-report.fa.md)  
**Rule:** numbers below are **measured** or explicitly marked **not measured**.
No capacity claim for multi-node production.

Detail for Policy Maker design + EXPLAIN history:
[`doc/architecture/policy-maker-performance.md`](../architecture/policy-maker-performance.md).

## Documentation targets

| Target | Meaning |
| --- | --- |
| 10k rpm sustained | ~167 req/s open-loop Policy Maker resolve |
| 30k rpm stress | 500 req/s open-loop Policy Maker resolve |
| 1000 policies / family | Runtime candidate cap (full load preset) |
| 1M credit-group members | Membership fence + OwnerScopes at scale |
| Import batch 1000 | Admin eligibility import max items / call |

## Harness inventory (`scripts/test/`)

| Harness | What it measures | Run this close |
| --- | --- | --- |
| `policy-maker-load/` | PostgreSQL-backed Dynamic Policy Runtime | **Yes** — smoke against local `bnpl-db` |
| `payment-link-load/` | HTTP `GET /api/v1/payment/links/{token}` fixed/paced | **No live BNPL** — exit 2 (missing base URL/token) |
| `credit-eligibility-import-load/` | HTTP import batch ≤1000 | **No live BNPL** — exit 2 |
| `checkout-load/` | Hosted GET / optional confirm-status | **No live BNPL** — exit 2 |
| `BenchmarkImportEligibilityPrevalidation` | In-process 1000-row import prevalidation | **Yes** |

## Environment (this close)

| Item | Value |
| --- | --- |
| Host | Intel Core i7-8565U (8 threads), ~7.6 GiB RAM, ~2.8 GiB available at sample |
| Placement | Load generator + PostgreSQL on **one** laptop node |
| PostgreSQL | 18.7 in Docker `bnpl-db` (`shared_buffers=128MB`, `max_connections=100`) |
| BNPL HTTP process | **Not running** (infra only: db/kafka/grafana/…) |
| 1M members | **Not run** — host memory-pressured; prior full profile used **100k** |

## Measured: Policy Maker Runtime (smoke, 2026-12-07)

Command:

```bash
COLLECTIONS_TEST_DATABASE_URL=postgres://…@127.0.0.1:5432/bnpl_db?sslmode=disable \
  POLICY_LOAD_OUTPUT=scripts/test/policy-maker-load/results/smoke-roadmap-close.json \
  scripts/test/policy-maker-load/run_load_test.sh smoke
```

Config: 50 policies/family, 0 members, 3s phases, 32 workers. Errors: **0**.

| Phase | Target rpm | Achieved rpm | Completed | Response p50 / p95 / p99 / max (ms) | Error rate | `target_met` |
| --- | --- | --- | --- | --- | --- | --- |
| Steady | 10,000 | 10,013 | 500 | 2.05 / 2.93 / 5.97 / 12.3 | 0 | true |
| Stress | 30,000 | 29,933 | 1,500 | 1.75 / 2.70 / 5.23 / 30.6 | 0 | true |

SQL statements/request ≈ 4.3–4.4 (includes `BEGIN`/`COMMIT`). Artifact:
`scripts/test/policy-maker-load/results/smoke-roadmap-close.json` (+ `.explain.txt`).

## Measured earlier: full profile + 100k members (2026-12-05)

From `full-100k-members.json` / policy-maker-performance.md — **not re-run** this close
(memory). 1000 policies/family, 100k members, 30s phases, 64 workers:

| Phase | Target | Achieved | Response p50 / p95 / p99 (ms) | Errors |
| --- | --- | --- | --- | --- |
| Steady | 10k rpm | 10,002 | 1.52 / 2.72 / 4.52 | 0 |
| Stress | 30k rpm | 30,001 | 1.34 / 2.73 / 7.29 | 0 |
| Unthrottled | none | ~190k rpm (~3.17k rps) | 17.96 / 42.26 / 59.23 | 0 |

## Measured: import batch prevalidation (CPU only)

```text
BenchmarkImportEligibilityPrevalidation-8    1710    717258 ns/op    136656 B/op    10 allocs/op
```

≈ 0.72 ms to prevalidate 1000 rows in-process. **No PostgreSQL import soak** and
**no HTTP import rpm** on this host (BNPL API down).

## Not measured (honest gaps)

| Item | Why |
| --- | --- |
| Payment-link resolve 10k/30k rpm HTTP | No live BNPL + token |
| Credit import HTTP batch throughput | No live BNPL + admin auth |
| Checkout evaluate/confirm under load | No live session/OTP/FC; harness is Hosted-GET-first |
| 1,000,000 credit-group members | ~7.6 GiB host; three rows/member; prefer dedicated box |
| Multi-replica / networked prod topology | Single node |
| Late-fee claim on populated installments | Profile seeds empty installments |

## EXPLAIN notes (smoke run)

Plans in `smoke-roadmap-close.explain.txt` (ANALYZE, BUFFERS). Hot paths remain
index-shaped on the small smoke dataset; shared buffer hits dominate. Representative:

| Statement | Approx execution | Shape |
| --- | --- | --- |
| Receipt editor lookup | ~0.04 ms | index-only `idx_policy_command_editors` |
| Historical published version | ~0.13 ms | small-table scans on smoke seed |
| Late-fee claim (empty installments) | ~0.05 ms | anti-join skeleton only — **not** prod volume |

Full-profile EXPLAIN (100k members / 1000 policies) is recorded in
`policy-maker-performance.md` (OwnerGroup ~0.06 ms index; global 1000-candidate
load ~2.9 ms on cache miss).

## Conclusions allowed

- On this single laptop + local Postgres 18.7, Policy Maker **met** 10k and 30k
  rpm smoke targets with **0 errors** (2026-12-07).
- Prior full profile with **1000 policies** and **100k members** also met both
  targets (2026-12-05).
- **No** claim for 1M members, HTTP payment-link/import/checkout rpm, or
  production multi-node SLOs.

## Phase 6 remediation measurements and limitations

A pure Go canonical token validation microbenchmark measured 176.1–308.3 ns/op and 0 allocations under the local fixture. Real Envoy v1.39.0 configuration validation and one ordinary loopback request verified header propagation and log redaction; this is not HTTP capacity or real edge provenance. The Redis adapter was verified against miniredis, including fixed-window TTL, not native shared Redis. Real PostgreSQL lifecycle/Sales tests verify invariants and query shape, not production capacity. No 10k/30k requests-per-minute Payment Link result is claimed. Existing operational goals still need a representative configured frontend/Gateway/BNPL/Redis stack and confirmed usage profile.

Historical sales query shape was checked on a synthetic 111-contract / 104-sale PostgreSQL 18.7 fixture: a 20-row page used the activated-merchant sales and checkout contract indexes (1.582 ms, 66 shared hits). Count used a sequential scan over the small merchant cohort plus the checkout index (5.981 ms, 220 shared hits). These timings do not establish a service SLA or a large-merchant capacity figure.
