# Merchant & Outlet Reference v1: handoff and freeze register

## Current commercial read contract

The supplied frozen commercial `merchant_reference.proto` supersedes the
commercial Proto in the historical review package below. It adds
`GetSalesChannel` and `ListSalesChannels`, and optional Merchant type, base
registration status and physical outlet presence to `GetMerchant`.
Legal Reference, Workspace and Participation are unchanged.

- Older responses remain valid for legacy consumers. Absent outlet presence
  is not false. An unknown enum, a known value and an absent optional field
  are distinct. Merchant ACTIVE is not proof of registration or BNPL eligibility.
- Channel identity and ownership must match the request. Website/Social
  destinations must match the channel type. Platform codes are Merchant-owned
  strings. Pagination preserves the provider's opaque cursor, order and each
  known channel status, including retired records; an empty page is valid.
- Agreed 2026-12-30 additive v1 field: `SocialAccountSalesChannel.platform_label`
  (string, field 3). The provider selects its display translation using the
  request `accept-language` gRPC metadata for both sales-channel RPCs, with
  English as the default. BNPL projects the label into REST and falls back to
  `platform_code` for older providers; it is excluded from destination identity.
  Historical source packages remain unchanged; live rollout requires verification.
- The channel version is independent of Merchant record version. New Merchant
  readiness facts do not change the legacy version fingerprint. Observation
  time is not a freshness guarantee. Replacing a destination requires a new
  channel ID; a display-only edit does not invalidate the same binding.
- Invalid request/page token, missing Merchant/channel, workload authentication
  and permissions, unavailable dependency, malformed/unknown facts and an old
  server without the new method are separate outcomes. There is no successful
  fallback and no authorization to sell credit.
- Local contract, Fake and gRPC tests verify the consumer only. No hosted
  provider rollout, workload grants, live mTLS or checkout was verified.

## Historical Merchant and Outlet review package

Provider: Merchant Service. Consumer: BNPL. Immutable source: [`dd273a567b5735abc965449395cb92479fbd43f3`](https://github.com/pinto-team/parstis_super_app/commit/dd273a567b5735abc965449395cb92479fbd43f3). Source, verification examples and tool provenance are recorded [here](../../integration/merchant/official-reference-v1/README.fa.md).

| Milestone | Evidence/status |
| --- | --- |
| CONSUMER_REQUIREMENTS_AGREED | Product Owner approved local consumer work and the provisional version rule. Bilateral requirements sign-off has not been evidenced. |
| OFFICIAL_PROTO_RECEIVED | Official commercial and legal sources, imports, descriptor and examples received; sources checked against exact upstream SHA. |
| CONTRACT_FROZEN | **Not evidenced.** Upstream labels this package unfrozen. Record explicit approval of both teams, final dependency versions, semantics, security requirements and immutable baseline before declaring freeze. |
| CONSUMER_IMPLEMENTED | Local candidate under BNPL verification. Do not equate this with deployment or provider support. |
| PROVIDER_IMPLEMENTED | Not evidenced. Upstream documentation at the supplied SHA reports no registered runtime RPCs. |
| LIVE_INTEGRATION_VERIFIED | Not verified. Offline official fixtures and BNPL test doubles do not prove this. |

## Provider handoff

- Confirm the contract version baseline and when a change to the authoritative contracting Subject increments `merchant_version`; locally this is a Product Owner working assumption pending production confirmation.
- Validate independent Merchant and Outlet counters, conflicting same-version facts, negative observations, opaque cursor restart and the equality-only legal version. A read of both resources is not atomic.
- Deliver configuration for independent workload grants `merchant.reference.read` and `merchant.legal_reference.read` over private mTLS, and demonstrate allowed and denied calls. Do not substitute JWT claims, public Envoy routes or guessed endpoints.
- Supply actual runtime readiness separately from the contract sign-off. An official frozen contract permits consumer implementation and mock verification even while the provider implements its RPCs.
- Formalize separately: Identity signing authority and legal-party change policy; Financial Core settlement readiness/routing/payout. Workspace resolution and official Merchant Kafka contract are not supplied by this reference contract. Legacy Kafka messages are refresh triggers; their numeric versions do not become official read-version floors.

## Stage 4 entry criteria (planning only)

Do not start Stage 4 on the basis of Stage 3 local evidence. Require authorization, proven freeze, provider runtime evidence and agreed test environment, identities and scopes. Then verify mutual mTLS, separate grants, negative cases and approved live business flows with synthetic or authorized data. Pending external contracts remain in their own coordination records; no speculative adapters or live calls are part of Stage 3.

## Follow-up to the internal review

MO-R01–MO-R06 are BNPL consumer correctness work, not new provider RPCs. The official Proto and its generated transport artifacts are unchanged. Authoritative contracting Subject and the local version fence now protect new operations; durable evidence and historical obligations remain immutable. The owner's temporary `merchant_version` assumption still requires provider confirmation. Contract Freeze, provider implementation and live verification are distinct and remain unasserted. Legal-party transfer/novation is unresolved and not implemented. See the [remediation evidence](../../delivery/merchant-product-onboarding-final-remediation.md).
