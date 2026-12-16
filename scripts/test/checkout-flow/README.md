# Local checkout verification

Run these scripts only against the isolated BNPL test listener over direct
loopback HTTP. They do not use Envoy, a JWT, TLS, a proxy, or redirects for
their API requests. Use the shared [test suite setup](../README.md): the
development BNPL listener must run locally with `APP_ENVIRONMENT=test`, and
the client guard requires `BNPL_TEST_ISOLATED=1` and discovers that same-user
Linux process. Leave `BNPL_TEST_PID` unset unless pinning it explicitly.
Never point these scripts at a shared environment, non-test
database, or your LAN binding. The CLI does not start BNPL or detach its
existing authentication and authorization checks.

The shell launchers and Python files are independent. From the repo root run
one of these with `--help`:

| Command | Purpose |
|---|---|
| `scripts/test/checkout-flow/run_hosted_confirm_flow.sh` | Partner create, customer Hosted selection/OTP/confirm and Merchant Verify |
| `scripts/test/checkout-flow/run_payment_link_checkout_flow.sh` | Authenticated customer buys from an issued Payment Link |
| `scripts/test/checkout-flow/run_development_payment_flow.sh` | Publish one explicit outcome to the authorized local Fake Provider |
| `scripts/test/checkout-flow/run_checkout_negative_flow.sh` | Assert one expected rejection or replay invariant |

Each entry point loads this directory's optional private `.env`, which you can
prepare from [the sample](.env.example); use
`--env-file PATH` to select a different private settings file. CLI flags
override process variables, which override the selected file. The default
API origin is `http://127.0.0.1:7080`; override it with `--base-url` or
`BNPL_BASE_URL` using an authorized direct loopback listener.
Use `--non-interactive --confirm-write` only when explicitly authorizing the
mutations for that run. In a terminal, the menu prompts before writes; sensitive
inputs use hidden prompts or environment variables. `NO_COLOR`,
`FORCE_COLOR`, `BNPL_NO_COLOR`, and `BNPL_FORCE_COLOR` apply. `--state-file`
can reuse non-sensitive terminal or external outlet IDs from a matching
origin; no checkout tokens or credentials are stored in shared state.

## Hosted Partner checkout

Prerequisites: an actual issued Online/POS terminal credential with `bnpl:checkoutsessions:create:merchant` and
`bnpl:checkoutsessions:read:merchant` grants (Verify uses create), a return destination registered by
`merchant-terminal/return_destination_flow.py`, a customer with appropriate
credit, and an approved merchant plan/channel. Supply `BNPL_TERMINAL_ID`,
`BNPL_API_KEY`, `BNPL_CUSTOMER_PHONE` securely. Supply external outlet, merchant
order, stable idempotency key, amount (minor units), and destination using CLI
options or `BNPL_EXTERNAL_OUTLET_ID`, `BNPL_MERCHANT_ORDER_ID`,
`BNPL_CHECKOUT_IDEMPOTENCY_KEY`, `BNPL_AMOUNT_MINOR`, `BNPL_RETURN_DESTINATION`.
For example:

```bash
scripts/test/checkout-flow/run_hosted_confirm_flow.sh \
  --base-url http://127.0.0.1:7080 --outlet-id "$OUTLET_ID" \
  --order-id "$ORDER_ID" --idempotency-key "$REPLAY_KEY" --amount-minor 10000000 \
  --destination test-return --kind pay_in_installments --save-checkout-token --save-payment-url
```

1. `POST /api/v1/partner/checkout-sessions`. Optional advisory terminal
   preference: `PUT .../{token}/credit-kind`, independent from actual customer
   selection. `GET .../{token}` reads authoritative Merchant status.
2. Hosted `GET /api/v1/checkout-sessions/{token}`, `PUT .../selection` with
   the current generation and chosen kind (`pay_in_installments` or
   `pay_next_month`). The policy and explicit financing eligibility determine
   `pay_in_4_upfront`, `pay_in_3`, or `pay_next_month`; the CLI never supplies
   a plan ID or calls the retired Hosted Start.
3. `POST .../otp`, then `POST .../confirm` with OTP and returned generation.
   For non-interactive manual OTP use `--issue-otp-only --save-checkout-token`,
   then `--resume --otp-already-issued` with `BNPL_CHECKOUT_TOKEN` and
   `BNPL_CHECKOUT_OTP`. `--prepare-only` stops before OTP. At an unknown
   mutation outcome, rerun with the same inputs and exact order/idempotency key;
   use `--resume` to inspect the previously issued session without recreating it.
