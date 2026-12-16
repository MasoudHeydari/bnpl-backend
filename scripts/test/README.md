# Manual BNPL flows and test harnesses

Run the manual flows on isolated local BNPL only. Start with a fresh
`make init-dev CONFIG=<isolated-local-config>`. Development creates the
published financing catalog, not a merchant, outlet, terminal, credential,
commercial terms or eligibility. Production Seed remains empty.
[Seed inventory and UUID mapping](../../doc/development/development-seed-catalog.md).

## Run a flow

The paths below are relative to `scripts/test/`. Each directory has its own
README with API routes, permissions, notes on replay, and example arguments.
The Python entry points run directly; use `--help` to see supported operations.

| Flow | Wrapper |
| --- | --- |
| Fresh merchant onboarding and resume | `merchant-onboarding/run_merchant_onboarding_flow.sh` |
| Participation | `merchant-participation/run_participation_flow.sh` |
| Policy definition, version and assignment | `merchant-policy/run_merchant_policy_flow.sh` |
| Cooperation agreement | `merchant-agreement/run_agreement_flow.sh` |
| Signing authority | `merchant-agreement/run_signing_authority_flow.sh` |
| Financing eligibility | `merchant-financing-eligibility/run_financing_eligibility_flow.sh` |
| Purchase channel eligibility | `merchant-channel-eligibility/run_channel_eligibility_flow.sh` |
| Commercial terms | `merchant-commercial-terms/run_commercial_terms_flow.sh` |
| Local readiness and blockers | `merchant-readiness/run_readiness_flow.sh` |
| Merchant and authorized outlets | `merchant-profile/run_merchant_profile_flow.sh` |
| Terminal issuance, replay, rotation and retirement | `merchant-terminal/run_terminal_lifecycle_flow.sh` |
| Partner return destination | `merchant-terminal/run_return_destination_flow.sh` |
| Merchant Payment Link management | `merchant-payment-link/run_payment_link_flow.sh` |
| Sales and pagination | `merchant-sales/run_merchant_sales_flow.sh` |
| Commission and settlement reads | `merchant-settlement/run_merchant_settlement_flow.sh` |
| Customer eligibility, allocation and both credit products | `customer-credit/run_customer_credit_flow.sh` |
| Hosted partner checkout | `checkout-flow/run_hosted_confirm_flow.sh` |
| Customer checkout through Payment Link | `checkout-flow/run_payment_link_checkout_flow.sh` |
| Negative checkout cases | `checkout-flow/run_checkout_negative_flow.sh` |
| Local Fake payment event and status check | `checkout-flow/run_development_payment_flow.sh` |

## Local test target

1. Start a newly initialized **disposable** PostgreSQL database and the BNPL
   Development build, with its normal test dependencies. Initialize the
   disposable database in Development mode; start the HTTP runtime itself
   with `APP_ENVIRONMENT=test`, `GIN_HOST=127.0.0.1` and the desired
   `GIN_PORT` (default 7080). Disable the raw HTTP debug logger. A local
   server or database shared with other users is not a test target.
2. Copy the suite's `.env.example` to `.env` and fill in the isolated
   fixture IDs and credentials needed by that flow. Leave `BNPL_TEST_PID`
   empty by default: the client discovers the process holding the configured
   loopback port and rediscovers it after a restart. An explicit PID pins the
   target and fails if it no longer matches. Set `BNPL_TEST_ISOLATED=1` only
   after confirming that database and dependencies are the intended test copies.
3. Run the wrapper from any working directory. The default `.env` is read
   beside the entrypoint. To choose another file, use `--env-file PATH`
   (relative to the caller's working directory). CLI values take precedence
   over process environment, which takes precedence over that file, then safe
   defaults. Existing `.env` files are never overwritten; only examples
   belong in Git.

The shared HTTP client accepts only direct HTTP to IPv4 loopback; the default
is `http://127.0.0.1:7080`, overridable via `--base-url` or `BNPL_BASE_URL`.
It never uses proxies or follows redirects. Before sending, it checks that the
declared same-user Linux process is a BNPL Development build, in test mode,
and owns the exact loopback listening socket. A port forward or ordinary
development server does not satisfy this check. Linux `/proc` and Go are
required. Discovery remembers a PID only as a hint; the process and active
listener are verified again before each request. Do not copy production IDs
or credentials into fixture settings.

### Authentication and state

- Fixtures model the same authenticated context consumed by the application
  middleware in Go E2E. Set `BNPL_<ROLE>_SUBJECT_ID` and the role's tenant
  and context IDs, or common `BNPL_TEST_TENANT_ID` and
  `BNPL_TEST_CONTEXT_ID`. Maker, Checker, Validator and Signer must have
  distinct subjects. The client assigns only the existing permission for the
  chosen operation; arbitrary caller-supplied identity headers are rejected.
- Workspace routes add the configured external Merchant ID, outlet scope,
  and JSON outlet-ID list. Merchant-wide operations still require
  `ALL_OUTLETS`; `SELECTED_OUTLETS` does not get widened. Unauthorized and
  out-of-scope requests remain errors. No identity headers are sent to public,
  Hosted-token, Partner-key or Development Control endpoints.
- The BNPL suite does not fetch or send JWTs. Development Control still
  needs its own opaque credential, and Partner and Checkout still need real
  Terminal API keys or checkout/link tokens where required by their APIs.
  Keep credentials in protected environment variables, ignored configuration,
  private output files only when explicitly requested, or hidden prompts.
- Non-interactive mutations require `--confirm-write` or the explicit
  confirmation documented for the load suite. Reuse the same idempotency
  key after verifying an ambiguous write. Use an ignored `scripts/test/.local/`
  directory or a private folder outside the repo for state and evidence.
  Never reuse state across fixtures even at the same port.
- The optional Development Control HTTP 202 acknowledges the command, not a
  successful payment. Local onboarding does not establish hosted sales or
  external settlement readiness.
- [Gateway JWT/Envoy tests](gateway-subject/README.md) remain independent.
  The direct-BNPL suite does not exercise or certify Gateway authentication.

## Load and test harnesses

| Path | Purpose |
| --- | --- |
| `lib/` | Shared API client, terminal styling, bounded load, and private flow state |
| `checkout-load/` | Public Hosted reads using a newly issued local checkout token |
| `payment-link-load/` | Public resolve using a newly issued local Payment Link token |
| `credit-eligibility-import-load/` | Authenticated admin batch import, up to 1,000 rows per request |
| `policy-maker-load/` | Policy resolution throughput and EXPLAIN on an isolated dataset |
| `testing/` | PostgreSQL harness used by `make test-integration` |

To run all offline Python tests and parse every suite's `.env.example`
with the same parser used at runtime (no API needed):

```bash
make test-scripts
find scripts/test -type f -name '*.sh' -exec bash -n {} \;
```

Offline/loopback mock tests are not evidence of Gateway authentication or
a live local financial flow. Keep ops utilities in `scripts/runtime`,
`scripts/kafka`, and `scripts/verification`.
