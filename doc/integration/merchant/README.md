# Merchant participation and workspace access

Merchant Service owns base merchant registration, legal and commercial identity,
Outlet/Presence, membership and externally verified facts. BNPL owns the
FinancingPlan and purchase-channel catalog, Participation submission/review/
approval/activation, Cooperation Agreements and BNPL eligibility. The Merchant
frontend uses BNPL HTTP APIs for those operations. BNPL does not ingest a Kafka
Participation request, send a `ReportProgress` callback or accept a merchant
declaration as a BNPL financing amount, rate, term or sales authorization.

See the [current architecture](../../architecture/merchant-participation-agreements.md)
and [Merchant coordination items](../../coordination/merchant/README.md).
The [historical v1 design package](contract/README.fa.md) is not an active
onboarding specification. For commercial and legal references use the
[official v1 package](official-reference-v1/README.fa.md) in
`proto/merchant/reference/v1/`. The superseded BNPL-authored Reference
and earlier Presence proposals are not runtime contracts. Existing Workspace
contracts remain separate.

## Development deployment

Use an isolated disposable database, separate credentials and topics, and the
appropriate development Financial Core and other service dependencies. The
standard `bnpl-dbadmin db init-dev` command initializes the schema and fixtures;
**it destroys the configured development schema**. The baseline schema changed
for this pre-release integration; never run it on a shared or valuable database.

Generate code with the existing tools before building or testing:

```sh
make proto
make mock
make swagger
make test-all
```

Configure the existing runtime with its normal settings plus:

```dotenv
APP_ENVIRONMENT=development
EXTERNAL_MERCHANT_PROVIDER=grpc
EXTERNAL_MERCHANT_GRPC_ADDRESS=<merchant-private-host:port>
EXTERNAL_MERCHANT_GRPC_TIMEOUT=5s
EXTERNAL_MERCHANT_GRPC_CONNECTION_TIMEOUT=5s
EXTERNAL_MERCHANT_GRPC_TLS_CA_FILE=<ca-file>
EXTERNAL_MERCHANT_GRPC_TLS_CERT_FILE=<bnpl-client-cert-file>
EXTERNAL_MERCHANT_GRPC_TLS_KEY_FILE=<bnpl-client-key-file>
EXTERNAL_MERCHANT_GRPC_TLS_SERVER_NAME=<merchant-certificate-dns-name>
CIRCUIT_BREAKER_PROVIDER=gobreaker
KAFKA_TOPIC_MERCHANT_LIFECYCLE=merchant.lifecycle.events.v1
KAFKA_TOPIC_MERCHANT_OUTLET_LIFECYCLE=merchant.outlet.lifecycle.events.v1
KAFKA_TOPIC_MERCHANT_PARTICIPATION_LIFECYCLE=merchant.business.line.participation.events.v1
KAFKA_CONSUMER_TOPIC_MERCHANT_LIFECYCLE=merchant.lifecycle.events.v1
KAFKA_CONSUMER_TOPIC_MERCHANT_OUTLET_LIFECYCLE=merchant.outlet.lifecycle.events.v1
KAFKA_CONSUMER_TOPIC_MERCHANT_PARTICIPATION_LIFECYCLE=merchant.business.line.participation.events.v1
```

The same private authenticated connection supports separate official commercial
and legal clients. Provider-side workload grants are distinct:
`merchant.reference.read` and `merchant.legal_reference.read`. No human JWT
authorizes those calls. Keep the other configured consumer subscriptions and scheduled tasks. Merchant
lifecycle topics are appended only when `EXTERNAL_MERCHANT_PROVIDER=grpc`. Set an
appropriate isolated Kafka group and quarantine configuration. The default
example uses the noop provider (no Merchant Kafka subscriptions).

The configured participation lifecycle topic is an existing reference
invalidation input, not a workflow command. Deploy only the runtime contracts
confirmed in the target environment. Do not bind the retired requests topic or
run a historical progress-delivery worker.

## Participation and catalog

