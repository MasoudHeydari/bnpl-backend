# BNPL external provider simulation

Baseline: `d2ae825e` on `feat/person-shared-credit-v1-20261124`.
Scope: isolated local development and test. This report is not deployment
acceptance, contract freeze, or verification against a live provider.

## Implementation and ownership

| Boundary | Implementation and controls |
|---|---|
| Customer Reference | Strict YAML at startup, canonical mobile and CRS UUID, active/suspended and dependency failure, multiple accounts can share one national code. Unknown mobile returns not found and never mints a customer. |
| Merchant Reference + Legal Reference | One immutable fixture validates ownership, types, commercial facts, evidence and versions. Exact merchant/outlet lookups and version-scoped pagination. Does not grant participation, eligibility, authority, acceptance or terminal. |
| Identity Organization | Typed Identity reference with legal data, status and version; unknown organization remains not found. Does not create a BNPL partner. |
| Credit Assessment | CRS and jurisdiction-keyed scenarios with clock-driven fresh, empty and stale signals; dependency failure and timeout. No credit decision. |
| Financial Core | One shared instance for checkout, collection, the legacy installment session and cancellation. Exact-key replay, conflict, unavailable/timeout/lost response and authoritative settlement snapshots. Recognized receivables, pending reservations and posted allocations are distinct; a provider success is not a ledger posting. |
| Merchant Settlement | Existing adapter extended, with versioned time via injected clock and configured outcomes. Runtime settlement checks real references from the shared fake authority; cumulative payouts and replay are fenced in process. |
| Notification and Bot | One-shot and expiring in-process notification inspection; no plaintext OTP logger or HTTP control. Bot uses the existing Manager and development-only in-memory input/output. |

At the Config/bootstrap boundary, the development build **and**
`development` or `test` runtime are required. Staging, production, invalid
runtime and Production-build direct factory calls fail closed. Existing
`grpc` deployment behavior is preserved. Noops for Customer, Checkout,
Notification and explicit Noop installment no longer fabricate successful
business operations. The pre-existing gRPC-configured installment compatibility
shim remains isolated; the active repayment flow is event/query based.
Infrastructure Noops were reviewed; no duplicate implementation was added
for PostgreSQL, Redis, Kafka, task runtime, object storage, or Gotenberg.

## Standards findings

All 18 local Cursor rules, the repository guide, checked-in deployment
examples, ports, factories, bootstrap, and comparable tests were reviewed.
Relevant fixes include binding repository transaction/connection queryers,
constructor validation for the Credit Assessment circuit breaker, removal of
plaintext OTP logging, clarification that the customer ID belongs to CRS, and
package-document fixes without changing behavior. Rules and AGENTS files
were not edited. Older rule examples allow Identity-to-Merchant conversions
that conflict with the explicitly approved external-ID ownership decision; no
code in this change uses those conversions. Existing broad lint debt is
separated from candidate findings. The development compatibility shim is not a
claim that Financial Core offers an installment RPC.

The terminal HTTP contract now requires a request-body `channel` of
`online` or `pos`, as explicitly approved. No channel is inferred from
outlet presence, and permissions and eligibility still apply. The obsolete
merchant-wide smoke flow is not evidence for the outlet-scoped endpoint.

## Local instructions and verification boundaries

See [local configuration, fixtures and operation](../development/external-fake-providers.md).
Use genuine BNPL application commands for participation, materialization,
product/channel approvals, signature authority, exact agreement acceptance,
activation and terminal provisioning. The credit and checkout tests record
the same external CRS account and the same legal person's national code;
simulated payment becomes authoritative only through the supported consumer
or status query. An in-process simulated payment redirect is not a browser
payment or a hosted bank page. Fake state is not persistent across restarts.

Published Kafka or projected Merchant evidence in isolated harnesses is not
a live service claim. The active installment authority accepts genuine
repayment attempt references; the separate legacy direct adapter only creates
a session and cannot invent the missing external claim. The current credit
assessment preview does not use a signal to grant credit. The existing
`creditbureau` stub is a pre-existing obstacle to starting a fully real
Production profile, not a reason to enable a fake there.

