# Local external provider simulation

Simulation is opt-in. Use a development build, with runtime `development`
or `test`, and isolated development dependencies. A development-capable
binary alone does not grant permission to use a fake. The factories reject
fake in staging or production even if a caller bypasses the YAML loader.
Production builds do not link the configurable fake adapters.

- Organization-owned adapters live at `pkg/adapter/external/services`.
  `grpc` calls the actual contract, `noop` fails closed when disabled, and
  `fake` is available only in the Development composition. Financial Core's
  focused ports remain separate under `services/financialcore`.
- Third-party integrations live under `pkg/adapter/external/thirdparty`.
  Bot Messaging retains its Manager, Telegram, Bale and Noop. Its former
  runtime fake is now only an isolated test double.
- Infrastructure keeps named real adapters and meaningful Noop implementations.
  Core interfaces do not depend on these runtime choices. Mockery doubles live
  in `pkg/core/mock` and are tested independently.
- No reference provider bypasses authorization or synthesizes workspace
  headers, terminal credentials, credit approvals or acceptance of agreements.

## Configure an isolated run

Keep your existing Local/Hamravesh values. Use a separate opt-in environment for
simulation. Load your normal local infrastructure settings and supply the
following overrides in the isolated process. Fixture paths supplied to the
runtime YAML are relative to that YAML's location unless absolute.
Programmatic factories require absolute paths if no YAML was loaded.
For an isolated container, explicitly mount the selected synthetic fixtures
read-only. The Production runtime image does not include `configs/fakes`.

```dotenv
APP_ENVIRONMENT=development
EXTERNAL_CUSTOMER_PROVIDER=fake
EXTERNAL_CUSTOMER_FAKE_FIXTURES_FILE=fakes/customer.yaml
EXTERNAL_MERCHANT_PROVIDER=fake
EXTERNAL_MERCHANT_FAKE_FIXTURES_FILE=fakes/merchant.yaml
EXTERNAL_IDENTITY_ORGANIZATION_PROVIDER=fake
EXTERNAL_IDENTITY_ORGANIZATION_FAKE_FIXTURES_FILE=fakes/identityorg.yaml
EXTERNAL_CREDIT_ASSESSMENT_PROVIDER=fake
EXTERNAL_CREDIT_ASSESSMENT_FAKE_FIXTURES_FILE=fakes/credit-assessment.yaml
EXTERNAL_FINANCIAL_CORE_PROVIDER=fake
EXTERNAL_FINANCIAL_CORE_FAKE_PAYMENT_BASE_URL=http://127.0.0.1:8080/fake-payment
EXTERNAL_FINANCIAL_CORE_FAKE_FIXTURES_FILE=fakes/financial-core.yaml
EXTERNAL_FINANCIAL_CORE_FAKE_CANCELLATION_OUTCOME=rejected
EXTERNAL_FINANCIAL_CORE_MERCHANT_SETTLEMENT_PROVIDER=fake
EXTERNAL_NOTIFICATION_PROVIDER=fake
EXTERNAL_NOTIFICATION_FAKE_FIXTURES_FILE=fakes/notification.yaml
EXTERNAL_BOT_MESSAGING_NOOP_ENABLED=true
EXTERNAL_BOT_MESSAGING_TELEGRAM_ENABLED=false
EXTERNAL_BOT_MESSAGING_BALE_ENABLED=false
```

The cohort in `test/e2e/testdata/fake_providers` pairs one synthetic
Iranian-format mobile and CRS identity with a corresponding credit assessment
fixture and an independent synthetic merchant, outlet and legal reference.
Organization fixtures are independent. Do not copy real PII or guess a
commercial merchant's contracting Identity subject. Use the same synthetic
identifier only where actual contracts denote the same external entity.
The Development SQL seeds only the financing catalog, not a Merchant,
Outlet, terminal, commercial approval, or CRS dataset. Exercise the
onboarding, approval and credit commands separately. See [Development seed
inventory](development-seed-catalog.md).

