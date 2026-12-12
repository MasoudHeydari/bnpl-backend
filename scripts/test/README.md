# Manual / harness test scripts

Python and shell helpers used to smoke-test live BNPL flows, run HTTP/policy
load profiles, and bootstrap integration-test Postgres. Keep new flow scripts
here — do not drop them at `scripts/` root.

| Path | Purpose |
| --- | --- |
| `lib/` | Shared Python helpers (`api_client`, CLI styling, `http_load`) |
| `checkout-flow/` | Hosted checkout confirm smoke |
| `checkout-load/` | Hosted GET / optional confirm-status HTTP load |
| `credit-eligibility-import-load/` | Admin eligibility import batch≤1000 HTTP load |
| `merchant-terminal/` | Merchant terminal lifecycle smoke |
| `payment-link-load/` | Public payment-link resolve HTTP load (fixed + paced) |
| `policy-maker-load/` | Policy Maker resolve load (10k/30k rpm + EXPLAIN) |
| `testing/` | `make test-integration` Postgres harness |

## Documentation targets (not automatic claims)

| Target | Where measured |
| --- | --- |
| 10k rpm sustained / 30k rpm stress policy resolve | `policy-maker-load/` → `doc/delivery/performance-report.md` |
| 1000 policies / family | `POLICY_LOAD_POLICIES` / full preset |
| 1M credit-group members | Supported by knobs; **not** claimed until measured — see performance report |
| Import batch 1000 | API max + `credit-eligibility-import-load/` |

Ops scripts stay outside this tree (`scripts/runtime`, `scripts/kafka`,
`scripts/verification`).