| Operation | Merchant panel route |
|---|---|
| Discover financing plans | `GET /api/v1/merchant/financing-eligibilities` |
| Discover purchase channels | `GET /api/v1/merchant/purchase-channel-eligibilities` |
| Read aggregate onboarding state | `GET /api/v1/merchant/participation/status` |
| Submit / list participation | `POST / GET /api/v1/merchant/participation-requests` |
| Read one participation | `GET /api/v1/merchant/participation-requests/{request_id}` |

These are authenticated paths. Product discovery is available before a BNPL
MerchantProfile, Outlet or Terminal exists. Initial selectability does not mean
the merchant may submit or sell. An initial request may carry an empty outlet
list; activation still requires a valid selling Outlet, governing agreement
and the other local checks. Admin submission on behalf of a merchant is a
separate operation: the admin remains the actor and supplies a validated
explicit target.

Merchant Service identity (`external_merchant_id`), Identity Service subject
reference (`external_subject_id`) and BNPL's internal `merchant_profiles.id`
are distinct. Never copy a manager's authenticated subject into the merchant's
persisted subject reference. The authoritative subject is projected only from current, validated Merchant Reference;
a profile with no such observation has no inferred subject. See [identifier ownership](../../architecture.md#identifier-ownership-and-coding-standard).

## External acceptance

Authoritative settlement readiness is required before new Participation and
applicable new sale origination in the target integration. The current external
contract does not establish that fact. Commercial ACTIVE, an agreement,
outlet existence and client-provided flags are not proof. Mapping/cardinality,
signing authority, settlement verification/destination, reference versioning
and proposed future event schemas require independent confirmation. Local
workflow tests and local readiness do not clear any of these production gates.

## Panel authorization

The Gateway must resolve Merchant workspace on every protected panel request
and inject `x-auth-merchant-id`, `x-auth-outlet-scope`, and `x-auth-outlet-ids`
after stripping client values. IDs are canonical UUIDs; the outlet list is a
JSON array, not CSV. `ALL_OUTLETS` requires an empty list; `SELECTED_OUTLETS`
with an empty list returns no outlet-scoped data. Merchant ID is not Subject ID.
BNPL uses the [canonical permission-code catalog](permission-codes.md). Outlet restrictions are applied
in SQL before counts and pagination; the external branch ID must be the actual
Merchant outlet ID, never inferred from an online store ID. Terminal and API key
operations require merchant-wide scope because the current terminal is owned by
Merchant, not an outlet. Partner API authentication remains separate.

The Gateway authorization adapter is still pending. Both supplied Envoy configs
strip the three client headers; neither synthesizes them or grants access.
Before enabling panel routes, verify trusted Gateway-only access to the BNPL
listener (including direct network access restrictions), authenticated upstream
connection, header stripping and per-request workspace resolution. Verify two
merchants, two outlets, empty selected scope, forbidden terminal operations and
invalid/missing headers in shared Dev. Never open the panel based on forged or
client-provided workspace headers.


## Stage 3 boundary and retained route matrix

| Entry point | Authorization and scope |
| --- | --- |
| `GET /api/v1/merchant/participation/status` and Participation history | Merchant participation read grant; trusted Workspace and `ALL_OUTLETS`. |
| `POST /api/v1/merchant/participation-requests` | Merchant participation submit grant; trusted Workspace and `ALL_OUTLETS`. Admin proxy is separate. |
| Merchant financing and channel catalogs | Respective read grants and trusted Workspace. Scoped users do not receive merchant-wide write eligibility. Requests require the respective request grant and `ALL_OUTLETS`. |
| `/api/v1/merchant/payment-links` and version routes | Separate merchant read/manage grants and trusted Workspace; scope is checked against the exact selling Outlet. Public token lookup is a separate restricted projection. |
| Four official Reference RPCs | Private service-to-service mTLS and the relevant workload grant above. No public HTTP or new panel route. |

Stage 1 internal participation and Stage 2 outlet-based linking are locally
implemented; this is not evidence that the Platform Workspace Resolver is
deployed or that the real Merchant and Financial Core paths are accepted.
Existing lifecycle Kafka events can trigger a read but their counters do not
set official RPC floors. Do not revive the retired participation-request
topic, progress writeback worker or any speculative Presence adapter. Check
the [freeze and handoff register](../../coordination/merchant/reference-v1-contract-register.md)
before enabling external integration.
