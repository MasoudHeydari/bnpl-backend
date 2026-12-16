# Merchant terminal and browser return destination

The default mode uses an isolated BNPL listener at `http://127.0.0.1:7080`
with fixture identity and process verification. See [suite setup](../README.md).

### Real Gateway

For an authorized local, development or other environment, use a real HTTPS
Gateway and Merchant access JWT:

```sh
./scripts/test/merchant-terminal/run_terminal_lifecycle_flow.sh issue --gateway-url https://api.bnpl.test:8443 --gateway-ca-cert deploy/gateway/local/envoy/certs/api.bnpl.test.pem
```

Supply the JWT at the concealed prompt or through the private process variable
`BNPL_MERCHANT_ACCESS_TOKEN`, without `Bearer `. The CA option is for an internal
certificate; hostname verification remains enabled. The ignored suite environment
can set `BNPL_TERMINAL_GATEWAY_URL` and `BNPL_TERMINAL_GATEWAY_CA_CERT`.
The Gateway must provide the authorized Merchant workspace. The repository's
Envoy snapshot does not include that resolver; a valid JWT alone is insufficient
there. No trusted fixture headers are sent in HTTPS mode. Partner probes use only
the Terminal ID and its API key, not the JWT. Use disposable terminals for tests.
The multi-rotation `lifecycle` scenario remains isolated-only, and Gateway writes
still require explicit confirmation.

### Isolated local test

```sh
./scripts/test/merchant-terminal/run_terminal_lifecycle_flow.sh --help
./scripts/test/merchant-terminal/run_terminal_lifecycle_flow.sh issue
./scripts/test/merchant-terminal/run_terminal_lifecycle_flow.sh lifecycle --channel online
```

Use the **external** Merchant and outlet UUIDs from the actual local profile;
they are not internal BNPL IDs. Pass `--external-merchant-id` and
`--external-outlet-id` or set the corresponding environment fields.
The CLI has no fallback UUIDs. Use the per-suite ignored `.env` for local IDs. CLI options take precedence
over process values, which take precedence over dotenv. Interactive issue
prompts for missing identifiers.
The local merchant actor must have the intended workspace and outlet scope.
The `issue` default channel is `online`; explicitly select the approved
`online` or `pos` channel for lifecycle or direct provision.
`BNPL_ROTATE_GRACE_SECONDS` defaults to 3600 (positive for the grace path).

| Action | Behavior |
|---|---|
| issue | Checks the actual active profile and workspace match, reads terminal, provisions or rotates after confirmation, validates the newly issued key with the Partner API, and then displays it once. Does not write a state or credential file. |
| get | Reads `GET /api/v1/merchant/outlets/{external_outlet_id}/terminal`. |
| provision | Creates an approved-channel terminal via POST on the same route. |
| rotate | POSTs to `/credentials/rotate`; accepts optional `--grace-seconds`. |
| retire | POSTs to `/credentials/{credential_id}/retire`; requires the retiring credential ID. |
| probe | With a real issued Partner API key, authenticates to an unused checkout UUID. Only BNPL's structured `RESOURCE_NOT_FOUND` response passes. |
| lifecycle | Reads, provisions or rotates, validates exact replay, tests retiring and active keys during grace, retires the old key, checks it is rejected and verifies that the active key still works. |

Merchant calls use the fixture actor in isolated mode or a real JWT in Gateway mode. Partner calls use
only the terminal ID and real server-issued Partner API key, never the
merchant actor. For `probe` and the return flow, use a private process
environment `BNPL_TERMINAL_API_KEY` or the concealed prompt. Do not put keys
in shell arguments or track them in environment samples.

Writes require confirmation, or `--confirm-write` with
`--non-interactive`. Rotation can invalidate a credential immediately; run
only on disposable test terminals. If a response is lost, reuse the exact
operation and body with the same `--idempotency-key`, not a fresh key. For
the lifecycle command optional `BNPL_PROVISION_IDEMPOTENCY_KEY`,
`BNPL_ROTATE_ZERO_IDEMPOTENCY_KEY` and
`BNPL_ROTATE_GRACE_IDEMPOTENCY_KEY` let you supply stable keys.
`provision` and `rotate` can optionally store a credential via
`--credential-output` at a new private destination; normal logs and state
files never include the key. `issue` deliberately displays it only after
the successful probe; run it in a private terminal without output capture.

## Browser return destination

```sh
./scripts/test/merchant-terminal/run_return_destination_flow.sh --name checkout-return --terminal-id 12345
```

Supply the browser return URL with `BNPL_RETURN_URL` or the concealed
prompt. The command only invokes
`PUT /api/v1/partner/return-destinations/{name}`. It requires the Partner
key, terminal ID, and write confirmation. Add `--enable` or `--disable`
to change the existing flag; omit both to preserve it. This command neither
visits the URL nor creates a checkout.

[Provision contract](../../../doc/integration/merchant-terminal/provision.md).
Offline verification:
`python3 -B -m unittest discover -s scripts/test/merchant-terminal -p 'test_*.py'`.