## Verification

Baseline: 3,726 unit tests and 4,069 PostgreSQL integration tests passed;
two optional load scenarios were skipped. Candidate verification is
recorded in the final acceptance section before local application.

### Findings from the checkout acceptance case

The working local paths deliberately use two different merchant setups.
The unseeded onboarding case proves participation, agreement, activation and
outlet terminal HTTP provisioning. It must not create pricing, funding
models or currencies. The checkout case uses the tracked, official
development seed to supply those commercial terms in a separate disposable
database; it still verifies the actual merchant channel, agreement, customer,
credit, payment and activation path.

The test exposed two adapter contract defects that were corrected: a missing
stable invoice ID in `CreateCheckoutPayment` and an unsupported nonterminal
`pending` value in the status query. A configured pending checkout now
preserves the provider's valid `requires_action` state. The terminal case
publishes the official Payment Result envelope through an isolated harness
publisher and runs the normal BNPL consumer, whose authoritative query
confirms the result. Re-delivery remains idempotent.

A pre-existing Get-only recovery limitation remains: a terminal status response
does not include the invoice/session evidence expected by checkout
application, so the standalone recovery lane may return
`payment_reference_mismatch` when the result event is missing. This also
exposed a diagnostic output field that can retain its initial failed
placeholder even when authoritative processing has a different result.
Neither the query contract nor financial guardrails were weakened to make the
positive scenario pass. Do not treat the Event + Get proof as validation of
Get-only recovery.

### Final local acceptance

- `make test-all` exited **0**: **3,850 unit** tests and **4,194 PostgreSQL
  integration** tests passed; the two opt-in load tests were not run.
- `make test-e2e` exited **0**: **137 tests** in 112.693 seconds, including
  unseeded merchant onboarding and terminal HTTP, real Hosted Checkout OTP,
  and official-seed checkout, financial activation, and duplicate delivery.
  Prometheus was enabled only on loopback in the disposable test environment.
  The preceding disabled-metrics test run passed all 137 assertions but had a
  known application-shutdown timeout; this verification does not fix that
  shutdown path.
- Development and Production builds passed, and the Production dependency
  graph excludes the fake implementations. Development Race verification
  passed for the new port adapters and exact invoice/status fixes.
- Final Financial Core and Settlement lint: **0 findings**. Focused
  configuration/bootstrap/terminal quality analysis found **42 inherited**
  issues by baseline comparison: 41 exact matches and the same Bootstrap
  context-propagation finding through the Customer path. A fresh full-tree
  lint was stopped under local resource pressure; no clean full-tree lint
  claim is made. Local actual settings, Hamravesh and live services were not used.

## Local follow-up: recovery, Partner admission, and simulator

The work starts on actual local HEAD `b68f0f40`. The requested comparison
`264524c8` is a sibling with the same parent; its tree differs only in the
Kafka topic-creation script. The branch and the user's version were preserved.

- **Get-only:** The prior recovery constructed an event without a session and
  invoice and returned an initial failed placeholder. Recovery now queries
  Financial Core once for money and status, reuses only stored references
  belonging to the exact intent, and rechecks them inside the existing lock
  boundary. Missing/conflicting evidence cannot activate a contract.
  Replays deduplicate durable effects and known legacy fingerprints are
  accepted only if the reconstructed exact old fingerprint matches.
- **Early Kafka event:** An isolated Kafka 4.3.1 / PostgreSQL 18.7 E2E proved
  that an early event is retried and not acknowledged or quarantined, that
  a fresh consumer in the same group receives it after same-key persistence,
  and that duplicates do not reapply payment. Existing retry/ack logic remains.
- **Control listener:** Development-only, explicit opt-in, literal loopback,
  with a strong bearer token for session-bound operations. It retrieves the
  actual OTP once and publishes a configuration-selected official payment
  result from the corresponding Fake Financial Core instance. Component Race
  acceptance used the real Fake and verified its official event through an
  instrumented publisher; the separate Kafka proof does not claim the HTTP
  listener was driven against a real broker.
