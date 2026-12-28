# BNPL Envoy configuration

BNPL renders Hamravesh and Local from one canonical behavior manifest. Local uses a narrow deployment overlay for listener addresses, TLS paths, private upstream endpoints, browser origins and short-link authority. It does not import environment secrets or synthesize workspace authorization.

The external platform-infra renderer remains authoritative for platform-owned snapshots. This repository owns only the Hamravesh artifact it generates here; changing which repository supplies shared environments requires Gateway/Infrastructure coordination.

## Sources and order

- config/common contains bootstrap/admin, shared listener and filter settings, CORS policy, JWT provider settings, secure logging, shared Lua, gateway health/fallback and local replies.
- config/services contains the existing BNPL, Merchant, Identity, Financial Core, Customer, Location and Dvers routes, authentication exceptions and clusters applicable to each owner. Identity owns the separate loopback-only OIDC listener, which must not gain an access logger. It serves two exact authorities, one for the existing pilot and one for the Hamravesh development issuer. Dvers owns its routes in config/services/dvers and deliberately reuses identity_service, as specified by the development configuration; it adds no workload or cluster. The pilot retains its dedicated cluster. The HTTPS listener also serves the Dvers allowlist on its exact authority, with URL and body capture disabled there.
- config/environments/local.yaml and config/environments/hamravesh.yaml select the same config/common/gateway.yaml manifest using the same profile schema. Only environment-specific settings belong in profiles. Listeners, virtual hosts, routes, JWT rules and filters follow the common manifest order without alphabetical sorting. Ordered header operations inside fragments are retained.
- tools/render uses the existing Go module and YAML nodes. Mapping fragments may contribute only disjoint keys; route, filter and cluster fragments are concatenated in order. Embedded Lua is assembled into a single string in the generated file, with no external Lua files at runtime.

Use block style for nonempty YAML mappings in source fragments. The renderer also expands inline objects and lists of objects; scalar-only lists and `{}` may stay compact.

To change a route or JWT rule, edit its owner's fragment and keep specific matches, public exceptions and denials before applicable broad matches. If it must be noncontiguous, add another ordered fragment. Change upstream addresses only in the owning cluster fragment. Access logging lives in `config/common/logging/`: JSON fields in `access-log.yaml`, and path and response metadata in the Lua fragments alongside it. The shared public listener emits one detailed JSON record even when sanitized path metadata is unavailable (the path is then null). Never put deployment credentials into source files.

## BNPL API route coverage

The shared BNPL route manifest forwards every documented BNPL operation on the
platform API host with its original method and application path. The renderer
regression reads `gen/swagger/swagger.json` and checks ordered route and JWT
matching for both environments; Swagger UI uses `/bnpl/swagger/*` →
`/swagger/*`. Explicit protected administrative and business routes are not a
blanket `/api/v1/admin` or `/api/v1/business` catch-all. The existing JWT filter
and BNPL's own per-endpoint permission checks both remain required. OPTIONS
preflight uses the existing CORS policy; mutations are not retried by Envoy.
The two Point onboarding admin operations (`bind`, `eligibility`) are Dev-only
BNPL registrations; both gateway profiles here are development environments.
Do not use these manifests as a production publication inventory.

Repayment short links use `GET /s/<CODE>` on the configured short-link host:
`dpay.ir:8443` locally and `dev.dlend.ir` on Hamravesh Dev (optional `:443`).
The application requires the same authority and path. The old root-level
`/<CODE>` and hosted `s.dev.dlend.ir` alias no longer represent the BNPL
short-link contract; they return no upstream match (the old hosted authority
is explicitly denied rather than falling through to platform APIs). The
short-link virtual host exposes no other BNPL API and the platform API host
does not forward short links. Only the site edge's `/s/*` forwarding should
reach this hosted virtual host; other frontend paths stay with the frontend.

The synthetic gateway regression runs actual Envoy for both profiles using
loopback stubs and fixture JWT keys, verifying protected representative routes,
CORS, preserved paths, forwarded trusted identity, and public short-link
host/path restrictions. No external service or financial operation is involved.

## Commands

