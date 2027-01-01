# Envoy access-log security remediation

- Branch: feat/person-shared-credit-v1-20261124
- Starting HEAD: 10cb06bff3b73a4ff5337de8d5259bac01031f63. Previous secure mechanism compared at 0929a20d1a061ee8e9579d705b70a786632d81e7.
- Candidate SHA-256: e157f291568fa0d7be4b673646f8ae6a922a76f51a411671dcc67e4a9a7e03a1 (SHA-256 of path-sorted sha256sum lines for the two unrendered YAML files).

## Changes

- Hamravesh: deploy/gateway/hamravesh/envoy/envoy.yaml had switched from safe metadata to logging the raw path, original path after rewrite, full URL and Referer. The path-only restricted filter only covered a subset of sensitive traffic. The detailed logger now reads bnpl.safe_access_log:path. The restricted logger remains in place and the private OIDC listener still has no access logger.
- Local: deploy/gateway/local/envoy/config.yaml already excluded raw full URL/Referer but its old sanitizer could still log an opaque public short-link code, and it had no restricted fallback. Both configs now output fixed route labels, with dynamic suffixes withheld. Lua removes the query before a single percent decode for classification only; unknown/ambiguous targets and unavailable metadata select the restricted logger with no path field. It does not read original-path headers, mutate requests or buffer bodies.
- General logs retain method, safe path label, route/cluster, status and flags, request/trace/correlation IDs, timings, sizes, protocol and stream/connection diagnostics. Raw input/debug header values and verified actor/tenant identifiers are not emitted. Restricted records have only the existing eight operational fields. Raw path formatters in local HTTP error *response bodies* are unchanged; those responses are not access log formatters.

## Local verification

| Check | Result |
| --- | --- |
| Python PyYAML parse and parsed deep equality with only access log blocks and the named logging Lua stripped | Exit 0 for both. All other Lua, listeners, routes and ordering, auth, CORS, TLS, clusters and integrations unchanged. |
| docker run --rm --network none … --entrypoint envoy … --mode validate -c /fixture.yaml | Exit 0 for each configuration, using the configured Envoy 1.40.2 image (revision b2d89e0a), throwaway TLS and synthetic proof/issuer/audience in temporary rendered copies. |
| docker exec … /fixture-tool … and Python JSON/whole-stdout assertions | Exit 0; Hamravesh 16 records (9 general, 7 restricted), local 14 (9 general, 5 restricted). No synthetic secret in stdout, including alternate log fields. The private Hamravesh OIDC request reached the fixture upstream (200) and produced no access record. |
| git diff --check | Exit 0. |

Runtime used an isolated no-network Envoy container with a loopback-only fake upstream and synthetic JWKS/JWT. Only disposable runtime copies mapped listener/upstream endpoints and replaced credentials/certificates. Checks covered health, query removal, payment resolve, opaque short code on the configured host, hosted checkout, percent-encoded path, public Swagger rewrite, Merchant registration rewrite in Hamravesh, protected success/rejection, terminal API key forwarding, restricted payment sessions/callbacks, public OIDC rejection, malformed HTTP, and absent metadata. JWT removal/trusted-header injection, terminal API key forwarding, proxy proof overwrite, supplied request bodies reaching the fixture unchanged, and original request or configured rewritten path were checked at the fixture upstream. No production service or log was accessed.

The required make test-all returned 2 in the unit stage (3,707 reported test entries including a failed parent/subtest). The sole failing assertion is TestMerchantGatewayRoutingAndJWTContract at merchant_gateway_contract_test.go:171: it expects one Hamravesh listener although the baseline already has two (including private OIDC). The focused baseline command go test -tags=development ./cmd/bnpl/bootstrap -run '^TestMerchantGatewayRoutingAndJWTContract$' -count=1 reproduced the same failure (exit 1). The test and listener configuration were deliberately not changed. The full suite is not green.
<!-- integration-result -->
Standalone make test-integration exited 2 with 4,050 reported test entries, 2 optional load skips and 3 failure entries (the inherited listener assertion and its parent, plus TestGenerateAgreementVisualPersianPDF reporting HTTP 500 from Gotenberg). The PDF package then passed with isolated PostgreSQL and Gotenberg in both the exact baseline (exit 0, 28.875 s) and the patched candidate (exit 0, 18.788 s) using the same harness: scripts/test/testing/run-integration-tests.sh go test -tags='development integration' -count=1 -timeout=8m ./pkg/core/usecase/agreementuc. The PDF failure did not reproduce in the focused rerun; its root cause is not confirmed, and the full suite is not green.

The local validation and runtime commands were (rendered file, certificate directory, container and config case supplied by the isolated harness; the runtime container also used --network none):

    docker run --rm --network none --entrypoint envoy \
      -v "$rendered:/fixture.yaml:ro" -v "$fixture_certs:/etc/envoy/certs:ro" \
      docker.arvancloud.ir/envoyproxy/envoy:v1.40.2 --mode validate -c /fixture.yaml
    docker exec -d "$container" /fixture-tool serve
    docker exec "$container" /fixture-tool "$config_case"

<!-- /integration-result -->

## Operational handoff

For independent engineering review only; not deployed. Verify the deployed digest and effective stdout/Loki ingestion in the target environment with synthetic probes after approval. Keep restricted fields and access controls intact. This change does not establish whether earlier deployments leaked sensitive data. If deployed to any environment with real users, authorized operators should determine the exposure window and remediation, and rotate or revoke only credentials or tokens appropriate to confirmed exposure. No production log inspection, deletion, rotation, or team outreach was performed.