- **Graceful shutdown:** Disabled surfaces no longer have an unwritten channel
  for shutdown to await. The HTTP, metrics, and optional simulator listeners
  drain before workers and resources are released. Actual loopback HTTP
  regression tests passed with Metrics both enabled and disabled.
- **Terminal and Partner:** New issuance requires the exact approval and
  authoritative outlet support for the requested channel, and tests proved
  transactional rejection if approval is revoked concurrently. Exact replay
  remains unchanged. The smoke script uses a real gateway bearer token,
  explicit outlet and channel, no synthesized identity, no printed secret.
  Six offline script tests passed; the script was not pointed at a live gateway.

### Acceptance boundary for a new Partner merchant

The genuine unseeded Partner Checkout E2E proved merchant materialization,
legal agreement, independent Identity Organization reference access, real
authorized online terminal, rejected unapproved POS, 401 with an incorrect
key, and exact Partner session replay with only one persisted session.
It deliberately asserts the existing fail-closed `CURRENCY_NOT_SUPPORTED`
result at credit selection and that no contract/payment is created. Current
activation never grants currencies, funding models or commercial limits, and
the administered policy registry does not write those terms to the specific
merchant. A separately authorized BNPL commercial-terms maker/checker path is
required before a positive full Partner payment can be proven for this fresh
merchant. Do not equate seeded Payment Link or Get-only evidence with that
criterion.

### Approved commercial-terms workflow and positive Partner E2E

The operator approved a separate initial-terms workflow after the earlier
fail-closed test. That earlier result remains a regression case for a
merchant that has **not** received terms; it is not the final result for a
properly approved merchant.

A maker-proposal and an independent checker decision have distinct
permissions, an immutable command receipt and decision evidence, and one
authenticated tenant/context. An operator with both grants still cannot
approve their own proposal. The checker revalidates the active merchant,
governing signed agreement, exact published and approved financing version,
approved channel, current Merchant Reference floor, and applicable checkout,
commission and settlement policy limits in the transaction. Existing
agreements, participation and channel approvals are not modified; the
specified initial terms are written once. The database refuses mismatched
evidence, same-actor approval, concurrent duplicate issuance and subsequent
replacement even for the restricted runtime role. The project has not released and no existing database data needs preservation.
The optional pre-release upgrade and its dedicated test were removed at the
owner’s request. Fresh databases receive all checks and privileges from the
canonical baseline.

The independent positive Partner E2E
`TestE2E_FakeProviderPartnerCheckoutFromUnseededMerchantToVerifiedPurchase`
passed in 41.92 seconds (package exit 0 with Metrics disabled). It creates
the target merchant through its real workflow without seeding that merchant,
checks proposal and review replay, objections to self-review and bad
credentials, genuine online-terminal Partner Create, Hosted OTP rejection
and verification, and the Financial Core Fake's official event through the
configured consumer on isolated Kafka. The first installment, credit
exposure and contract activation are durable and single-effect. Duplicate
payment and Partner Verify return/replay without a second financial or
completion event. PostgreSQL, Gotenberg and Kafka were disposable.

See the [BNPL operator API](../integration/merchant-commercial-terms-admin.md).

### Working-tree change manifest

Changes are on `feat/person-shared-credit-v1-20261124`, based on
`b68f0f40f481cfe2b03a22b8642eb69ddc50ebd1`. No stage, commit, push or deploy.