| Command | Effect |
| --- | --- |
| make -C deploy/gateway render | Render both environments. |
| make -C deploy/gateway/<environment> render | Render that environment’s effective .env settings to ignored envoy/.envoy-effective.yaml. |
| make -C deploy/gateway/<environment> validate-config | Validate that environment’s effective configuration in isolation. |
| make -C deploy/gateway render-local | Render Local with the deployment overlay. |
| make -C deploy/gateway check | Fail without writing if either checked-in artifact has drifted. |
| make -C deploy/gateway test | Run renderer tests. |
| make -C deploy/gateway test-subject-jwt | Run [the synthetic Payment Link JWT regression](../../scripts/test/gateway-subject/README.md) through Local and Hamravesh Envoy. |
| make -C deploy/gateway validate | Check drift, then run isolated Envoy 1.40.2 validation with disposable TLS and test-only substitution. |
| make -C deploy/gateway validate-local | Validate the Local template in the same no-network fixture. |
| make -C deploy/gateway validate CONFIG=/absolute/path/to/old/envoy.yaml | Validate the prior Hamravesh template as well, using the same isolation. |
| make -C deploy/gateway/hamravesh image | Render first, then build using the original image, certificate requirements and tags. |
| make -C deploy/gateway/hamravesh image-alloy | Build the optional [Hamravesh Dev Envoy + Edge Alloy image](hamravesh/envoy/README.md). |
| make -C deploy/gateway/hamravesh push-alloy-to-hamravesh | Push the separately built Dev tag; no rebuild or deploy. |

Both environments put Compose at <environment>/compose.yaml and the Dockerfile, entrypoint, TLS directory and generated envoy.yaml under <environment>/envoy/. Local Compose is included by docker-compose.local.yml with its existing image environment and certificate directory; Hamravesh alone has the optional Dev Alloy and registry publishing targets. Both Envoy YAML files are generated. Do not edit either manually. An explicit docker build consumes the checked-in generated artifact; run check or use the Make target. Push targets do not render, build or deploy. The runtime image does not include Go or rendering dependencies. Local Compose uses the generated Local template in its image and substitutes only deployment proof and JWT values supplied at runtime.

## Changing addresses and ports

Edit only the file for the environment:

- **Local:** `deploy/gateway/local/.env` ([annotated example](local/.env.example)).
  When DHCP changes this computer's LAN IP, update `COMPOSE_PUBLISH_HOST`.
  It controls the public Envoy listener and stack port publishing; BNPL also
  follows it unless `GATEWAY_BNPL_HOST` is set. The loopback HTTPS listener
  remains available on the configured `GATEWAY_PUBLIC_PORT`. On an alternate
  network, use `127.0.0.1` for local-only access instead of publishing to that LAN. Update
  `GATEWAY_MERCHANT_HOST/PORT`, `GATEWAY_FINANCIAL_CORE_HOST/PORT`, and the other
  named pairs independently when those teams change their listener. Identity
  changes also update JWKS unless a separate `GATEWAY_JWKS_HOST/PORT` is given.
- **Hamravesh Dev:** `deploy/gateway/hamravesh/.env`
  ([annotated example](hamravesh/.env.example)). Use internal service names.
  The external TLS port and platform routing remain deployment-managed.

Use plain `KEY=value` lines and comments on separate lines. The first
`make render` or `make image` creates a missing .env from its example, without
overwriting an existing one. Do not store proofs, passwords, or JWT secrets
in these endpoint files; use the existing Local deployment env or Darkoob
Secrets for those. The project-wide `make -C deploy/gateway render` still renders
the tracked defaults for both environments; personal IP changes do not alter
tracked YAML. If your shell already exports `COMPOSE_PUBLISH_HOST`, unset it
before using these commands so Docker Compose does not override the file.

From the repository root, for Local:

```bash
make -C deploy/gateway/local render validate-config  # optional preview and validation
make -C deploy/gateway/local image                  # applies .env to the image
make down
make up
```

If only a provider address/port changed, no full restart is needed: after
building the image use `make -C deploy local-recreate SERVICE=envoy`.
If the browser uses the old LAN IP, also update its local DNS/hosts mapping
for `api.bnpl.test`. Reissue the certificate only if clients connect by IP
and the certificate lacks the new IP in its SAN. Keep HTTPS verification on.

For Hamravesh Dev:

```bash
make -C deploy/gateway/hamravesh render validate-config
make -C deploy/gateway/hamravesh image-alloy
```

Use `image` instead for the plain image. These commands do not push or deploy;
publish/redeploy the chosen tag separately through the existing process.

To compare a refactor, capture the original from the intended Git revision and resolve its file hash. Parse both complete YAML documents, recursively require identical keys and typed scalars, and compare every sequence in order. No fields are excluded, including inline Lua, regexes, header values, CORS, retry rules and TLS paths. Mapping order and comments do not affect equality; separately preserve useful source comments. Then validate both artifacts with the same Envoy image and run the same synthetic gateway/upstream fixtures against both. Keep logs free of credentials when recording comparison evidence.


### Merchant onboarding from a local browser to Hamravesh Dev

The Hamravesh manifest targets the Dev service namespace. Its renderer adds
the exact `http://localhost:3000` origin only to route-specific Merchant
registration CORS policies, alongside their existing origin. The Local
artifact also allows this exact origin alongside `https://frontend.bnpl.test:5173`
for Merchant registration. Merchant Local must independently allow the active
frontend origin for POST. No wildcard, JWT, or trusted header changes are involved.

