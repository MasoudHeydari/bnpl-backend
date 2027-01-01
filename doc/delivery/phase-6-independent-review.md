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

### Local final-verification follow-up (2026-12-12)

Branch: `feat/person-shared-credit-v1-20261124`; starting HEAD: `8f14b5ee`, clean index. These are local working-tree changes; no staging, commit, push or deployment. The engineering gate remains open until the exact candidate has complete run evidence.

| Area | Finding and disposition |
| --- | --- |
| FinancingPlan (34 historical E2E records) | The common merchant-funded confirm-saga fixture provided a legacy assignment but no approved Online channel, exact published plan eligibility, or effective signed terms. The fixture now binds published `pay_in_3` v1 and its managed merchant policy, and asserts three installments, no upfront payment and no cash top-up. The separate upfront fixture retains `pay_in_4_upfront`. The current disposition of all 34 records still requires a complete E2E rerun. |
| Frozen financial quote (4 historical records) | The test settlement stand-in did not persist origination freezes. ConfirmSaga U/W/X and CheckoutDeadline OnTimePaidAtAcceptedAfterLateEventDelivery share the affected harness. It now runs real settlement/commission persistence with managed synthetic policies and synthetic Financial Core. The duplicate success test checks that a later policy does not replace the pinned terms, recognition happens once, and Online waits for verification. E2E acceptance not yet established. |
| Concurrent fixed credit (3 historical records) | Each scenario returned one HTTP 201 `created` with an approved request and a limit, and seven HTTP 200 `pending` responses with the same request ID, a pending/processing status, and no fabricated limit. All pending envelopes had `CREDIT_REQUEST_RECEIVED`. The old immediate-limit assertion was stale. The revised tests check the allowed HTTP/wire pairs, ownership and scope generation, the approved persisted Decision and account, one audit effect and journal entry per logical grant, and cleared queue/lease. Production credit rules were not modified; rerun required. |
| Redis native | Redis 7.4.2 (pinned image digest `sha256:02419de7eddf55aa5bcf49efb74e88fa8d931b4d77c07eff8a6b2144472b6952`) in a disposable loopback Docker container. The targeted Go Race run passed 10 tests, including two using real Redis. Proved atomic increments across two adapters, unchanged expiry, expiry/reset, shared client and link counters across two independent use cases, and Retry-After equal to the Redis TTL. Separate Race checks for the HTTP Retry-After header and the mandatory production Redis configuration passed. This does not establish deployed ingress, production credentials/TLS/ACL, failover or load/soak capacity. See [INFRA-002](../coordination/infrastructure/README.md#infra-002). |
| E2E startup | A raw Go invocation without Make's environment failed before any test case because DB admin pool settings were absent. Supplying only admin settings moved the failure to missing runtime late-fee batch configuration. Use the root Makefile environment. Later compile attempts overlapped high host I/O pressure; an import-resolution failure during such a run is not an E2E product failure or lint baseline result. |

The local rules under `.cursor/rules/` and root `AGENTS.md` were reviewed. This follow-up only changes tests and evidence; monetary authority, branch history and external production acceptance remain unchanged. The earlier **88 pass / 41 fail** E2E result is historical and is not superseded by startup failures, target-only tests, or the Redis run.

Both application builds passed on the unchanged production sources at `8f14b5ee`: `CGO_ENABLED=0 go build -mod=readonly -tags "go_json nomsgpack development" -trimpath … ./cmd/bnpl` and the corresponding `production` build, each with exit 0. No deployment or replacement of development binaries occurred.

With the versioned environment defaults layered before the working developer env, the HTTP suite ran **129** test/subtest records: **62 pass, 67 fail, 0 skips**, exit 2 at Make level. Of those failures, **62** were the in-process saga harness inheriting body logging while its Gin logger is disabled; **2** were header tests inheriting the development OpenTelemetry provider; **3** are the stale concurrency assertions described above. This run reached real credit HTTP responses, but does not validate the financing/quote repairs because those harnesses failed during configuration loading. The E2E subprocess and in-process saga harness now pin the intended synthetic logging and trace settings. The canonical recheck uses `GOMAXPROCS=2 GOFLAGS=-p=2 E2E_COMMAND_TIMEOUT=10m make -f .env.example -f Makefile test-e2e PDF_RENDERER_PROVIDER=noop GOTESTSUM_FORMAT=testname`. No local env file was changed.

After the environment and stale concurrency assertions were corrected, all three concurrent CreditRequest scenarios and four frozen-quote scenarios passed. The two HTTP trace contract tests now check a server-owned trace plus preservation of request and correlation IDs. The merchant-funded fixture's Financial Core double subsequently shared the fixed harness clock, including an immutable recognition time on replay; previous conflicts were consistent with the wall-clock observation predating the synthetic Contract. This change left the production timestamp guard intact. The next complete E2E run reported **126 pass, 3 fail, 0 skips** out of 129. The six reconciliation cases all passed. Remaining cases on that run: reconfirmation after compensation (strict assertion retained, added saga diagnostics), Online completion without authenticated merchant verification (test now verifies the real terminal), and repayment expiry test attempting to mutate immutable `created_at` (now advances the fixture clock instead). The resulting candidate is undergoing a new complete E2E run.

The renewed PostgreSQL Race selection passed **24** records (exit 0; 49.293s), including CreditRequest owner/scope and duplicate-enrollment checks, checkout bound callback, deadline and replay guards, and Payment Link root/rotation persistence. The ordinary unit half of `make test-all` passed **3,535** records (87.191s). The integration half must be reported separately when complete.

#### Verified existing-suite candidate

- Branch `feat/person-shared-credit-v1-20261124`, HEAD `8f14b5eea363be34edf8cdb8f935a31b594e7c87`, source/test diff SHA-256 `a12dadb79e80491d12cfd1a97958fc5ac44fce1eb61b73bc956ee74c5e3ab7a8`. The diff is measured from HEAD regardless of the index. No production source changed.
- Exact-candidate existing E2E: **129 passed, 0 failed, 0 skipped**, 65.261s, exit 0. No failing historical test was skipped or excluded. The clock fix, original authenticated Online/POS merchant verification and immutable repayment timestamps are all exercised. The after-compensation reconfirmation scenario passed with its strict assertions unchanged. The terminal checkout-payment replacement and late authoritative result cases also passed.
- `make test-all`: **3,535 unit passes** and **3,848 integration passes** with zero failures. The 3,850 integration records include two opt-in workload skips: `TestPhase3EffectiveAgreementReadLoad` and `TestPostgreSQLPhase2CreditReadLoad`. Production source and unit/integration inputs are byte-identical to those tested; later edits affect only `e2e`-tagged test source and docs. No new throughput or soak claim.
- `golangci-lint run -j 2 --timeout 20m --build-tags go_json,nomsgpack,development,e2e,integration`, same archived path for both snapshots and unchanged linter settings: **1,827 → 1,827**, all matched by relative path, linter, message, source and column, no new or removed diagnostics. Whole lint still exits 1 on inherited findings. An earlier two-path comparison was invalid because shared Go cache records contained the archive path; it was discarded, not used to waive regressions.
- Existing-suite green is not full active-product coverage. Current local verification covers the existing installment/checkout, credit allocation/reconciliation and frozen-settlement flows. Full-chain monthly checkout, Payment Link with real HTTP continuation for both products and historical sales lifecycle, and organizational credit with payer/debtor attribution are separate coverage gates. Existing PostgreSQL and HTTP component tests are not replacements for those flows. Live Financial Core, Merchant, CRS, frontend, actual ingress, and managed Redis remain independent production gates.

#### Final local candidate including the added active flows

Tested branch `feat/person-shared-credit-v1-20261124`, HEAD `1618963a33d46732171e3d5e9d6a8ff7344e6635`. The normalized manifest of application, generated, test and runner inputs has SHA-256 `2fe4ccfb27baf360f5b3e4fcf5185a76f426e1cafb76626fa8457ebe63e4f6cb`. E2E and full same-path lint used that manifest. The historical 34 FinancingPlan cases share approved commercial terms, managed plan selection and the synthetic recognition-clock repair; the frozen-quote four and three concurrent-credit outcomes are covered as listed above. No failing historical case was hidden behind a skip, cancellation or weakened financial condition.

| Local gate | Final evidence |
| --- | --- |
| Full E2E | **134 pass, 0 fail, 0 skip**, 153.513s, exit 0, including the new composite tests below and late authoritative payment and concurrent replacement. |
| Credit concurrency | All three scenarios also passed independent fresh-PG runs: one durable request and one decision/audit/journal effect per logical allocation or refresh, correct final amount, no outstanding lease. The final candidate waits on the same recorded request within one bound rather than demanding immediate credit in every HTTP response. |
| Unit, Integration and Race | `make test-all`: **3,535 unit passes; 3,848 integration passes, two opt-in load skips, zero failures**. Targeted PostgreSQL Race: **24 passes**, no races or skips. The exact Gate inputs for these commands were unchanged; the later additions are E2E-tagged test files and reports. |
| Native Redis and both builds | The earlier real Redis 7.4.2 check and the independent response/config checks passed (12 targeted Race records total; synthetic loopback, not managed production). Both development and production application builds passed on identical runtime source. |
| Lint | Whole-repository equal-path baseline and final candidate: **1,827 inherited findings, zero additions and zero omissions**. Two intermediate ignored rollback results were fixed and rechecked with no suppression. Full lint retains exit 1 for inherited findings. |

New scenario evidence:

- `TestE2E_MonthlyCheckout_RecognizesOneDeferredInstallmentAndRequiresMerchantVerify`: exact published monthly plan, no upfront payment, one Tehran/Jalali next-month repayment obligation, persisted exposure, and terminal verification before Online completion.
- `TestE2E_PaymentLink_AuthenticatedContinuationCompletesAutomatically/{installments,monthly}`: real Gin public resolve and authenticated continuation/selection/confirmation, owner isolation, exact original source version through rotation, synthetic authoritative success, auto completion without a terminal, and one real Merchant Sales row at the original gross. Separate real-PG historical-sales tests use completed, paid and defaulted state; the new HTTP scenario does not itself drive default or the complete repayment lifecycle.
- `TestE2E_OrganizationalCreditCheckoutPreservesSponsorAndDebtor`: actual PostgreSQL owner/active membership/signed guarantee, exact sponsor pinned at decision and contract, organizational booked exposure with old personal balance unchanged, and customer repayment session distinct from partner payer. Unavailable Partner FC capability fails closed without an attempt or FC call; successful real Partner payment is not claimed.

**Local engineering remediation is ready for independent review.** This does not certify external Financial Core/Merchant/CRS contracts, actual browser/Gateway or managed Redis topology, rollout and production load/soak. No stage, commit, push or deployment was performed by this verification. No deferred Cancellation, Refund or Recovery capability was enabled.