Use `make build-development` and the existing host entrypoint
(`--config configs/runtime.yaml`) with isolated infrastructure. Do not
reuse a broker or database reached by non-test consumers. Without the optional
control listener, the fake payment base URL is only a synthetic redirect address.

## Contract-driven replies

The existing Customer sample illustrates the supported shape. A rule matches
only the supplied fields, all of which must agree. Each RPC needs an
`otherwise` reply, overlapping rules are rejected, and gRPC errors may carry
valid protobuf details. Startup verifies field names, types and descriptors.
Read the complete examples in `configs/fakes`. A condensed rule from the
Customer configuration looks like this:

```yaml
version: 1
services:
  parstis.customer.reference.v1.CustomerReferenceService:
    methods:
      ResolveCustomerByMobile:
        rules:
          - match: {mobile_number: "+989120000003"}
            error: {code: UNAVAILABLE, message: Synthetic availability failure}
        otherwise:
          error: {code: NOT_FOUND, message: Synthetic customer not found}
      GetCustomer:
        otherwise:
          error: {code: NOT_FOUND, message: Synthetic customer not found}
```

Add each new owned RPC to its sample with an explicit fallback. The
descriptor coverage test checks source/descriptor drift, sample coverage,
and explicitly classifies Gateway Workspace and unconsumed Merchant
Participation contracts. Credit Assessment retains strict typed fixtures
because no actual gRPC contract is available. Installment repayment retains
its event path; the separate, unconsumed session port and Contract
Cancellation fail closed under the gRPC provider rather than inventing a
session or result. No placeholder protobuf was added.

## Scenarios and controls

- Customer fixtures explicitly bind E.164 mobile, typed CRS ID, national code,
  and active/suspended state. Use a matching RPC rule with
  `error.code: UNAVAILABLE` for an explicit failure. For mobile reassignment use a second startup
  snapshot. Two customer IDs can share one national code without becoming the
  same CRS account.
- Merchant fixtures are keyed by actual RPC and exact request fields. Related
  Merchant/Outlet/legal entries must agree on ownership and versions. Fixture data stops at
  the Merchant boundary. Request, approve and provision through existing BNPL
  workflows with the appropriate independently authenticated actors.
- Credit Assessment supports fresh, empty and stale signals, dependency errors
  and timeouts. Core credit policies remain responsible for decisions; the
  current assessment preview does not use this fake to grant credit.
- Financial Core keeps idempotency receipts and authoritative snapshots in
  memory. The covered RPCs choose bounded simulations or typed errors from
  `fakes/financial-core.yaml`; references never come from fixed YAML success
  payloads for stateful operations. Default checkout is pending. The process-local test harness may transition
  checkout and collection using the adapter's outcome controls. Collection
  provider success does not imply ledger posting. The checkout return link is
  not proof of settlement. Verify using the real BNPL payment observer or
  event consumer, as applicable. The adapter does not publish to a shared
  broker automatically.
- Notification tests can take one unexpired captured message through the
  process-local adapter only. Use its actual OTP with the normal verifier.
  There is no external dispatch or OTP logging in the fake. The protected
  loopback control described below can retrieve the same OTP once.
- Bot tests inject an inbound message through the Manager using an isolated
  test double. There is no runtime switch for this double.

Stopping the process discards fake financial state and captured test
notification messages. Do not restart between a committed fake payment and reconciliation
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
  `{"purchase_channel":"online"}` or `{"purchase_channel":"pos"}` explicitly. The terminal API
  does not add commercial pricing, funding, limits, or currency to a new merchant.
- Hosted OTP: request through the real checkout HTTP handler, read the
  generated test code once from the adapter, verify rejection of a wrong
  code, verify the real code, and reject replay.
- Checkout: use a separate disposable DB with the official Development
  catalog. Onboard the merchant and obtain the commercial terms approval;
  the fixture must pass authority, agreement, channel, credit, and checkout
  checks. The provider redirect
  is not evidence that the first installment was paid. Use the actual
  payment-result consumer and the authoritative query for the terminal outcome.

## Enable the local checkout simulator

