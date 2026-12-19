# Identity Organization Contract (proposed)

Status: **proposed**. The Identity Service has not published this RPC yet.
The BNPL client, noop provider, and generated stubs exist so BNPL can be built
and tested against the contract; production must keep `provider` on `noop`
(fail closed) until Identity ships the service.

Source of truth for the wire shape:
`proto/identity/organization/v1/organization.proto`
(generated Go: `gen/proto/identity/organization/v1`, regenerate with `make proto`).

## Purpose

BNPL `BusinessPartner` rows represent legal-entity organizations that sponsor
organizational credit. The Identity Service is the sole authority for the
organization. BNPL reads the organization reference to validate a partner
**before** persisting it, and never creates or mutates organizations.

`ExternalOrganizationID` (`business_partners.external_organization_id`) is the
Identity organization id. It is never the internal `BusinessPartnerID` and never
an authenticated subject id.

## RPC

```proto
service OrganizationService {
  rpc GetOrganization(GetOrganizationRequest) returns (GetOrganizationResponse);
}
```

### Request

| Field             | Type   | Notes                                  |
| ----------------- | ------ | -------------------------------------- |
| `organization_id` | string | Identity organization UUID (canonical) |

### Response

| Field               | Type               | Notes                                                    |
| ------------------- | ------------------ | -------------------------------------------------------- |
| `organization_id`   | string             | Must equal the requested id, no surrounding whitespace   |
| `display_name`      | string             | Non-empty; BNPL stores it as `business_partners.display_name` |
| `status`            | `OrganizationStatus` | `ACTIVE`, `INACTIVE`, `SUSPENDED`, `CLOSED`; `UNSPECIFIED` is a protocol error |
| `aggregate_version` | int64              | Monotonic; must be `>= 0`                                |

## Errors and BNPL mapping

| gRPC status                                                                 | BNPL client result                         | BNPL use-case result            |
| --------------------------------------------------------------------------- | ------------------------------------------ | ------------------------------- |
| `NOT_FOUND`                                                                 | `identityorg.ErrNotFound`                  | `RESOURCE_NOT_FOUND`            |
| `INVALID_ARGUMENT`, `UNAUTHENTICATED`, `PERMISSION_DENIED`, `FAILED_PRECONDITION`, `ALREADY_EXISTS` | `identityorg.ErrBlocked` (does not trip the breaker) | `INTERNAL_ERROR` |
| `DEADLINE_EXCEEDED`, `UNAVAILABLE`, circuit open, transport failure         | `cerr.ExternalServiceUnavailable`          | `EXTERNAL_SERVICE_UNAVAILABLE`  |
| `RESOURCE_EXHAUSTED`                                                        | `cerr` too-many-requests                   | `TOO_MANY_REQUESTS`             |
| Malformed response (id mismatch, unspecified status, negative version)      | `identityorg.ErrBlocked`                   | `INTERNAL_ERROR`                |

Upstream status messages are never copied into returned errors.

## Fail-closed semantics

- Any non-OK outcome, malformed response, or unknown status creates **no**
  business partner.
- Only `ACTIVE` organizations may become business partners (`CONFLICT`
  otherwise).
- The call is made **outside** any database transaction, then the partner is
  persisted in a short transaction. Creating an organization that already is a
  business partner is idempotent.
- The `noop` provider (default when `external.identity_organization.provider`
  is empty) always reports `ErrNotFound`.

## Transport and configuration

mTLS is mandatory for `provider: grpc` (CA, client certificate, key, and server
name), mirroring the Merchant integration. Calls use a per-RPC timeout and the
shared circuit breaker circuit `external.identityorg.get_organization`.

```yaml
external:
  identity_organization:
    provider: noop | grpc
    grpc:
      address: identity-organization.internal:443
      timeout: 5s
      connection_timeout: 3s
      tls:
        ca_file: /etc/bnpl/tls/ca.pem
        cert_file: /etc/bnpl/tls/client.pem
        key_file: /etc/bnpl/tls/client-key.pem
        server_name: identity-organization.internal
```

## Guarantee extension point

Organizational credit activation must call
`businesspartneruc.GuaranteeValidator.EnsureActiveGuarantee`. Production wiring
must inject a real validator later; `businesspartneruc.RequireGuarantee` fails
closed for every partner until then. `guaranteefixture.AlwaysValidGuarantee` is
for tests only.
