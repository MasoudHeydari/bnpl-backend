# Phase 6 independent review remediation

**Reviewed source and starting HEAD:** `717eb817cc18cfba6496a0971a9d60acb900e1cc`  
**Branch:** `feat/person-shared-credit-v1-20261124`  
**Candidate:** local working tree. No staging, commit, push, deployment or Phase 7.  
**Approval boundary:** technical remediation and local evidence only; independent acceptance and production readiness are separate decisions.

## Finding disposition and traceability

| Finding | Severity | Original impact and current behavior | Evidence and limits |
| --- | --- | --- | --- |
| P6-01 | Critical | Payment Link JSON discarded authoritative financing terms. GET, Selection and reconfirmation now project shared Offer economics, true plan code/version, installments and fee components without exposing internal IDs or commission. | Gin JSON contract tests, persisted projection tests, generated Swagger; no assumption that browser/UI or real FC acceptance follows. If compensation reopens the checkout without a fresh Offer, the customer must re-evaluate before accepting. |
| P6-02 | High | Merchant-level key collided across independent purchases. Exact customer + logical root + bounded digest now scopes the key; immutable source version, amount, currency and channel must match. | Pure key/replay tests and isolated PostgreSQL independent customers/roots; conflicts never rebind. Existing merchant-scoped DB unique constraint remains the durable fence. |
| P6-03 | High | Concurrent create recovery used the wrong lookup/transaction path. Only the known PostgreSQL checkout identity conflicts trigger post-rollback lookup and authorized replay. | Synchronized real PostgreSQL recovery proves one checkout and no side effects. Genuine unrelated failures are not treated as replay. |
| P6-04 | Critical | Merchant-only authorization ignored outlet restrictions. Current merchant permissions, outlet scope and exact-version attribution apply to management and issuance replay. A selected empty scope returns no records. | Use-case and HTTP contract tests; actual Merchant Service workspace authorization and gateway permission verification remain external. |
| P6-05 | High | Mandatory Presence facts could be stale, mismatched or unchecked. Exact merchant/outlet/Presence identities, kind, operational status and effective aggregate version are validated at issuance, new checkout and first commitment. | Tests cover active, inconsistent equal version, newer local closed and merchant fence. Public GET uses local status without an external RPC. Real Merchant reference/event delivery and cross-service consistency remain unverified. |
| P6-06 | High | Expired/revoked sources blocked customer history while stale writes could proceed. Option A is enforced: exact source for new commitment; owned history and prior durable payout/payment outcomes retain recovery. | Local authenticated continuation, bound confirmation-attempt gate, fixed server-built callbacks, PostgreSQL source fence. Frontend reauthentication/browser refresh and actual provider redirects require separate acceptance. |
| P6-07 | High | Selected-version-first acquisition could vary by caller. The root is the stable shared gate; merchant/outlet/Presence parent locks precede it where foreign keys require them; version locks follow it. | PostgreSQL schema/row fences, repository ownership/chain validation and root concurrency suites. Reference services and BNPL are not a distributed transaction. |
| P6-08 | Medium | Issuance replay depended on mutable prerequisites and could race. Authorized unexpired replay resolves original immutable request before external new-issuance preflight and uses the original version, while existing scope/revoke restrictions still apply. | Local unit, real PostgreSQL issuance/rotation races. Shareable public tokens are plaintext in the version table; no visibility in routine read/list/history. |
| P6-09 | Medium | Public counters, proxy identity and logs did not cover all required operational cases. Current policy checks trusted client before assigning a hashed bucket to a recognized canonical token, emits Retry-After, and rejects non-enforcing production setup. | Unit/Race using miniredis, native Envoy validation and an ordinary loopback proxy request; native/shared Redis and real ingress identity/throughput are **unverified**. |
| P6-10 | Medium | Sales removed prior successful purchases according to current debt status. Option A projects durable checkout completion + activated financial contract, original amount, current balance separately, and constrained historical list/count/pagination. | SQL integration and JSON tests; no synthetic retroactive sale from debt status. Checkout-less standalone contract entry point has no supported live origination call site identified by source review. |

