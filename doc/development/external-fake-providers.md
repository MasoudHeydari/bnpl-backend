# Local external provider simulation

Simulation is opt-in. Use a development build, with runtime `development`
or `test`, and isolated development dependencies. A development-capable
binary alone does not grant permission to use a fake. The factories reject
fake in staging or production even if a caller bypasses the YAML loader.
Production builds do not link the configurable fake adapters.

- `grpc`: the configured external service and its existing contract.
- `noop`: integration disabled. Customer, Notification and Checkout no longer
  fabricate a resolved customer, accepted delivery, or financial reference.
- `fake`: adapter-level, test-only reference fixtures and simulated external
  state. Existing application logic still authorizes, validates, and persists
  the resulting operations. No workspace header, terminal credential, OTP,
  credit approval, or agreement is synthesized by a reference provider.

## Configure an isolated run

Keep your existing Local/Hamravesh values. Use a separate opt-in environment for
simulation. Load your normal local infrastructure settings and supply the
following overrides in the isolated process. Fixture paths supplied to the
runtime YAML are relative to that YAML's location unless absolute.
Programmatic factories require absolute paths if no YAML was loaded.

```dotenv
APP_ENVIRONMENT=development
EXTERNAL_CUSTOMER_PROVIDER=fake
EXTERNAL_CUSTOMER_FAKE_FIXTURES_FILE=../test/e2e/testdata/fake_providers/customers.yaml
EXTERNAL_MERCHANT_PROVIDER=fake
EXTERNAL_MERCHANT_FAKE_FIXTURES_FILE=../test/e2e/testdata/fake_providers/merchants.yaml
EXTERNAL_IDENTITY_ORGANIZATION_PROVIDER=fake
EXTERNAL_IDENTITY_ORGANIZATION_FAKE_FIXTURES_FILE=../pkg/adapter/config/testdata/externalfake/organizations.yaml
EXTERNAL_CREDIT_ASSESSMENT_PROVIDER=fake
EXTERNAL_CREDIT_ASSESSMENT_FAKE_FIXTURES_FILE=../test/e2e/testdata/fake_providers/credit_assessment.yaml
EXTERNAL_FINANCIAL_CORE_PROVIDER=fake
EXTERNAL_FINANCIAL_CORE_FAKE_PAYMENT_BASE_URL=http://127.0.0.1:8080/fake-payment
EXTERNAL_FINANCIAL_CORE_FAKE_CHECKOUT_OUTCOME=pending
EXTERNAL_FINANCIAL_CORE_FAKE_COLLECTION_OUTCOME=requires_customer_action
EXTERNAL_FINANCIAL_CORE_FAKE_CANCELLATION_OUTCOME=rejected
EXTERNAL_FINANCIAL_CORE_MERCHANT_SETTLEMENT_PROVIDER=fake
EXTERNAL_FINANCIAL_CORE_MERCHANT_SETTLEMENT_FAKE_OUTCOME=accepted
EXTERNAL_NOTIFICATION_PROVIDER=fake
EXTERNAL_NOTIFICATION_FAKE_OUTCOME=accepted
EXTERNAL_BOT_MESSAGING_FAKE_ENABLED=true
EXTERNAL_BOT_MESSAGING_NOOP_ENABLED=false
EXTERNAL_BOT_MESSAGING_TELEGRAM_ENABLED=false
EXTERNAL_BOT_MESSAGING_BALE_ENABLED=false
```

The cohort in `test/e2e/testdata/fake_providers` pairs one synthetic
Iranian-format mobile and CRS identity with a corresponding credit assessment
fixture and an independent synthetic merchant, outlet and legal reference.
Organization fixtures are independent. Do not copy real PII or guess a
commercial merchant's contracting Identity subject. Use the same synthetic
identifier only where actual contracts denote the same external entity.
The development SQL seeds BNPL merchant and offer data, not a CRS dataset,
and does not automatically enroll the synthetic cohort: exercise the
onboarding, approval and credit commands separately.

Use `make build-development` and the existing host entrypoint
(`--config configs/runtime.yaml`) with isolated infrastructure. Do not
reuse a broker or database reached by non-test consumers. The loopback payment
base URL is a synthetic redirect address, not a hosted payment UI.

## Scenarios and controls

- Customer fixtures explicitly bind E.164 mobile, typed CRS ID, national code,
  and active/suspended state. Set `outcome: unavailable` for a sanitized
  dependency-failure scenario. For mobile reassignment use a second startup
  snapshot. Two customer IDs can share one national code without becoming the
  same CRS account.
- Merchant fixture entries group Merchant, Outlet and legal evidence; legal
  subject, versions, event times and ownership must agree. Fixture data stops at
  the Merchant boundary. Request, approve and provision through existing BNPL
  workflows with the appropriate independently authenticated actors.
- Credit Assessment supports fresh, empty and stale signals, dependency errors
  and timeouts. Core credit policies remain responsible for decisions; the
  current assessment preview does not use this fake to grant credit.
- Financial Core keeps idempotency receipts and authoritative snapshots in
  memory; use explicit outcomes for success or failure. Default outcome does
  not mark any payment paid. The process-local test harness may transition
  checkout and collection using the adapter's outcome controls. Collection
  provider success does not imply ledger posting. The checkout return link is
  not proof of settlement. Verify using the real BNPL payment observer or
  event consumer, as applicable. The adapter does not publish to a shared
  broker automatically.
- Notification tests can take one unexpired captured message through the
  process-local adapter only. Use its actual OTP with the normal verifier.
  There is no debug endpoint, external dispatch, or OTP logging in the fake.
- Bot tests inject an inbound message through the existing Manager and can
  drain sent messages from the process-local adapter. No external Telegram or
  Bale account is used when the fake is enabled.

Stopping the process discards fake financial state, notification messages and
bot queues. Do not restart between a committed fake payment and reconciliation
unless the scenario is testing lost fake state. Restore existing provider and
bot enable settings to switch back to real services; never carry test receipts
to production.

## Repeat the acceptance tests

Use a disposable `test/e2e/.env` built from the tracked examples with the
repo's required scheduler and topic names, non-production process ports and
synthetic credentials. Do not copy a running deployment's file. The harness
starts its own PostgreSQL container; agreement rendering uses a separate
Gotenberg test container. Run the focused cases with:

```sh
GOMAXPROCS=2 go test -p 1 -tags 'go_json nomsgpack development e2e' \
  ./test/e2e -run 'TestE2E_FakeProvider' -count=1 -v
```

- Merchant: begin without a BNPL merchant row, use the Merchant lifecycle,
  obtain a signed agreement, activate participation, and provision a
  terminal through the outlet-scoped HTTP endpoint. Send
  `{"channel":"online"}` or `{"channel":"pos"}` explicitly. The terminal API
  does not add commercial pricing, funding, limits, or currency to a new merchant.
- Hosted OTP: request through the real checkout HTTP handler, read the
  generated test code once from the adapter, verify rejection of a wrong
  code, verify the real code, and reject replay.
- Checkout: use a separate DB with the official development seed to supply
  merchant commercial terms. The fixture still has to pass authority,
  agreement, channel, credit, and checkout checks. The provider redirect
  is not evidence that the first installment was paid. Use the actual
  payment-result consumer and the authoritative query for the terminal outcome.
