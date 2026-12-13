# Merchant terminal lifecycle smoke

Run only against an isolated **local HTTPS gateway** configured to validate the
signed Merchant JWT and provide the authorized Merchant Workspace. Do not use
the BNPL application port directly, Hamravesh, or a shared database: if the
outlet already has a terminal, this script rotates and retires its test keys.
The script does not add or fabricate gateway identity headers.

The Merchant token needs both `bnpl:merchantterminals:read:merchant` and
`bnpl:merchantterminals:manage:merchant`. The workspace must authorize the
selected external outlet. A fresh terminal also requires an active merchant and
approved terminal setup for the selected channel. A local gateway configured for
JWT verification but not for Merchant Workspace resolution is not sufficient.

## Run

Set the gateway origin according to your isolated setup. If its CA is not in
the OS trust store, set `BNPL_CA_CERT` to the local CA bundle. TLS verification
cannot be disabled. The gateway must resolve only to loopback; proxies and
redirects are not used.

```bash
export BNPL_API_BASE=https://api.bnpl.test
export BNPL_EXTERNAL_OUTLET_ID='<external UUID of your test outlet>'
export BNPL_TERMINAL_CHANNEL=online
read -r -s -p 'Authorized test Merchant JWT (without Bearer): ' BNPL_MERCHANT_JWT
printf '\n'
export BNPL_MERCHANT_JWT
./scripts/test/merchant-terminal/run_terminal_lifecycle_flow.sh
unset BNPL_MERCHANT_JWT
```

- `BNPL_TERMINAL_CHANNEL` is required. Only exact `online` or `pos` is accepted;
  there is no default. It is sent on a new provision, not on Rotate.
- `BNPL_ROTATE_GRACE_SECONDS` is optional (default 3600). The grace-period check
  needs long enough to finish the test.
- `BNPL_PROVISION_IDEMPOTENCY_KEY`, `BNPL_ROTATE_ZERO_IDEMPOTENCY_KEY` and
  `BNPL_ROTATE_GRACE_IDEMPOTENCY_KEY` are optional; unique keys are generated
  per run if unset.
- This script does not load `.env` and does not print the token, API keys, or HTTP
  bodies. It stores keys only in memory to check the lifecycle. To obtain a key
  for a manual Partner checkout, provision or rotate through your own trusted
  client and handle the show-once key securely; only an eligible exact replay
  within the window returns it again.

## What it verifies

1. Read the terminal for the authorized outlet at
   `GET /api/v1/merchant/outlets/{outlet_id}/terminal`.
2. Provision at that same path with an explicit body, for example
   `{"channel":"online"}`, or rotate the known terminal if one already exists.
3. Replay the exact issuance path, idempotency key and JSON. For provision
   this includes the same outlet and channel; the same credential must be
   returned.
4. Bad Partner credentials receive 401. Valid credentials reach the BNPL
   checkout lookup for an unused UUID and receive its structured not-found
   result, without creating an order.
5. Rotate with a grace period, verify both keys during the grace period,
   retire the old credential, and confirm only the new key works.

[Provision contract](../../../doc/integration/merchant-terminal/provision.md) ·
[HTTP client example](../../../doc/collections/apis.http)

Offline checks: `python3 -B -m unittest discover -s scripts/test/merchant-terminal -p 'test_*.py'`.