The simulator is disabled by default. It requires a Development binary,
`development` or `test` runtime, both Financial Core and Notification in
Fake mode, and an isolated Kafka publisher and consumer configured with the
same payment-results topic. Never point it at a shared development,
Hamravesh, staging, or production broker. No new topic is necessary.

For a separate sandbox, copy the runtime YAML to a private location and
set the following under its existing `runtime` mapping. Do **not** change
your operational `.env`. Use absolute fixture paths in the copied YAML's
environment because relative paths are resolved beside that YAML.

```yaml
runtime:
  environment: ${APP_ENVIRONMENT}
  development_control:
    enabled: true
    listen_address: "${BNPL_DEV_CONTROL_LISTEN}"
    token: "${BNPL_DEV_CONTROL_TOKEN}"
```

Generate a fresh 32-byte URL-safe secret for the simulator process, without
printing it or adding it to a committed file. For example, in the shell
running the isolated application:

```sh
set +x
export BNPL_DEV_CONTROL_LISTEN=127.0.0.1:19081
export BNPL_DEV_CONTROL_TOKEN="$(python3 -c 'import secrets; print(secrets.token_urlsafe(32))')"
export EXTERNAL_FINANCIAL_CORE_PROVIDER=fake EXTERNAL_NOTIFICATION_PROVIDER=fake
export EXTERNAL_NOTIFICATION_FAKE_FIXTURES_FILE="$PWD/configs/fakes/notification.yaml"
export EXTERNAL_FINANCIAL_CORE_FAKE_FIXTURES_FILE="$PWD/configs/fakes/financial-core.yaml"
export MESSAGING_PROVIDER=kafka
# Set the normal KAFKA_* values to the sandbox broker and matching payment-results topic.
# Build and start the Development binary with the private runtime configuration.
make build-development
CONFIG_FILE="$SANDBOX_RUNTIME_CONFIG" ./build/bin/bnpl-development
```

The control listener is separate from the business router, Envoy, and public
Swagger. Its literal loopback address becomes the Fake payment redirect
origin. Do not reverse-proxy the control listener, attach it to a non-loopback
address, enable a wildcard CORS origin, or publish a container port from it
onto another interface. On Linux, if the app and browser are not both on the
host, use an isolated container with host networking and the same literal
loopback bind for the control listener. Check that the **business** and
metrics listeners are also explicitly configured for your isolated sandbox.
A bridge port publication cannot reach a service bound only to the
container's own loopback; do not solve that by broadening the bind address.

## Run one Partner Checkout manually

Prerequisites: approved merchant participation, a current signed agreement,
a published plan, approved channel, commercial terms, eligible customer
credit, and a terminal issued for the exact outlet and channel. Use the
existing administration workflow and verified credentials; a reference
fixture is not permission or approval.

For a new merchant without terms, a BNPL operator submits a proposal for the
exact internal merchant profile, signed agreement, published plan version,
and approved channel. A second operator in the same authenticated scope
reviews it with the separate review grant. See the [commercial terms operator
API](../integration/merchant-commercial-terms-admin.md) for the routes and
JSON. Pending or rejected proposals never grant checkout terms; do not seed
the target merchant to avoid that decision. Register a local test return
destination through the normal Partner endpoint before creating the session.

1. From a backend client or Postman, call
   `POST /api/v1/partner/checkout-sessions` with `X-Terminal-Id` and
   `X-API-Key`. Use the required request fields and matching outlet from the
   [Partner contract](../integration/partner-checkout.en.md).
   Keep the same `merchant_order_id` and explicit `idempotency_key` for retries
   with the same body. Do not give the terminal key to the browser.
2. Open the returned opaque `checkout_url` from the Merchant frontend.
   For manual API testing, read the issued public token and use the Hosted
   `GET /api/v1/checkout-sessions/{checkout_session_token}`, then
   `PUT /api/v1/checkout-sessions/{checkout_session_token}/selection` for the real credit
   selection. Use the evaluation generation returned by BNPL. Request an OTP
   with `POST /api/v1/checkout-sessions/{checkout_session_token}/otp-challenges` with
   `{"expected_evaluation_generation":N}`.