Before testing POST, set the Merchant **Dev** registration origin to the
same value (`MERCHANT_BASE_REGISTRATION_PUBLIC_ORIGIN`), as the service
independently checks the request Origin. Coordinate this single-origin setting
if other Dev frontends must remain usable. This setting is not managed by the
Envoy renderer. The read-only smoke is part of `make test-subject-jwt`.

### Merchant self-declaration contract

The document for Merchant revision `9e10312fe` uses public
`/api/v1/merchant-onboarding` and upstream `/merchants/onboarding`.
Both rendered gateways already provide the documented self-declaration
route/method pairs, including official signing and manager invitations.
Public entry retains exact-origin, credentialed CORS and Merchant-owned
session cookies; staff legal review retains its JWT provider requirements.
On the public `POST /api/v1/merchant-onboarding/phone-challenges`, Envoy
strips client-supplied identity and internal headers. Only the selected route
sets `x-internal-signup-proxy-proof` (from the runtime `GATEWAY_TRUST_PROOF`)
and `x-internal-signup-client-ip` (trusted downstream address without the port).
On Local only, set `IDENTITY_TRUSTED_GATEWAY_PROOF` in the Compose runtime
env file (`deploy/.env`) from the secure source shared with Merchant. This
overrides only the signup proof header on Merchant onboarding routes. When
unset, Local retains the existing `GATEWAY_TRUST_PROOF` behavior. Never pass
the real proof to the image build or store it in a rendered template.
No frontend token is required. Content-Type, Idempotency-Key, Origin, Cookie,
and Set-Cookie retain their existing behavior.

Signing preview is isolated-only and remains unavailable on both public
gateways, as do internal routes and the retired guest/signup routes.

`TestMerchantSelfDeclarationGatewayContract` checks both artifacts, including
preflight, upstream rewrites, protected review routes and the preview denial.
This verifies Gateway behavior only: Merchant rollout flags and browser
cookie delivery are separate deployment checks. Do not weaken cookie
security or replace backend session checks to make cross-site flows work.

### Development request and response bodies

Body capture for the public HTTP listener is on by default in Local and
Hamravesh Development (`ENVOY_DEV_LOG_BODIES=true`). To turn it off for the
entire listener, set `ENVOY_DEV_LOG_BODIES=false` in the Local gateway `.env`
or the Hamravesh Development App environment. The standalone entrypoint and
private OIDC listener do not enable capture by default.

Access records include `request_body` and `response_body`. These are UTF-8
strings where the payload is text, and reversible base64 strings for binary,
compressed, or invalid UTF-8 payloads. The corresponding `*_body_encoding`
field identifies the representation. Empty bodies or traffic rejected before
HTTP decoding stay null. Payloads larger than 4 KiB are not saved and are
marked `too_large`. Capture does not buffer or rewrite the proxied stream.

The `client_url` field shows the incoming scheme, authority, path and query
before route rewrites. To pretty-print JSON bodies in a terminal without
changing stored logs, use:

```bash
docker logs -f --tail 0 bnpl-envoy 2>/dev/null |
  jq -R 'def decode: . as $raw | try fromjson catch $raw;
         fromjson? | .request_body |= decode | .response_body |= decode'
```

### Dvers OIDC on the HTTPS Gateway

Local and Hamravesh render the OIDC route allowlist without a feature flag.
Local serves the exact routes alongside BNPL on the existing mkcert hostname,
`api.bnpl.test`, on the configured HTTPS port (default `8443`). The Local
authority is never copied from Hamravesh. Hamravesh's separate `dvers.ir` host
is unchanged. Unrelated Local hosts and unlisted OIDC paths still get 404.

Envoy preserves the path and query and forwards to the environment's existing
`identity_service` cluster. It does not expose or forward to the private
listener on port 8081. Raw URL and body capture is disabled for Dvers; keep
Envoy's runtime logging at `info` or higher severity for login traffic.

Before deploying to the intended environment, confirm the certificate covers
the issuer domain, Discovery returns 200 with the matching `issuer` and
`authorization_endpoint`, and the frontend client and callback are registered.
Verify from the frontend runtime and browser without disabling TLS validation.


For the current office LAN, add `192.168.1.106 api.bnpl.test` to the frontend
machine's hosts file (use the current gateway IP if it changes) and trust only
the public mkcert CA certificate. Never transfer its private key. Identity
must provide a LAN profile publishing `https://api.bnpl.test:8443/oidc` as the
issuer (adjust the port if configured differently), and register the exact
frontend client and callback. Check upstream Discovery first. Once it
publishes the expected URLs, build and recreate only the Local gateway:

```bash
make -C deploy/gateway/local image
make -C deploy local-recreate SERVICE=envoy
curl --cacert /path/to/rootCA.pem https://api.bnpl.test:8443/oidc/.well-known/openid-configuration
```