- `cmd/bnpl/bootstrap/development_simulator_development.go` (added)
- `cmd/bnpl/bootstrap/development_simulator_production.go` (added)
- `cmd/bnpl/bootstrap/development_simulator_test.go` (added)
- `cmd/bnpl/bootstrap/lifecycle_test.go` (modified)
- `cmd/bnpl/bootstrap/permission_contract_test.go` (modified)
- `cmd/bnpl/bootstrap/repo.go` (modified)
- `cmd/bnpl/bootstrap/route.go` (modified)
- `cmd/bnpl/bootstrap/run.go` (modified)
- `cmd/bnpl/bootstrap/run_shutdown_test.go` (added)
- `cmd/bnpl/bootstrap/shutdown.go` (modified)
- `cmd/bnpl/bootstrap/shutdown_test.go` (modified)
- `cmd/bnpl/bootstrap/usecase.go` (modified)
- `doc/architecture/policy-maker.md` (modified)
- `doc/delivery/external-fake-providers.fa.md` (modified)
- `doc/delivery/external-fake-providers.md` (modified)
- `doc/development/external-fake-providers.md` (modified)
- `doc/integration/merchant-commercial-terms-admin.md` (added)
- `gen/swagger/docs.go` (modified)
- `gen/swagger/swagger.json` (modified)
- `gen/swagger/swagger.yaml` (modified)
- `pkg/adapter/config/development_control.go` (added)
- `pkg/adapter/config/development_control_test.go` (added)
- `pkg/adapter/config/external_fake.go` (modified)
- `pkg/adapter/config/load.go` (modified)
- `pkg/adapter/config/merchant_terminal.go` (modified)
- `pkg/adapter/config/runtime.go` (modified)
- `pkg/adapter/config/validate.go` (modified)
- `pkg/adapter/db/postgres/invariants/merchant_commercial_terms_integration_test.go` (added)
- `pkg/adapter/db/postgres/invariants/privilege_integration_test.go` (modified)
- `pkg/adapter/db/postgres/invariants/privilege_registry.go` (modified)
- `pkg/adapter/db/postgres/invariants/registry.go` (modified)
- `pkg/adapter/db/postgres/invariants/registry_test.go` (modified)
- `pkg/adapter/db/postgres/merchantprofilerp/commercial_terms.go` (added)
- `pkg/adapter/db/postgres/merchantreferenceversionrp/repo.go` (modified)
- `pkg/adapter/db/postgres/migrationsrp/000_schema.sql` (modified)
- `pkg/adapter/db/postgres/migrationsrp/settler.go` (modified)
- `pkg/adapter/external/financialcorefake/checkout.go` (modified)
- `pkg/adapter/external/financialcorefake/client.go` (modified)
- `pkg/adapter/external/financialcorefake/payment_result.go` (added)
- `pkg/adapter/external/financialcorefake/simulation.go` (added)
- `pkg/adapter/external/financialcorefake/test_event.go` (deleted)
- `pkg/adapter/external/notification/fake/client.go` (modified)
- `pkg/adapter/restful/devcontrol/devcontrol.go` (added)
- `pkg/adapter/restful/devcontrol/handler.go` (added)
- `pkg/adapter/restful/devcontrol/handler_test.go` (added)
- `pkg/adapter/restful/devcontrol/payment.html` (added)
- `pkg/adapter/restful/devcontrol/payment.js` (added)
- `pkg/adapter/restful/gin/merchantcommercialtermsrs/merchantcommercialtermsrs.go` (added)
- `pkg/adapter/restful/gin/merchantcommercialtermsrs/resource.go` (added)
- `pkg/adapter/restful/gin/merchantcommercialtermsrs/resource_test.go` (added)
- `pkg/adapter/restful/gin/merchantcommercialtermsrs/serdser.go` (added)
- `pkg/adapter/restful/gin/routes/options.go` (modified)
- `pkg/adapter/restful/gin/routes/register.go` (modified)
- `pkg/adapter/restful/gin/serdser/success_response.go` (modified)
- `pkg/adapter/restful/i18n/builtin/messages/en-US.yaml` (modified)
- `pkg/adapter/restful/i18n/builtin/messages/fa-IR.yaml` (modified)
- `pkg/core/external/merchant/admission.go` (modified)
- `pkg/core/external/merchant/admission_test.go` (modified)
- `pkg/core/model/merchant_commercial_terms.go` (added)
- `pkg/core/permission/catalog_admin_panel.go` (modified)
- `pkg/core/permission/catalog_test.go` (modified)
- `pkg/core/repo/merchant_profilerp.go` (modified)
- `pkg/core/usecase/financialcorepaymentresultuc/checkout.go` (modified)
- `pkg/core/usecase/financialcorepaymentresultuc/checkout_authority.go` (modified)
- `pkg/core/usecase/financialcorepaymentresultuc/checkout_authority_test.go` (modified)
- `pkg/core/usecase/financialcorepaymentresultuc/checkout_identity.go` (added)
- `pkg/core/usecase/financialcorepaymentresultuc/checkout_identity_test.go` (added)
- `pkg/core/usecase/financialcorepaymentresultuc/event_fingerprint.go` (modified)
- `pkg/core/usecase/financialcorepaymentresultuc/installment_authority.go` (modified)
- `pkg/core/usecase/financialcorepaymentresultuc/process.go` (modified)
- `pkg/core/usecase/financialcorepaymentresultuc/process_result.go` (modified)
- `pkg/core/usecase/financialcorepaymentresultuc/recover_payment_status.go` (modified)
- `pkg/core/usecase/financialcorepaymentresultuc/recover_payment_status_test.go` (added)
- `pkg/core/usecase/financialcorepaymentresultuc/recovery_inbox_integration_test.go` (added)
- `pkg/core/usecase/merchantcommercialtermsuc/commands.go` (added)
- `pkg/core/usecase/merchantcommercialtermsuc/governance_test.go` (added)
- `pkg/core/usecase/merchantcommercialtermsuc/merchantcommercialtermsuc.go` (added)
- `pkg/core/usecase/merchantcommercialtermsuc/qualification.go` (added)
- `pkg/core/usecase/merchantcommercialtermsuc/usecase.go` (added)
- `pkg/core/usecase/merchanteligibilityuc/financing_version_integration_test.go` (modified)
- `pkg/core/usecase/merchantterminaluc/fakes_test.go` (modified)
- `pkg/core/usecase/merchantterminaluc/provision.go` (modified)
- `pkg/core/usecase/merchantterminaluc/provision_admission_test.go` (modified)
- `pkg/core/usecase/merchantterminaluc/provision_channel_integration_test.go` (added)
- `pkg/core/usecase/merchantterminaluc/provision_channel_test.go` (added)
- `pkg/core/usecase/merchantterminaluc/provision_test.go` (modified)
- `pkg/core/usecase/merchantterminaluc/retire_test.go` (modified)
- `pkg/core/usecase/merchantterminaluc/usecase.go` (modified)
- `scripts/test/lib/api_client.py` (modified)
- `scripts/test/merchant-terminal/README.md` (modified)
- `scripts/test/merchant-terminal/run_terminal_lifecycle_flow.sh` (modified)
- `scripts/test/merchant-terminal/terminal_lifecycle_flow.py` (modified)
- `scripts/test/merchant-terminal/test_terminal_lifecycle_flow.py` (added)
- `test/e2e/early_payment_event_kafka_test.go` (added)
- `test/e2e/early_payment_event_test.go` (added)
- `test/e2e/fake_provider_checkout_recovery_test.go` (added)
- `test/e2e/fake_provider_checkout_test.go` (modified)
- `test/e2e/fake_provider_onboarding_test.go` (modified)
- `test/e2e/fake_provider_partner_checkout_success_test.go` (added)
- `test/e2e/fake_provider_partner_checkout_test.go` (added)
- `test/e2e/process_test.go` (modified)
- `test/e2e/testdata/fake_providers/organizations.yaml` (added)