**Local dispositions:** P6-01/02/03/04/07/08/10 fixed in code and supported by targeted evidence. P6-05/06 implemented and supported by targeted local tests; actual Merchant/FC/hosted browser acceptance and the E2E suite gate remain separate. P6-09 fixed internally, with native Redis, verified edge topology and scale unverified. No claim of complete independent or production acceptance.

### Primary source map

- P6-01: `pkg/core/usecase/checkoutsessionuc/{types,evaluate,get,external_prepare}.go`, `pkg/adapter/restful/gin/{checkoutsessionrs,paymentlinkrs}/`.
- P6-02/03: `pkg/core/usecase/checkoutsessionuc/create_payment_link.go`, `pkg/adapter/db/postgres/checkoutsessionrp/query.go`.
- P6-04/07/08: `pkg/core/usecase/merchantpaymentlinkuc/`, `pkg/adapter/db/postgres/merchantpaymentlinkrp/`, `pkg/adapter/restful/gin/merchantpaymentlinkrs/`, canonical `000_schema.sql`.
- P6-05/06: `pkg/core/merchantadmission/payment_link.go`, `pkg/core/external/merchant/presence.go`, `pkg/adapter/db/postgres/merchantpresencerp/`, checkout/contract use cases and authenticated continuation route.
- P6-09: `merchantpaymentlinkuc/rate_limit.go`, `pkg/core/merchantpaymentlink/token.go`, typed config, Gin middleware, Envoy gateway files.
- P6-10: `pkg/adapter/db/postgres/contractrp/sales.go`, `pkg/core/usecase/merchantuc/list_sales.go`, `pkg/adapter/restful/gin/merchantrs/`.

### Targeted improvements

Historical source attribution is constrained in PostgreSQL, old links are not rebound, and issuance duration validation rejects unbounded input. Raw token/forwarded credentials are excluded from route logs. Callback addresses are frozen from the same owned session for new attempts; historical attempts preserve their saved endpoint. Phase 4's reduced scope remains intact. No production dual-read/backfill or new financial mechanism is required by this change.

## Verification ledger

| Gate | Observed result |
| --- | --- |
| Development / production build | Both passed with the matching build tags and `CGO_ENABLED=0`. Artifacts were temporary. |
| Final `make test` | 3,536 test/subtest records, 3,535 passed, 1 initially skipped because the default PDF renderer was unavailable. |
| PDF retry | Six test/subtest records passed, no failures or skips, using the disposable cached Gotenberg 8.20.1 renderer on loopback. |
| PostgreSQL-focused Race | 631 test/subtest records across nine packages, zero failures and skips. After the late historical-replay lock correction, 2 additional targeted Race tests passed for the bound callback and existing commitment replay. |
| Schema concurrency | Observed blocking using `pg_blocking_pids` in disposable PostgreSQL 18.7. Verified exact same purchase replay, independent keys/outlets, committed revocation preceding new checkout/contract source authorization, two activation modes on all three merchant fences, queued lifecycle operations, history/attribution, and separate Runtime ACL. |
| Gateway / Redis adapter | Both configurations validated under native Envoy 1.39; normal loopback HTTPS request proved injection/redaction. In-memory Redis-compatible fixture passed exact original-window TTL across clients; native/shared Redis not exercised. |
| Swagger and auth registry | Regenerated with `make swagger`; the bootstrap route, status, headers and permission coverage tests passed. New continuation routes advertise only the checkout session token as their path parameter. |
| Lint | Changed-line development + integration: 0 findings. Whole-repository development using clean caches and the unchanged config: 1,527 existing findings → 1,523 inherited, four removed, zero unmatched (both whole runs exit 1 for existing warnings). |
| Graphify | Update exited 0; unavailable SQL parser means seven SQL files contributed no graph nodes. SQL evidence comes from PostgreSQL, not the graph. |

