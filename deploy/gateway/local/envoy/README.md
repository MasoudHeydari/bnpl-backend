# Local Envoy configuration

Local is generated from the same route, JWT, security-filter and access-log
sources as Hamravesh. Edit the reviewed deployment-only settings in
[`../../config/environments/local.yaml`](../../config/environments/local.yaml)
and run `make -C deploy/gateway render-local` from the repository root.
Do not hand-edit `config.yaml`. The Local image target renders it first.

1. Check the LAN listener and private service addresses against your isolated
   development network. The original LAN listener remains available while
   `127.0.0.1:8443` serves local tools with the same HTTPS filters. Port
   `8081` is a separate loopback-only private OIDC edge, not a published
   browser or Developer Control port. The Envoy host must have both local
   listener ports available.
2. Place the certificate and key in `certs/` as described there. The Python
   flows can use `BNPL_BASE_URL=https://api.bnpl.test:8443` and
   `BNPL_CA_CERT` pointing to the local public CA. They connect to loopback
   with the correct TLS hostname; do not disable certificate validation.
   Browser clients on the LAN still need local DNS or hosts entries.
3. Set matching proofs in the ignored Local `.env`: `GATEWAY_TRUST_PROOF`
   for authorized gateway-to-service traffic and
   `PAYMENT_LINK_RESOLVE_PROXY_PROOF` for BNPL's trusted payment-link proxy
   setting. Use Local-only token-safe credentials. Keep the default JWT
   issuer/audience only if they match Local Identity. Merchant-scoped JWT
   audiences come from the common gateway contract.
4. Align `SHORT_LINK_PUBLIC_HOST`, Local DNS and the certificate SAN for
   the short-link virtual host (the snapshot uses `dpay.ir`, including
   ports 443 and 8443 when in the authority).
5. Run `make -C deploy/gateway validate-local` to validate with Envoy 1.40.2,
   a disposable certificate and no network; then build the local image from
   this directory with `make image`. Compose continues to use host networking.
   Its admin health probe is loopback-only.

Local adds no application-level permissions. In particular neither gateway
builds an authoritative Merchant Workspace; positive Merchant Workspace
operations require that independent platform capability. Local does not add
trusted workspace headers or route around middleware. The isolated OIDC
pilot and Location retain their routes but have no confirmed Local
endpoints, so their unconfigured clusters fail unavailable and do not send
traffic to Hamravesh. Configure those Local endpoints only after confirming
them with their owners.

Local keeps its Development browser origins; Merchant registration still
has one exact allowed origin, mapped to the configured Local frontend. The
private OIDC edge has no access logger. Public logs use safe route labels or
a reduced format, not request/response bodies, raw paths, credentials, or
full URLs. Do not retain diagnostic raw-body capture in a Local gateway.

See the [local CA guide](../../../../doc/local-development/mkcert/README.md)
for certificate generation and browser hosts setup.