### Final verification evidence

- Aggregate development suite: 3,946 unit tests passed. The PostgreSQL
  integration run reported 4,295 passes, with two opt-in load tests skipped.
  That run still included the subsequently retired one-test optional upgrade.
  After the removal, the fresh-schema PostgreSQL invariants suite passed
  113 tests; its one opt-in load test remained skipped.
- All 141 E2E tests passed with Metrics disabled; development and production
  builds also passed. The earlier running setup and candidate did not use an
  operational database, local configuration or live service provider.
- The four directed production build guards passed. The broader production-tag
  probe also selected an existing unrelated rate-limit config test; the exact
  same case and error were reproduced at the pristine branch base. The
  production dependency graph contains neither the fake adapters nor devcontrol.
- Full Lint versus the unchanged branch base identified four new diagnostics
  (wrapped EOF comparison, line length, two embedded selectors) and four
  resolved baseline diagnostics. After the corrections, all three affected
  packages passed unit tests and focused Lint showed no new diagnostic
  relative to baseline (86 inherited findings in those packages, unchanged).
  Repository-wide Lint is not zero; no checks were disabled.
- This is local acceptance of the scenario with external providers simulated.
  Live integrations, actual payment networks and production deployment are
  out of scope. The browser simulator-to-real-broker route itself was not
  independently verified; Partner E2E used the authorized test harness
  and a real disposable Kafka broker.
