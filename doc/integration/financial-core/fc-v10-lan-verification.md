# FC V10 local LAN verification

Observed from the configured BNPL development workstation on 2026-12-29
23:18–23:20 UTC. The candidate packet, generated clients and local isolated
tests do not assert that the candidate RPCs are registered on the external
runtime. No financial write RPC, live payment, cancellation, settlement,
OTP, external data update or working database mutation was sent.

| Surface | Observed result |
| --- | --- |
| FC configured gRPC, 192.168.1.102:9092 | TCP timeout before mTLS; configured CA/certificate/key files exist. Actual BNPL checkout, collection, financing cancellation and settlement-read adapters returned unavailable/ambiguous transport errors, not authoritative business results. |
| Merchant configured gRPC, 192.168.1.102:9095 | TCP timeout; actual Merchant GetMerchant, GetSalesChannel, ListSalesChannels and LegalReference adapters returned errors. No legal reference content logged. |
| Customer configured gRPC, 192.168.1.102:9094 | TCP timeout. Configured checkout fixture phone did not satisfy the canonical test E.164 precondition; actual customer resolution not run. |
| Notification configured gRPC, 192.168.1.102:9096 | TCP timeout, no notification sent. |
| Identity direct upstream, 192.168.1.102:8081 | TCP timeout; direct API JWKS and Discovery HTTP connection failed. Identity Organization gRPC address not configured. |
| Other gateway, api.dvers.test:8443 | DNS resolves to 192.168.1.102. Direct HTTPS /healthz and /oidc/.well-known/openid-configuration both 200; not the local BNPL Envoy. |
| Configured BNPL Envoy, api.bnpl.test:8443 | DNS resolves to 192.168.1.106. TLS health HTTP 200; forwarded OIDC Discovery HTTP 503. Using api.dvers.test against this local Envoy correctly fails certificate hostname validation. |
| BNPL listener, 192.168.1.106:7080 | TCP refused. No production or working database-backed binary was started. |
| PostgreSQL configured 127.0.0.1:5432 | pg_isready accepts connections; working database not queried or altered. |
| Kafka configured 192.168.1.106:9092 | Broker container healthy, read-only metadata lists 24 topics (11 BNPL/payment-related); no publication or consumer offsets changed. |
| Gotenberg | Configured runtime 127.0.0.1:3000 refused; actual Compose binding 192.168.1.106:3000 returns health HTTP 200. Local runtime address alignment remains necessary for live use. |
| Redis configured 127.0.0.1:6379 | Connection refused; cache provider configured noop, no claim of Redis integration. |

The real BNPL gRPC adapter probe used configured TLS files and a new
correlation for each read (known approved test merchant/channel, new
nonexistent UUIDs for read-only FC status discovery). Examples:

- Readiness: f843e816-1c43-4d94-9e2b-db25f9e98fb8
- Checkout status: dbb63101-5521-4c68-bea0-215036b88da9
- Position lookup: bec9f7d8-6c1e-414f-92f6-b0c63774511b
- Payout status: d5452b33-0a5f-4eaa-b0fc-87042c7119b8
- Collection status: 1c235a12-2917-4012-b7a2-5f030eab7897
- Cancellation status: d71499d4-b0e6-4820-ab3c-aac8fc1c0ea4

The adapter reports transport/ambiguous/unknown failures without an FC
ErrorInfo because no upstream application response was established. These
are not a diagnosis of authentication, SPIFFE, ACL, contract version, payout
or repayment state. Certificate expiry and server identity cannot be
validated before a handshake. The runtime config sets checkout provider
sandbox_payment but merchant settlement provider noop; the presence of
that string alone does not prove a real test PSP or a safe settlement
instrument.

**LAN end-to-end cases A–H:** Not Verified. The isolated real BNPL runtime
and PostgreSQL E2E tests are separate evidence. To retry real integration,
the configured services must be reachable from 192.168.1.106, the actual
local BNPL test runtime must use a disposable database, FC must expose the
candidate read/write RPCs with test workload grants and confirmed
provisioning references, and test identities, sandbox PSP and settlement
instrument must be explicitly identified. This check did not switch
domains, alter trust stores or expose secrets.
