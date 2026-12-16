# Merchant terminal lifecycle smoke

Run only against an isolated **local HTTPS gateway** configured to validate the
signed Merchant JWT and provide the authorized Merchant Workspace. Do not use
the BNPL application port directly, Hamravesh, or a shared database: the
full lifecycle command rotates and retires test keys only after confirmation.
The script does not add or fabricate gateway identity headers.

The Merchant token needs both `bnpl:merchantterminals:read:merchant` and
`bnpl:merchantterminals:manage:merchant`. The workspace must authorize the
selected external outlet. A fresh terminal also requires an active merchant and
approved terminal setup for the selected channel. A local gateway configured for
JWT verification but not for Merchant Workspace resolution is not sufficient.

## Get a Development terminal key in one command

From the repository root:

```bash
./scripts/test/merchant-terminal/run_terminal_lifecycle_flow.sh issue
```

The command defaults to `https://api.bnpl.test:8443`, Merchant
`dd85dc23-6a33-588e-b44b-ffe5d8cbab54`, outlet
`00a23363-a7fc-59d6-9dac-9b5f956f32ac`, and `online`. Override the two
Merchant Service IDs with `--external-merchant-id` / `--external-outlet-id`
or `BNPL_EXTERNAL_MERCHANT_ID` / `BNPL_EXTERNAL_OUTLET_ID`. Override the
channel for a new terminal with `--channel pos` or `BNPL_TERMINAL_CHANNEL`.
Use `--base-url` or `BNPL_BASE_URL` for another local HTTPS origin.
If necessary, set `BNPL_CA_CERT` to the local public CA. Supply an authorized
`BNPL_MERCHANT_JWT` or enter it at the masked prompt.

`issue` verifies the active BNPL profile matches the configured Merchant,
then reads the terminal for the authorized outlet. After confirmation,
it provisions if the list is empty or rotates the existing terminal's key.
Rotation keeps the existing channel and uses server-default grace unless
`--grace-seconds` is set (0 invalidates the previous key immediately).
For deliberately non-interactive use, set the JWT in the environment and
pass `--non-interactive --confirm-write`.

The CLI prints Merchant ID, Outlet ID, Terminal ID and the API Key **only**
after the key reaches the authenticated Partner checkout lookup (an unused
checkout ID returns BNPL's structured `RESOURCE_NOT_FOUND`). No checkout is
created. The CLI logs neither the issuing response nor the JWT. BNPL's
Development raw HTTP logger skips Terminal routes and requests carrying a
Partner API key, even when enabled; normal access logging remains. Keep raw
logging off when running with real Merchant JWTs. This command does
not accept a state or credential file. Treat stdout as secret: don't pipe it
to a log or record the terminal session.

### Prerequisites and diagnosis

- **Gateway:** The signed JWT needs `bnpl:merchantprofile:read:merchant` and
  `bnpl:merchantterminals:{read,manage}:merchant`. The real Workspace Resolver
  must authorize this Merchant and outlet. The checked-in Local Envoy strips
  client-supplied workspace headers but does not implement that resolver.
  Valid JWT alone is not sufficient. Do not send trusted headers yourself.
- **BNPL data:** The Merchant must have an active BNPL profile and the outlet
  must be registered and active in BNPL. Existence in the upstream Merchant
  database is not registration in BNPL. A fresh provision requires approved
  BNPL purchase-channel eligibility for the requested channel, plus current
  Merchant Reference commercial admission (including supported outlet
  channel and not preparation-only). A successful empty Terminal GET does
  not prove these prerequisites; Provision is authoritative.
- **Merchant provider:** To use the actual Merchant Development data,
  configure `EXTERNAL_MERCHANT_PROVIDER=grpc`, its Development address
  and approved TLS credentials. The example uses `noop`, which cannot
  supply live admission; a fake is not proof of provider access.
- **Failed issuance:** The command does not switch from Provision to Rotate
  on a conflict. For a lost response, verify current state and replay the
  same explicit `provision` or `rotate` action, body and Idempotency-Key
  within the server's replay window; don't blindly run `issue` again.
  The generated Idempotency-Key (not the API key) is printed to stderr.
  An already-retiring key can block another rotation.

## Run the full lifecycle smoke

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
./scripts/test/merchant-terminal/run_terminal_lifecycle_flow.sh lifecycle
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
  for a manual Partner checkout, use `issue` above. Only an eligible exact
  replay within the window returns an earlier key again.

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

## Independent commands and safe lifecycle confirmation

Run `./scripts/test/merchant-terminal/run_terminal_lifecycle_flow.sh --help`.
The isolated gateway uses `BNPL_BASE_URL` (legacy `lifecycle` mode uses
`BNPL_API_BASE`), a verified gateway CA bundle when required, and
`BNPL_MERCHANT_JWT` for Merchant panel calls. Use an external outlet ID
from the Merchant Profile flow, not the internal BNPL outlet ID.

| Action | Requirements | Request |
|---|---|---|
| issue | verified local HTTPS, profile/terminal read and terminal manage permissions | GET profile and terminal, Provision/Rotate, Partner probe |
| get | read terminal permission | GET /api/v1/merchant/outlets/{external_outlet_id}/terminal |
| provision | manage terminal permission; approved `online` or `pos` | POST same route |
| rotate | manage permission; explicit confirmation; optional `--grace-seconds` | POST same route + /credentials/rotate |
| retire | manage permission; retiring `--credential-id`; explicit confirmation | POST same route + /credentials/{credential_id}/retire |
| probe | public terminal ID and secret API key | GET unused Partner checkout UUID; authenticated lookup returns 404 |
| lifecycle | full smoke flow, using legacy environment examples above | GET, provision/replay or rotate, grace probes, retire, GET |

Read/manage permissions are `bnpl:merchantterminals:read:merchant` and
`bnpl:merchantterminals:manage:merchant`; the outlet must be in the gateway's
workspace. Neither fake nor real mode invents workspace headers or bypasses
TLS. Use the **same** `--idempotency-key` for a timed-out provision or
rotation, with the same body, not a fresh key. A normal response log never
prints the key. To receive it explicitly use `--credential-output` with a
new private file outside the repository or under the ignored local directory.
Disable shell tracing; pass secrets via masked input or a private process
environment (`BNPL_TERMINAL_API_KEY`), never as CLI arguments. Ordinary state
stores only the public terminal ID.

## Return destination

```sh
./scripts/test/merchant-terminal/run_return_destination_flow.sh --name checkout-return --terminal-id 12345
```

Use `BNPL_BASE_URL` and the issued Terminal key, with
`bnpl:checkoutreturndestinations:manage:merchant`. Supply the browser return
URL with `BNPL_RETURN_URL` or masked input. The command uses only
`PUT /api/v1/partner/return-destinations/{name}` and requires confirmation
(`--confirm-write` for non-interactive use). Add `--enable` or `--disable`
only to change the existing flag; omitting both lets the server preserve it
(default enabled for a new registration). Missing inputs in non-interactive
mode fail before any request. Reuse the same symbolic name and input to
repeat an upsert. No checkout is created and the URL is not visited.