- After the Lint fixes on the final working tree, the real unseeded Partner
  Checkout E2E passed again (39.97 s; package exit 0).

## Commercial terms and participation readiness (2026-12-14)

The initial terms workflow no longer requires a payment at purchase. Proposal
and approval require an enabled credit kind, the exact current published plan
version, an executable signed schedule, the approved channel and financing
eligibility, and the effective checkout, commission and settlement policies.
Commercial tenure is measured using the latest due offset, not the number of
installments. The configured purchase evaluator applies the identical tenure
measure; historical compiled-policy behavior, payment calculation and due dates
are unchanged. Replacing the governing contract or changing the active plan
version or governing policy requires requalification. Approval writes the terms
once at merchant-profile level and grants no additional product or channel.

`GET /api/v1/merchant/participation/status` now returns
`readiness.commercial_terms_ready` and, when needed,
`MERCHANT_COMMERCIAL_TERMS_REQUIRED`. The GET remains read-only and does not
confirm settlement or confer purchase authorization. Pending/rejected decisions
do not supply ready terms. Official pre-provisioned Development Seed profiles
retain their stored terms; production write guards and permissions are unchanged.

Provisioning, HTTP merchant onboarding, purchase recognition for deferred plans,
and the Development Control HTTP/Kafka path are separate acceptance gates.
Deferred recognition uses the Financial Core port for merchant funding and must
not create a simulated customer payment or checkout payment attempt. The
Development Control fake is test-only and its HTTP response is not proof of
Financial Core result processing. Router-level HTTP evidence does not establish
positive workspace resolution through a deployed Envoy gateway.

### Local verification, 14 December 2026

- The three product paths have separate checks: `pay_in_4_upfront` completed the
  preserved unseeded Partner Checkout; `pay_in_3` and `pay_next_month` passed
  both initial commercial provisioning and their separate purchase tests. The
  three-installment path stayed processing on Financial Core timeout; recovery
  booked exposure once and kept all three scheduled installments unpaid until
  actual collection. The monthly due date stayed the first of the next Jalali
  month, with no initial payment attempt.
- The PostgreSQL commercial matrix rejected reviews after policy, agreement or
  plan-version changes and after revocation. Competing checker requests yielded
  one approval and one conflict, with stable replay of the successful command.
- The new HTTP onboarding test and original Partner success test passed together
  using isolated PostgreSQL, Gotenberg and Kafka. The standalone Development
  Control test passed the four outcomes (success, failure, cancellation, expiry)
  using real loopback HTTP and actual Kafka consumer/publisher boundaries. HTTP
  202 could not activate a contract without the valid consumed result. A replay
  did not double-book exposure. The standalone test assembled the real listener
  handler without exercising the complete server process supervisor.
- Unit: 3,948 passed. Development and Production builds passed. Production
  dependency listing contained no BNPL fake or DevControl package. Swagger
  regeneration and its schema check passed.
- Earlier full runs hit database-reset contention and fixture timeouts. The
  isolated sequential rerun finished cleanly: all 151 E2E and all 3,948 unit
  actions passed; PostgreSQL recorded 4,298 actions with no failures and two
  opt-in workload skips. Changed-source lint reported zero issues.
  Positive resolution through a deployed Envoy Workspace Resolver and live
  services are outside this local verification.
- Follow-up: the affected core race run passed (626 test actions), as did the
  commercial review matrix with the race detector (3 test actions including
  the parent). Broad Production-tagged validation originally failed on six
  assertions that assumed Development-only allowances. The tests now assert
  both the Development behavior and the strict Production rejection where
  applicable. No runtime guard changed. Both profile runs now pass: 562
  Development actions and 534 Production actions; Production retained its
  11 existing build-specific skips. The same six test expectation failures
  reproduced on archived HEAD `6a780f71` with the Production tag.