3. Obtain the actual one-time code from the control process using the
   fixture's canonical recipient and the configured
   `CHECKOUT_SESSION_OTP_TEMPLATE_ID`. Submit it normally with
   `POST /api/v1/checkout-sessions/{checkout_session_token}/confirm`, with
   `{"expected_evaluation_generation":N,"otp_code":"<received code>"}`. The control
   endpoint never verifies an OTP for you or returns the entire notification.
4. Open the exact payment redirect URL returned by Confirm. In the simulator
   page enter the development bearer secret and choose success, failure,
   cancellation, or expiry. The terminal credentials are not used in that
   page. The fake transitions only the payment session from that URL and
   publishes the existing wire event on the configured Kafka topic.
5. Poll the usual Partner Inquiry endpoint. A browser redirect and the
   simulator's HTTP 202 are not proof that BNPL applied payment. After
   confirmed `verify_pending`, the Merchant backend calls
   `POST /api/v1/partner/checkout-sessions/{checkout_session_token}/verify` with the original
   `merchant_order_id`. Fulfill only once Inquiry shows `completed`.

### Loopback control requests with curl or Postman

Use the control origin only for these requests. Postman users should store
the bearer in a local, non-shared secret variable and turn off request
logging, history exports, and cloud sync for sensitive values. The shell
example avoids putting the secret in curl's argument list. Do not run these
commands with shell tracing enabled.

```sh
SIM="http://$BNPL_DEV_CONTROL_LISTEN"
auth_header() { printf 'Authorization: Bearer %s\n' "$BNPL_DEV_CONTROL_TOKEN"; }

# Call after the normal Hosted OTP request. Pipe to a local consumer rather
# than writing the OTP to terminal logs or shell history.
otp=$(
  auth_header | curl -fsS --noproxy '*' -H @- -H 'Content-Type: application/json' \
    --data "$(jq -nc --arg recipient "$SYNTHETIC_MOBILE" \
      --arg template_id "$CHECKOUT_SESSION_OTP_TEMPLATE_ID" '{recipient:$recipient,template_id:$template_id}')" \
    "$SIM/control/otp" | jq -er .otp
)

# Submit only to the ordinary Hosted Checkout verifier. The OTP is not a curl argument.
printf '{"expected_evaluation_generation":%d,"otp_code":"%s"}' "$GENERATION" "$otp" |
  curl -fsS --noproxy '*' -H 'Content-Type: application/json' --data-binary @- \
    "$BNPL_API_BASE/api/v1/checkout-sessions/$HOSTED_TOKEN/confirm"
unset otp

# Get the fake session UUID from the path of the redirect generated by Confirm.
auth_header | curl -fsS --noproxy '*' -H @- "$SIM/control/payments/$PAYMENT_SESSION_ID"
auth_header | curl -fsS --noproxy '*' -H @- -H 'Content-Type: application/json' \
  --data '{"outcome":"success"}' "$SIM/control/payments/$PAYMENT_SESSION_ID"
unset otp
```

The accepted outcome values are `success`, `failure`, `cancel`, and
`expire`. Repeating exactly the same terminal outcome can retry publication
with the same event identity. Changing a terminal outcome is rejected.
Repeated, expired, missing, or ambiguous OTP deliveries return no code.
Do not store OTPs, terminal credentials, or the control secret in browser
storage, source control, or shared Postman environments. In-memory Fake
sessions and messages are lost if the application restarts.


### Commercial readiness in local onboarding

A new unseeded merchant needs a governed initial terms approval before
participation reports `readiness.commercial_terms_ready=true`. Do not bypass
it by inserting profile data, simulating a Financial Core success, or treating
an accepted proposal as approved. The two official, pre-provisioned Development
Seed profiles already contain commercial terms; that fixture behavior does not
relax runtime grants or database checks. Deferred installment and next-month
plans must use their own Financial Core merchant funding/recognition path rather
than an upfront customer payment or a Development Control payment attempt.
