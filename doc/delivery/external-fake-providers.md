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