- Both opt-in PostgreSQL workload tests then passed when explicitly enabled.
  The credit-read test seeded one million members and completed 20,000
  sampled requests across both phases with zero errors. This measures the
  local repository read path, not deployed application capacity.

## Dual credit checkout and merchant readiness verification

This pass started on local HEAD `ea8fab63` and kept the existing branch,
working tree and index. It does not change the Merchant/Financial Core boundary.

The status regression reproduced a false positive: an otherwise ready
merchant with a one-month commercial limit and only an approved
`pay_in_4_upfront` plan was reported as locally ready even though the last
payment was due three calendar months after purchase. The same plan correctly
fits a three-month limit; four installments do not mean four months.

The projection now requires an approved, executable current plan whose
repayment tenure is within the existing merchant limit. One qualifying plan
is enough. If the only otherwise qualifying plans exceed the limit, the
projection returns `FINANCING_TENURE_EXCEEDS_COMMERCIAL_TERMS`, without
revoking or amending the recorded eligibility. Missing commercial terms and
unknown settlement readiness remain separate. This is a read-only
repeatable-read projection, not a checkout guarantee. A PostgreSQL/Race test
repeated the actual HTTP GET and verified that stored merchant, participation
and eligibility records and the number of decisions did not change.

The integrated checkout exposed a separate runtime bug: selecting a
configured credit kind without a currently eligible plan returned HTTP 500.
The hosted evaluator now turns only the typed no-eligible-plan result into
a denial of that selection. It leaves the session open for another product
and does not record a Decision, Contract, or payment when no policy could be
bound. Storage and technical failures still propagate. The unit regression
failed before the fix and the checkout package passed with the race detector
after it.

The targeted HTTP scenario passed for one new, previously unseeded merchant
and one customer with independently provisioned credit accounts. The
three contracts changed exposure only on their own accounts:

| After purchase | Installments exposure (IRR) | Next-month exposure (IRR) |
| --- | ---: | ---: |
| `pay_in_4_upfront` | 7,500,000 | 0 |
| `pay_in_3` | 17,500,000 | 0 |
| `pay_next_month` | 17,500,000 | 10,000,000 |

The scenario checked exact schedules and one exposure ledger entry per
contract. It exercised the authorized development Financial Core simulator
and actual isolated Kafka for the up-front payment; the deferred contracts
used the issued Financial Core entitlement with no first-payment attempt.
An over-cap purchase and a monthly purchase over its own available credit
were denied. The still-approved monthly product worked after the installment
approval was revoked. Concurrent confirmation retries did not add a second
financial effect; an overlapping new order was rejected by the existing
one-active-checkout-per-credit-owner guard.

### Final local verification

- `make test-all` passed: 3,955 unit and 4,303 PostgreSQL integration tests.
  The two opt-in load tests skipped by that command both passed separately.
- The first full E2E run had two PDF rendering failures, and the initial
  30,000 RPM credit read workload had 232 transaction timeouts. A sequential
  rerun passed all 152 E2E cases, including Get-only Payment Recovery,
  Development Controls via Kafka, and the new-merchant Partner Checkout.
  The three-plan case also passed with the race detector.
- The credit read rerun used one million members and completed 5,000 and
  15,000 reads in the two phases, with zero errors and p99 of 16.10 ms and
  21.18 ms. The 30,000 RPM target phase achieved about 29,993 RPM.
  These are local read workloads, not hosted capacity measurements.
- Development and Production builds passed. The Production dependency graph
  excluded development controls and fake adapters. Repository lint still
  reports 1,499 Development and 63 E2E-tagged findings, identical to the
  starting baseline, with no new findings.
- The separate development seed preserves both external Merchant Service
  identifiers, uses distinct internal IDs and leaves the merchant and outlet
  pending review. The seed was verified on disposable PostgreSQL and was not
  used by the new-merchant E2E. No stage, commit, push, or deployment was
  performed by this verification.