Working tree conformance is checked against the unchanged starting HEAD, not a new commit. The PostgreSQL full and lint comparison outcomes and E2E limitations appear in the final record below.

## External dependencies and non-claims

- Real Merchant Service Presence/aggregate version/workspace permissions, Identity/CRS, Financial Core authorization/terminal result and settlement contracts, notification and lifecycle consumers.
- Authenticated hosted frontend integration and browser refresh of `/checkout/{session_token}`; never treat redirect parameters as settlement/payment truth.
- Verified edge source and private ingress, matching proxy proof, native Redis/multi-instance operations, dashboards and controlled rollout/rollback.
- Release, independent review and external acceptance have not been performed by these changes. Contract cancellation, independent Refund, and new Recovery remain deferred.
- Coordination: [all eight groups and open contracts](../coordination/README.md).

## E2E outcome and independent review gate

The optional E2E package no longer stops at inherited compile errors. The active fixtures now use the separate database-admin CLI, a disposable PostgreSQL 18.7 database, scoped roles, explicit runtime/admin configuration and synthetic terminals. The HTTP runtime started and the suite executed. Latest completed run: **48 pass, 81 fail, 0 skip** (including subtests; top level 23 pass / 72 fail; package exit 1, 95.510s). This supersedes the earlier 46/83 run; it does not replace the targeted tests.

- 59 failures reach actual offer selection and stop at `no eligible checkout financing plan`: legacy merchant fixtures lack the current combination of plan/channel eligibility, effective signed terms, and a governing managed policy aligned with the fixed test clock. Legacy direct assignment SQL alone is not the current managed runtime fixture.
- 22 failures are legacy customer-credit API expectations (including older Identity/CRS fixture assumptions). They are not quietly skipped or changed into passes.
- The real backend, disposable database, local mocks, and exact API contract are separate from production providers and hosted browser integration. No financial outcomes from a real provider were manufactured to make tests pass.
- **Do not sign off the entire final engineering gate or release this candidate on this evidence.** The E2E suite is not green; native Redis and the real Merchant/Identity/FC and frontend boundaries remain open.

### Reproduction commands

- `make swagger`; bootstrap Go tests with `go_json nomsgpack development`.
- `make test-all`; unit and integration results below are reported separately, not added together as unique tests.
- `scripts/test/testing/run-integration-tests.sh gotestsum --format testname -- -race -tags 'go_json nomsgpack development integration' -count=1 -timeout 12m -p 1` across Merchant Admission, Contract, Checkout, Merchant Payment Link use case and repository, Merchant Use Case, Payment Link and Merchant Payment Link HTTP, Redis adapter.
- `go test -tags 'go_json nomsgpack development e2e' -count=1 -json ./test/e2e` against the synthetic configured runtime and the dedicated PostgreSQL container.
- `golangci-lint run --new-from-rev=HEAD --build-tags 'go_json,nomsgpack,development,integration' ./...`; separate whole-repository development runs using a fresh cache for each tree and the same existing linter configuration.
- `git diff --check`; `graphify update .`.

The default disposable PostgreSQL run reported `io_method=worker`, `synchronous_commit=on`, `default_transaction_isolation=read committed`. A secondary repeat on a prior derived disposable image was started to distinguish checkpoint/DB-drop delays; that image overrides only `io_method=sync`. No production I/O, roles, durable write settings or transaction guarantees were changed.

### Full cross-phase PostgreSQL verification

Default `make test-all` exited **0**. Its integration half recorded **3,846** tests/subtests: **3,840 passed, 6 skipped, 0 failures** on PostgreSQL 18.7 (675.838s in the test runner). Four skips were renderer-dependent; all focused PDF cases passed when a disposable renderer was provided. Two historical workload/throughput tests were opt-in (`TestPhase3EffectiveAgreementReadLoad`, `TestPostgreSQLPhase2CreditReadLoad`) and were not treated as production capacity evidence. This integrated result, together with the 631-case targeted Race result and exact final independent tests, covers the local cross-phase regression suite. It does not override the unresolved E2E gate.