4. When an initial payment is required, an explicitly requested private
   mode-0600 file receives the provider redirect, not stdout. For real
   providers the script never opens or follows that URL. After an authorized
   local payment, continue via bounded `GET .../confirmation-status` and
   authoritative Partner status. Deferred credit does not create a fake
   Payment Attempt. Verify via `POST .../{token}/verify` only at
   `verify_pending`; a browser return or HTTP 202 is not financial success.
5. If authorized Fake Providers are enabled, use an explicit
   `--fake-control-base` (loopback), `BNPL_DEV_CONTROL_TOKEN` and the exact local
   `--fake-otp-template`. Optional `--fake-outcome success` publishes the
   provider event, then waits for BNPL. Do not reuse Fake OTP from a prior
   request. Other outcomes belong to the negative runner.

The temporary checkout token and provider redirect files, created only when
explicitly requested, are not normal state or logs. Read them privately into
the matching environment variable without echoing them, then delete the file.
Use bounded polling via `--poll-attempts` / `--poll-interval`.

## Payment Link checkout

Prerequisites: merchant-issued link, the guarded local customer actor with
`bnpl:checkoutsessions:start:self` and `bnpl:checkoutsessions:read:self`, appropriate credit, and an active eligible
outlet. Supply the shared suite's test actor values
`BNPL_CUSTOMER_SUBJECT_ID`, `BNPL_CUSTOMER_TENANT_ID`, and
`BNPL_CUSTOMER_CONTEXT_ID`; supply `BNPL_PAYMENT_LINK_TOKEN` securely. Example:

```bash
scripts/test/checkout-flow/run_payment_link_checkout_flow.sh \
  --base-url http://127.0.0.1:7080 --idempotency-key "$REPLAY_KEY" \
  --amount-minor 10000000 --kind pay_next_month --save-checkout-token
```

Public `GET /api/v1/payment/links/{link}` resolves the link. Authenticated
`POST .../{link}/checkout/sessions` sets the stable `Idempotency-Key` header.
The shared test session applies the customer actor only to authenticated
Payment Link calls. The Customer Reference provider must supply current
verified evidence for that Subject. This route does not use a mobile claim;
do not supply `BNPL_CUSTOMER_PHONE` or custom identity/permission headers.
Authenticated continuation uses `GET /api/v1/payment/links/checkout/sessions/{token}`,
`PUT .../selection` and `POST .../confirm`. Unlike Hosted, it does not use a
terminal, issue OTP, or require Merchant Verify: BNPL must report automatic
completion. `--resume` reads the buyer-bound token from `BNPL_CHECKOUT_TOKEN`.
For initial payments use the same private provider redirect and polling
rules as Hosted. Follow no remote URL from a development script.

## Development payment and negative cases

Development payment requires the exact Fake Provider URL issued for the
session (`BNPL_PAYMENT_REDIRECT`), the configured control origin,
`BNPL_DEV_CONTROL_TOKEN`, and an explicitly selected outcome. Only the matching
loopback origin plus the issued `/fake-payment/{uuid}` path is accepted. The
command publishes with `POST /control/payments/{uuid}`; optional
`--check-hosted-status` polls BNPL by `BNPL_CHECKOUT_TOKEN`. The control POST
responds with HTTP 202 but does not itself establish final financial state.
The control uses its real opaque Bearer token contract; it is not a JWT.
Partner terminal keys and Hosted checkout tokens keep their normal contracts.

```bash
scripts/test/checkout-flow/run_development_payment_flow.sh \
  --base-url http://127.0.0.1:7080 --fake-control-base http://127.0.0.1:"$CONTROL_PORT" \
  --fake-outcome success --check-hosted-status

scripts/test/checkout-flow/run_checkout_negative_flow.sh early-verify \
  --base-url http://127.0.0.1:7080
```

Negative cases require a disposable order that matches the chosen fixture.
`invalid-credential` checks one terminal credential denial;
`wrong-otp` requires a genuine outstanding code and submits one wrong variant;
`stale-generation` requires an open session already selected at generation
2 or later; `early-verify` expects conflict before financial recognition;
`cancel-order` invokes Partner Cancel; `expired-session` reads BNPL's expiry
status; `idempotent-replay` compares the exact repeated Partner Create.
`failure`, `cancel-payment`, `expire-payment` require a pending authorized
Fake payment and assert no successful checkout response. `denied-plan`,
`insufficient-credit`, and `over-merchant-cap` use their corresponding
merchant/credit and amount preconditions to check denial. The public Hosted
offer may intentionally omit the exact reason; `--expect-reason` fails unless
the code is actually observable. The test reports denial alone when the
public API does not prove the cause.

Offline tests exercise the scripts with a loopback HTTP mock only:

```bash
python3 -m unittest discover -s scripts/test/checkout-flow -v
```
