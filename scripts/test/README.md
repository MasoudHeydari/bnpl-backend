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

### Authentication and state

- Use an authorized isolated Local Gateway with real actor JWTs. Read the
  actor variable names in each subflow README. JWTs, credentials, public
  checkout/link tokens and OTPs belong in protected environment variables,
  private files explicitly requested for one-time delivery, or hidden
  prompts, not shell arguments, JSON state, or output.
- The common client takes `--base-url` / `BNPL_BASE_URL`. It permits numeric
  loopback and the local Envoy TLS origin `https://api.bnpl.test:8443`,
  whose connection is pinned to loopback. Certificate validation is always
  on. Authenticated calls do not use proxies or follow redirects. TLS CA
  configuration is standard; no insecure flag is provided.
- For non-interactive operation, provide required arguments and set
  `--non-interactive`. Mutations require explicit `--confirm-write` (or
  per-step interactive confirmation). When supported, use a private
  `--state-file` or a supplied stable `--replay-key`. Use the same command
  for an exact retry, and inspect the API before retrying an ambiguous
  write. State is bound to one origin and is not business truth.
- Use `scripts/test/.local/` (ignored by Git) or a private directory outside
  the checkout for state, evidence and credential output. Do not reuse a
  state file across merchants or isolated databases, even at the same
  address. Independent operations can run without a state file.
- The gateway must supply authentic workspace context; ordinary JWT
  validation alone does not prove a Merchant workspace has been resolved.
  No Fake-only trusted-header bypass is provided. Development Control
  requires separately enabled, authenticated loopback access; its HTTP 202
  acknowledges the command, not a successful payment or usable credit.
- At the end of local onboarding, readiness does not authorize sales on
  a hosted environment or confirm external settlement.

## Load and test harnesses

| Path | Purpose |
| --- | --- |
| `lib/` | Shared API client, terminal styling, bounded load, and private flow state |
| `checkout-load/` | Public Hosted reads using a newly issued local checkout token |
| `payment-link-load/` | Public resolve using a newly issued local Payment Link token |
| `credit-eligibility-import-load/` | Authenticated admin batch import, up to 1,000 rows per request |
| `policy-maker-load/` | Policy resolution throughput and EXPLAIN on an isolated dataset |
| `testing/` | PostgreSQL harness used by `make test-integration` |

To run the offline suite and check scripts without an API:

```bash
export PYTHONPATH="$PWD/scripts/test" PYTHONDONTWRITEBYTECODE=1
for dir in scripts/test/*/; do
  if find "$dir" -maxdepth 1 -name 'test_*.py' -print -quit | grep -q .; then
    python3 -m unittest discover -s "$dir" || break
  fi
done
find scripts/test -type f -name '*.sh' -exec bash -n {} \;
```

Offline/loopback mock tests are not evidence of Gateway authentication or
a live local financial flow. Keep ops utilities in `scripts/runtime`,
`scripts/kafka`, and `scripts/verification`.