The full Integration repeat after the final historical-replay test also exited **0**: **3,847 records, 3,841 pass, 6 skips, 0 failures** (519.065s). The only database runtime override was the documented test-container `io_method=sync` (shown by `pg_settings` as command line); the Skip groups above were unchanged. Final non-E2E unit/Integration, targeted Race and build gates are green. The observed E2E and external gates remain separate.

### Bounded E2E fixture follow-up

A targeted, real HTTP CustomerCredit run passed all five recorded tests/subtests, with zero failures and skips. The approved installment endpoint was exercised with a published synthetic managed policy, loopback gRPC Customer Reference and disposable PostgreSQL. It proved a 201 grant with persistent Decision/journal, idempotent retry, and explicit 409 without a fabricated Decision for inactive customer profiles. This does not establish that the old credit concurrency suite as a whole passes. No production behavior or endpoint authorization was weakened.

### Latest combined E2E after the targeted fixture repairs

This result supersedes the earlier 48/81 run: **87 pass, 42 fail, 0 skips** including subtests (top level **53 pass, 42 fail**); exit **1**, 70.649s. The actual local application and synthetic gRPC CRS ran with isolated PostgreSQL and a controllable Financial Core fake. Process, fake, and container terminated. The approved Online upfront checkout deadline canary passed, both separately and in the combined run; the separate five-record Credit E2E canary passed. Later edits only make test cleanup errors observable; the E2E binary compiles, and scoped changed-line lint including the E2E tag passed with zero issues.

- **34:** legacy merchant-funded test setup has no eligible current financing plan.
- **4:** authoritative Financial Core success cases reach the test settlement stand-in without its required frozen Contract quote.
- **3:** concurrent credit assertions receive at least one response without a credit limit. The test log does not establish its HTTP status or cause; left unresolved, not waived as a fixture issue.
- **1:** concurrent retry after terminal checkout payment failure returns `INTERNAL_ERROR` after the two attempts overlap. It remains an open cross-phase regression check; not waived as a fixture issue.

**Decision:** Local implementation and broad non-E2E regression checks were delivered. The final engineering closure and independent-review-ready gate are withheld while E2E remains red; live/native Redis, production ingress and real external financial contracts are separate outstanding acceptance work.

### Final candidate after the confirmed checkout retry repair

The earlier concurrent `INTERNAL_ERROR` was confirmed in the normal E2E retry scenario. Binding the inherited collection obligation returned the replacement attempt row without the immutable child items. The candidate preserves the persisted item snapshot. In addition, a retry finding that the same attempt already submitted a session now reads the committed Contract outside the reservation transaction and replays only the matching, still-usable session; it does not reserve or call Financial Core again. No amount, currency, provider outcome, expiration, or authorization rule was relaxed.

The exact final E2E rerun supersedes the 87/42 result: **88 passed, 41 failed, no skips**, including subtests (54/41 top level). The original concurrent-replacement test, Online earlier-deadline test and approved CustomerCredit creation test pass; the replacement regression passed both in the focused three-case run and in the whole suite. Latest scoped Contract/Checkout unit and lint checks and both final binaries passed; a post-repair PostgreSQL Race run passed **11** focused test/subtest records, no failures or skips. The broader 3,841 Integration and 631 Race results above are separate from this targeted last correction.

The final 41 E2E failures are 34 missing eligible financing-plan fixtures in merchant-funded scenarios, 4 missing frozen quotes in the settlement stand-in, and 3 concurrent credit responses still lacking the asserted credit limit. The last three remain a verification issue pending actual response-level diagnosis. **Phase 6 is not declared closed or independently approved.**
