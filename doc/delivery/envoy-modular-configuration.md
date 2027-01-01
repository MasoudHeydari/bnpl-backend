# Envoy modular configuration: Hamravesh only

Starting HEAD: 6abda6f658029b4c8529f027786a462bae90eb98. Both Envoy blobs equal the separately reviewed 3f9663b723bea5531039aebcd00fe7f4af1df824; the current Hamravesh image recipe was used. Scope: only Hamravesh. Local's existing file, Compose, Dockerfile, image workflow and real settings are untouched. No new credentials, staged files, commits, pushes or deployment.

## Structure and ownership

- deploy/gateway/config/common: bootstrap, TLS/HTTP manager structure, CORS, JWT, access logging, Lua, local replies, health and fallback behavior.
- deploy/gateway/config/services: bnpl, merchant, identity, financial-core, customer and location own the relevant existing sections. The loopback private OIDC listener is explicitly owned by Identity and keeps no access logger.
- deploy/gateway/config/environments/hamravesh.yaml explicitly orders all fragments. deploy/gateway/tools/render uses YAML nodes and type-checked inputs, disjoint mapping composition and ordered list composition. Lua is embedded; no new runtime service or dependency.
- deploy/gateway/hamravesh/envoy/envoy.yaml is the checked-in output, generated before the existing image recipe. No Local target is added to the renderer. Platform-owned upstream snapshots remain owned by platform-infra; the new manifest controls only this checkout's generated Hamravesh artifact.

## Exact equivalence

| Evidence | Result |
| --- | --- |
| Original raw SHA-256 | 70f8401d2ba8e8ba7565d0c27dd16347764e30c18041da053393f62dce02a966 |
| Generated raw SHA-256 | 6075a1b1c15d7972c8577bcde214dd2971785d29da072abe9a6b0b8a8ade556b |
| Canonical parsed SHA-256, both inputs | 12f7ba0ae5c0471203492ae5c66a072043cf06eef7baac1898c91a641c9d9662 |
| Semantically meaningful differences | 0 |
| Listeners → hosts/routes | https_listener → bnpl_short_links (1), platform_services (69); private_oidc_edge → provider (10) |
| JWT providers / ordered rules | 2 / 48 |
| Ordered clusters | identity_oidc_pilot, bnpl_backend, identity_service, financial_service, merchant_service, customer_service, location_geography_http, identity_jwks |
| Effective Lua SHA-256 | e995c45c5d1ce91b9817d3c517dcf016951d97d8ed192916e2145ad2d49ba62b |
| Unmodified Local raw SHA-256 | ebdb95a70f1b424418c579155cf65bd0940ca2b029a07738205d270662fea6da |

Full recursive parsed comparison checked typed scalars, mapping keys and every sequence in original order; no fields were excluded. Render was repeated and the output was byte-identical. Operational/security comments have their own treatment in the source fragments and the guide; documented public TLS-only and private OIDC boundaries are retained.

## Verification

- make -C deploy/gateway render-hamravesh; make -C deploy/gateway check; go test -race ./deploy/gateway/tools/render: exit 0. Renderer tests cover map conflicts and duplicate YAML keys, ordered fragments, path/symlink containment, stale output and failed-render preservation.
- make -C deploy/gateway validate for the generated copy and with CONFIG pointing to the exact baseline captured by git show: both exit 0 with Envoy 1.40.2 in a no-network container, synthetic trust values and disposable certificates.
- Two differential runtime batches: 28 requests and 27 access records per configuration. Health, Swagger, payment links/short links, checkout, Merchant registration and CORS, Identity/JWKS, Customer, payment sessions/callback and payout, Location read/preflight, JWT rejection and verified header translation, unknown/malformed requests, retry (503 then success on attempt 2) and private OIDC were tested. Request routing/selected header forwarding and stable response and log observations matched. OIDC generated no access log, and no synthetic secret appeared. Random IDs, ephemeral endpoints and elapsed timing were not treated as stable values when comparing access logs. All providers were synthetic/loopback.
- Existing one-listener assertion reproduced on exact baseline (exit 1). The test now selects the named public listener, requires the environment-specific ordered inventory and verifies private OIDC isolation without weakening route/JWT assertions. Targeted Gateway test under development and integration tags passed (both exit 0). The final unreachable return cleanup was retested directly and by the final unit pass.
- make test-all (exit 0; integration: DONE 4071 tests, 2 skipped in 732.139s); make test on final Go snapshot (exit 0: DONE 3726 tests in 9.206s); make test-e2e (exit 0: DONE 134 tests in 66.583s). Two E2E setup attempts stopped before executing tests: the disposable checkout initially lacked its ignored test/e2e/.env, and the first synthetic role did not match the project admin role. The successful run used the standard admin role and loopback-only synthetic fixture, not the real Local environment.
- make build-development and make build-production: exit 0. The official Hamravesh image target built a temporary fixture-tagged Docker image, first running generation, and both test tags referenced the same image. Pinned executable reported 1.40.2. Push/print checks were dry runs only; no Push or Deploy.
- Lint: Equivalent clean-cache golangci-lint 2.12.2 runs exited 1 on both baseline and candidate (1,501 inherited findings each); all match by linter, path, diagnostic and source context, zero introduced. Changed-line and targeted renderer lint both exited 0 with zero findings.
- git diff --check: exit 0. Payload fingerprint excluding the two delivery reports (path-sorted SHA-256 lines): 7904aa4be4bc9d7d5bd6d67cfd2b744b173f42e206a24b4c412be7f4cb8fa063.

No production verification or independent review is claimed. Cross-service results here exercise only synthetic fixtures, not real provider deployment or contracts. Optional load cases skipped by the existing suite remain outside this acceptance.
