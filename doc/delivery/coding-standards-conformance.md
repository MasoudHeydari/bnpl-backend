# BNPL coding standards and architecture conformance

## Scope and standard

Base before remediation: `a3998e1c`. Phase 1: `2a23a7af` (99 paths). Phase 2: `d610c4d5` (124 paths). Phase 3: `647f8ef079f3a0806e100146371fbe625919c3e0` (182 paths; already committed when this audit began). The combined diff contains 351 unique paths (308 Go paths, including generated and removed paths). The fixed HEAD was compared to all three phases; automated pattern coverage across this inventory is not evidence that every architecture invariant or every line received a second independent manual review. This is an uncommitted follow-up, not a rewrite of those commits.

Read all 18 files (805 lines) under the local `.cursor/rules/`, and `AGENTS.md`. Used an initial Graphify query to orient the package and transaction review. All rules are unchanged. Business requirements take precedence, followed by the rules, established project patterns, and then general Go practices.

| Area | Rules read | Audit treatment |
| --- | --- | --- |
| Go style | `call-args-one-per-line`, `err-check-spacing`, `sibling-if-spacing`, `switch-case-spacing`, `package-doc-file` | Parsed Go AST, matched phase-attributed lines and checked context; adjusted long calls, eligible sibling/case spacing, added missing doc-only package files for newly introduced packages. |
| Composition | `construct-time-deps`, `set-business-metrics` | Compared with validated constructors, adapter/config and bootstrap. Moved mandatory owner and agreement dependencies to constructors without adding a new provider or metrics mechanism. |
| Data boundaries | `conn-queryer-bind`, `conn-tx-at-start`, `identity-boundaries`, `strongly-typed-id`, `empty-list-get-200` | Inspected ownership/scope fences, repository bindings, existing Transaction/Conn split, typed model IDs, polymorphic party IDs, and changed collection paths. No intentional changes to isolation, HTTP codes, ID meaning or financial amounts. |
| Diagnostics | `op-error-traceability` | Internal operation identifiers added in selected paths; public/business error text and sentinel chains kept distinct. |
| Build and review | `dockerfile-named-user`, `generated-code`, `graphify`, `scripts-test-flows`, `test-verification` | In-scope Gotenberg images use named accounts; no new smoke scripts, no manual edits or regeneration of unchanged generated contracts, and use repository verification targets. |

## Findings and remediation

- **Phase 1:** Managed-policy paths passed Conn queryers inline and compressed long argument lists. Bind local queryers as in adjacent repos, retain lock semantics and existing policy/evaluator registration, and add operation context to checkout-history wiring errors. Historical reads still use the original financing version. Do not replace the policy registry with additional resolution logic.
- **Phase 2:** The credit-owner repository for the scope fence was configured after construction and then nil-checked at request time. It is now injected and checked in `customercredituc.New` through the same typed config/bootstrap constructor chain. The business guard for a zero owner remains. Bind membership/credit queryers locally without moving policy checks outside their transaction. Option A stays unchanged: new Enrollment is denied under explicit Deny, valid older Enrollment survives, and existing repayment/reconciliation is independent of current Allocation Policy.
- **Phase 3:** Issuer settings were read directly by bootstrap via `os.Getenv`. They now live under `Usecases.AgreementIssuer` in adapter/config and are injected from `configs/runtime.yaml`, using the same four deployment names. Missing/incomplete or nonpositive/nonnumeric issuer values cannot become legal facts; issuance fails closed while historical reads and repayments remain available. Configuration loading continues to use the repository's YAML/environment mechanism. New legal issuance, signer authority and agreement mutations require the generation source, merchant fence repository and durable command receipt port at construction. Agreement operations use one injected receipt repository; no nil-based fallback for those paths. Tests use explicit synthetic sources. Repository query order, transaction fences, immutable contracts, signed terms and prior authoritative outcomes were not changed.

Examples used as conventions: runtime YAML/typed `Usecases` and `MerchantTerminal` configuration; `cmd/bnpl/bootstrap/usecase.go` constructor wiring; repo Conn/Tx local bindings in agreement reads; `clock.Clock` for business time; existing `cerr`, traceable `fmt.Errorf` and `%w`; existing PostgreSQL/Gotenberg harness and doc-only package examples. Existing system time for transport trace IDs is not a financial clock.

## Open items and limits

- The structural audit and scoped manual comparison do not establish complete conformance of all 351 paths. Specifically, the optional-part wiring/runtime guards in checkout historical policy, credit-source policy, merchant participation, settlement and contract admission need an explicit decision and dedicated compatibility checks before removing their fail-closed behavior or a fixture fallback. Do not replace a guard with permissive production defaults. Any further work must verify both fresh origination and historical servicing.
- Some legacy packages need doc-only package files, and some internal error prefixes and style cases require manual review where a public error, nested callback, comment or historical source line prevents safe mechanical conversion. Out-of-scope packages and generated artifacts were not bulk-reformatted.
- Existing custom runtime YAML templates must expose the issuer section if they intend to enable new issuance. No live issuer, external Merchant/Identity or Financial Core, production capacity, legal correctness or deployment is certified here. The validation covers a disposable test environment.
- Repository-wide lint is a separate gate from the tests and from delta-only lint. A red repository-wide lint is not permission to bypass hooks.

## Verification

- Development and production builds: exit 0
- Required `make test-all`, normal tests: 3,330 reported, 0 skipped, 0 failed, 0 harness errors (exit 0 for the command).
- PostgreSQL integration (same `make test-all`): 3,587 reported, 2 skipped, 0 failed, 0 harness errors (exit 0 for the command).
- Targeted PostgreSQL and Go Race Detector: 278 reported, 1 skipped, 0 failed, 0 harness errors (exit 0 for the command).
- Skips: `pkg/adapter/db/postgres/invariants.TestPhase3EffectiveAgreementReadLoad`, `pkg/core/usecase/policymanagementuc.TestPostgreSQLPhase2CreditReadLoad`.

The earlier disposable PostgreSQL 18.7 fixture stalled on forced test-database cleanup (`DROP DATABASE ... WITH (FORCE)`) under its image default. The unchanged singled-out policy-revision test passed in 6.31 seconds with `io_method=sync` on an image derived from the same pinned PostgreSQL image. The rerun uses `postgres -c io_method=sync` only in the isolated loopback test container. This changes the PostgreSQL I/O scheduling method; it does not change synchronous_commit, transaction isolation, SQL, roles, migrations, app code, assertions, or production settings. The tracked deployment and runtime configs contain no io_method override introduced by this audit. The effective I/O setting on any live cluster was not queried, and rerun timing is not a production performance claim. Framework harness uses separate temporary admin/migrator/runtime roles and Gotenberg 8.20.1; override the renderer URL on the Make command line so the tracked `.env.example` does not silently select port 3000. The final disposable server reported version 18.7 and `io_method=sync`, source `command line`, boot value `worker`, context `postmaster`. [PostgreSQL 18 documentation](https://www.postgresql.org/docs/18/runtime-config-resource.html#GUC-IO-METHOD) describes `worker` as the upstream default and confirms this parameter takes effect at server startup only. It does not establish the deployed value.

## Whole-repository Lint regression check

| Baseline | Baseline findings | Final findings | Matched locations | Unique moved matches | Unmatched final | Unmatched baseline |
|---|---:|---:|---:|---:|---:|---:|
| `a3998e1c` | 2080 | 1555 | 1554 | 1 | 0 | 525 |
| `647f8ef0` | 1633 | 1555 | 1555 | 0 | 0 | 78 |

Independent lint caches were used for each reference; the current working tree was checked from its real project directory. Earlier shared-cache runs attributed source locations to a different checkout, including generated Swagger, and therefore missed the repository’s existing path exclusion. Neither that exclusion nor any other setting was changed.

Matched: same file, linter and message, mapped line and column; moved match requires a unique identical trimmed source line. Unmatched findings are not called new regressions until examined; they are not cleared by a lower count. Full lint is not green if findings remain.

## Exact changed paths

Numbers after paths indicate the historical phase commits that touched the path; “audit” is a support path not touched in those commits. The two reports themselves are intentionally omitted from the list.

- `cmd/bnpl/bootstrap/agreement_issuer.go` (3)
- `cmd/bnpl/bootstrap/usecase.go` (1, 2, 3)
- `configs/runtime.yaml` (audit)
- `pkg/adapter/config/agreement_issuer.go` (audit)
- `pkg/adapter/config/agreement_issuer_test.go` (audit)
- `pkg/adapter/config/load.go` (audit)
- `pkg/adapter/config/usecase.go` (audit)
- `pkg/adapter/config/usecase_test.go` (audit)
- `pkg/adapter/db/postgres/agreementrp/generation.go` (3)
- `pkg/adapter/db/postgres/agreementrp/lineage.go` (3)
- `pkg/adapter/db/postgres/businesspartnermembershiprp/query.go` (2)
- `pkg/adapter/db/postgres/businesspartnermembershiprp/repo.go` (2)
- `pkg/adapter/db/postgres/commandreceiptrp/admin_lifecycle_integration_test.go` (2)
- `pkg/adapter/db/postgres/commandreceiptrp/commandreceiptrp.go` (audit)
- `pkg/adapter/db/postgres/commandreceiptrp/phase3_merchant_integration_test.go` (3)
- `pkg/adapter/db/postgres/commandreceiptrp/phase3_template_integration_test.go` (3)
- `pkg/adapter/db/postgres/commandreceiptrp/repo.go` (2)
- `pkg/adapter/db/postgres/creditaccountrp/guarantee.go` (2)
- `pkg/adapter/db/postgres/creditallocationrp/repo.go` (2)
- `pkg/adapter/db/postgres/creditownerrp/query.go` (2)
- `pkg/adapter/db/postgres/financingplanrp/admission.go` (3)
- `pkg/adapter/db/postgres/financingplanrp/repo.go` (3)
- `pkg/adapter/db/postgres/invariants/agreement_generation_integration_test.go` (3)
- `pkg/adapter/db/postgres/invariants/agreement_legal_record_integration_test.go` (3)
- `pkg/adapter/db/postgres/invariants/agreement_lineage_integration_test.go` (3)
- `pkg/adapter/db/postgres/invariants/agreement_read_load_integration_test.go` (3)
- `pkg/adapter/db/postgres/invariants/credit_generation_integration_test.go` (2)
- `pkg/adapter/db/postgres/invariants/guarantee_capacity_integration_test.go` (2, 3)
- `pkg/adapter/db/postgres/invariants/policy_revision_integration_test.go` (1)
- `pkg/adapter/db/postgres/invariants/privilege_verify.go` (1)
- `pkg/adapter/db/postgres/invariants/signing_authority_lifecycle_integration_test.go` (3)
- `pkg/adapter/db/postgres/managedpolicyrp/managedpolicyrp.go` (audit)
- `pkg/adapter/db/postgres/managedpolicyrp/repo.go` (1)
- `pkg/adapter/db/postgres/merchantfinancingeligibilityrp/repo.go` (3)
- `pkg/adapter/db/postgres/merchantprofilerp/repo.go` (3)
- `pkg/adapter/infrastructure/pdf/gotenberg/renderer_test.go` (3)
- `pkg/adapter/restful/gin/creditallocationrs/resource.go` (2)
- `pkg/adapter/restful/gin/customercreditrs/assign_initial_limit.go` (2)
- `pkg/adapter/restful/gin/customercreditrs/get.go` (2)
- `pkg/core/commandreceipt/commandreceipt.go` (audit)
- `pkg/core/commandreceipt/receipt.go` (2, 3)
- `pkg/core/merchantadmission/guard.go` (3)
- `pkg/core/merchantadmission/guard_postgres_test.go` (3)
- `pkg/core/model/agreement_terms_test.go` (3)
- `pkg/core/model/guarantee_capacity.go` (2)
- `pkg/core/model/guarantee_commitment_test.go` (2)
- `pkg/core/model/merchant_financing_catalog.go` (3)
- `pkg/core/model/signing_scope.go` (3)
- `pkg/core/policy/dynamicpolicy/checkout/configured/configured.go` (audit)
- `pkg/core/policy/dynamicpolicy/evaluator.go` (1)
- `pkg/core/policy/dynamicpolicy/resolver.go` (1)
- `pkg/core/policy/dynamicpolicy/trace_test.go` (1)
- `pkg/core/purchasegate/gate_test.go` (2)
- `pkg/core/purchasegate/guard.go` (2, 3)
- `pkg/core/usecase/agreementuc/accept.go` (2, 3)
- `pkg/core/usecase/agreementuc/generate.go` (3)
- `pkg/core/usecase/agreementuc/generation_document.go` (3)
- `pkg/core/usecase/agreementuc/generation_source.go` (3)
- `pkg/core/usecase/agreementuc/guarantee.go` (2, 3)
- `pkg/core/usecase/agreementuc/harness_test.go` (2, 3)
- `pkg/core/usecase/agreementuc/lifecycle.go` (2, 3)
- `pkg/core/usecase/agreementuc/owner_capacity.go` (2, 3)
- `pkg/core/usecase/agreementuc/read.go` (3)
- `pkg/core/usecase/agreementuc/replacement.go` (3)
- `pkg/core/usecase/agreementuc/signing_authority.go` (3)
- `pkg/core/usecase/agreementuc/template.go` (3)
- `pkg/core/usecase/agreementuc/usecase.go` (2, 3)
- `pkg/core/usecase/agreementuc/usecase_test.go` (2, 3)
- `pkg/core/usecase/businesspartnermembershipuc/activate.go` (2)
- `pkg/core/usecase/businesspartnermembershipuc/approve_eligibility.go` (2)
- `pkg/core/usecase/businesspartnermembershipuc/common.go` (2)
- `pkg/core/usecase/businesspartnermembershipuc/membership_postgres_integration_test.go` (2)
- `pkg/core/usecase/businesspartnermembershipuc/receipt.go` (2)
- `pkg/core/usecase/businesspartnermembershipuc/submit.go` (2)
- `pkg/core/usecase/businesspartnermembershipuc/suspend.go` (2)
- `pkg/core/usecase/businesspartnermembershipuc/termination.go` (2)
- `pkg/core/usecase/businesspartneruc/validate.go` (2)
- `pkg/core/usecase/collectionsuc/assess.go` (1)
- `pkg/core/usecase/collectionsuc/payment_components_integration_test.go` (2)
- `pkg/core/usecase/collectionsuc/versioned_evaluation_test.go` (1)
- `pkg/core/usecase/contractuc/create_payment_pending.go` (2, 3)
- `pkg/core/usecase/contractuc/merchant_admission.go` (3)
- `pkg/core/usecase/contractuc/merchant_admission_integration_test.go` (3)
- `pkg/core/usecase/creditallocationuc/eligibility.go` (2)
- `pkg/core/usecase/creditallocationuc/group.go` (2)
- `pkg/core/usecase/creditallocationuc/usecase.go` (2)
- `pkg/core/usecase/customercredituc/all_credits.go` (2)
- `pkg/core/usecase/customercredituc/assign_initial_limit_test.go` (2)
- `pkg/core/usecase/customercredituc/credit_request.go` (1, 2)
- `pkg/core/usecase/customercredituc/credit_request_deny_enrollment_integration_test.go` (2)
- `pkg/core/usecase/customercredituc/credit_request_grant_test.go` (1, 2)
- `pkg/core/usecase/customercredituc/credit_request_scope_integration_test.go` (2)
- `pkg/core/usecase/customercredituc/get_summary.go` (2)
- `pkg/core/usecase/customercredituc/get_summary_test.go` (2)
- `pkg/core/usecase/customercredituc/usecase.go` (2)
- `pkg/core/usecase/decisionuc/create.go` (1, 2, 3)
- `pkg/core/usecase/decisionuc/create_test.go` (1, 2)
- `pkg/core/usecase/decisionuc/installments.go` (1)
- `pkg/core/usecase/decisionuc/policy.go` (1)
- `pkg/core/usecase/decisionuc/revalidate.go` (1, 2, 3)
- `pkg/core/usecase/financingplanuc/activate_plan.go` (2, 3)
- `pkg/core/usecase/financingplanuc/create_plan.go` (2, 3)
- `pkg/core/usecase/financingplanuc/create_version.go` (2)
- `pkg/core/usecase/financingplanuc/publish_version.go` (2)
- `pkg/core/usecase/financingplanuc/retire_plan.go` (2)
- `pkg/core/usecase/financingplanuc/usecase.go` (2)
- `pkg/core/usecase/merchanteligibilityuc/catalog.go` (3)
- `pkg/core/usecase/merchanteligibilityuc/channel.go` (3)
- `pkg/core/usecase/merchanteligibilityuc/financing.go` (3)
- `pkg/core/usecase/merchanteligibilityuc/financing_version_integration_test.go` (3)
- `pkg/core/usecase/merchanteligibilityuc/harness_test.go` (3)
- `pkg/core/usecase/merchanteligibilityuc/usecase_test.go` (3)
- `pkg/core/usecase/merchantparticipationuc/activation.go` (3)
- `pkg/core/usecase/merchantparticipationuc/common.go` (3)
- `pkg/core/usecase/merchantparticipationuc/reference.go` (3)
- `pkg/core/usecase/merchantparticipationuc/review.go` (3)
- `pkg/core/usecase/merchantparticipationuc/submit.go` (3)
- `pkg/core/usecase/merchantparticipationuc/usecase_test.go` (3)
- `pkg/core/usecase/merchantsettlementuc/agreement_terms.go` (3)
- `pkg/core/usecase/policymanagementuc/capacity.go` (1)
- `pkg/core/usecase/policymanagementuc/capacity_integration_test.go` (1)
- `pkg/core/usecase/policymanagementuc/checkout.go` (1, 3)
- `pkg/core/usecase/policymanagementuc/checkout_history.go` (1)
- `pkg/core/usecase/policymanagementuc/collections.go` (1)
- `pkg/core/usecase/policymanagementuc/customer_financing_fee.go` (1)
- `pkg/core/usecase/policymanagementuc/evaluator.go` (1)
- `pkg/core/usecase/policymanagementuc/evaluator_execution_integration_test.go` (1)
- `pkg/core/usecase/policymanagementuc/evaluator_execution_test.go` (1)
- `pkg/core/usecase/policymanagementuc/evidence.go` (1, 2)
- `pkg/core/usecase/policymanagementuc/evidence_integration_test.go` (1)
- `pkg/core/usecase/policymanagementuc/evidence_test.go` (1)
- `pkg/core/usecase/policymanagementuc/initial_credit.go` (1)
- `pkg/core/usecase/policymanagementuc/merchant_agreement_terms.go` (3)
- `pkg/core/usecase/policymanagementuc/merchant_settlement.go` (1, 3)
- `pkg/core/usecase/policymanagementuc/phase2_load_integration_test.go` (2)
- `pkg/core/usecase/policymanagementuc/reorder.go` (1)
- `pkg/core/usecase/policymanagementuc/runtime.go` (1)
- `pkg/core/usecase/policymanagementuc/simulation_composition_integration_test.go` (1)
- `pkg/core/usecase/policymanagementuc/simulation_http_integration_test.go` (1)
- `pkg/core/usecase/policymanagementuc/simulation_runtime.go` (1)
- `pkg/core/usecase/policymanagementuc/usecase.go` (1)
- `test/support/commandreceiptfixture/commandreceiptfixture.go` (audit)
- `test/support/commandreceiptfixture/fixture.go` (3)
- `test/support/merchanttermsfixture/fixture.go` (3)
- `test/support/merchanttermsfixture/merchanttermsfixture.go` (audit)

- Follow-up fixes kept the same transaction/lock order and repository interfaces: named Conn/Tx queryers in `policymanagementuc/{evidence,runtime,usecase}.go`; expanded governance decision call; one-per-line parameters and internal operation label in `agreementuc/generation_source.go`.
- Six remaining inline queryer arguments were bound locally in customer credit summary and merchant financing approval. Profile creation and repeatable read remain two deliberately separate steps on one leased connection, and repository reads, locks, decisions and audit evidence stay within their original transaction boundaries.
- Exact Git checkout testing exposed a missed assessor fixture from Phase 2 after constructor injection. `customercredituc/assessor_test.go` now uses the already-established `personalRequestOwners` fake. No assertions were disabled. The failed pre-fix checkout and the corrected source are reported separately.
- No new `nolint`, Linter config, Git Hook changes, generated-code edits, Phase 4 work, commit or push during the resumed work. The prior singular `23f9a230` commit was a separate, explicitly authorized action; the current follow-up is uncommitted.
- Taken together, 314 present non-generated Go files in 70 packages were inventoried. No added dependency of core production code on adapter/bootstrap, production environment read, new metrics setter, or inline queryer was found by the scoped scans; those scans do not substitute for a transaction or layering review. Three narrow historical suppressions (two non-secret business constants and a synthetic signing-test context) were preserved.
- Future task gate: read applicable local rules and analogous in-repository implementations before changing code. Verify business correctness, architecture and coding conventions before reporting completion.


## Resumed audit: exact source paths

Final verification snapshot: `23f9a230` + SHA-256 `94843bda083e0d6bd556519bb3cea869b70f8a56538e9c8cf0455170e25c2b82`.

- `pkg/adapter/db/postgres/creditaccountrp/guarantee.go`
- `pkg/core/model/guarantee_capacity.go`
- `pkg/core/model/merchant_financing_catalog.go`
- `pkg/core/policy/dynamicpolicy/customerfinancingfee/policy.go`
- `pkg/core/policy/dynamicpolicy/merchantcommission/policy.go`
- `pkg/core/policy/dynamicpolicy/merchantsettlement/policy.go`
- `pkg/core/policy/dynamicpolicy/repaymentreminder/v1/policy.go`
- `pkg/core/purchasegate/guard.go`
- `pkg/core/repo/guarantee_credit_account.go`
- `pkg/core/usecase/agreementuc/common.go`
- `pkg/core/usecase/agreementuc/generation_source.go`
- `pkg/core/usecase/agreementuc/guarantee.go`
- `pkg/core/usecase/agreementuc/harness_test.go`
- `pkg/core/usecase/agreementuc/render.go`
- `pkg/core/usecase/businesspartnermembershipuc/common.go`
- `pkg/core/usecase/customercredituc/assessor_test.go`
- `pkg/core/usecase/customercredituc/credit_request.go`
- `pkg/core/usecase/customercredituc/get_summary.go`
- `pkg/core/usecase/customercredituc/shared_credit.go`
- `pkg/core/usecase/merchanteligibilityuc/catalog.go`
- `pkg/core/usecase/merchanteligibilityuc/common.go`
- `pkg/core/usecase/merchanteligibilityuc/financing.go`
- `pkg/core/usecase/policymanagementuc/evidence.go`
- `pkg/core/usecase/policymanagementuc/runtime.go`
- `pkg/core/usecase/policymanagementuc/usecase.go`

Alongside the earlier source corrections: export contract documentation for six packages, removal of six unreachable duplicate helpers after checking tagged references, and formatting of nine sibling statements. No logic or test assertions were changed by these lint fixes.

## Exact local rules inventory

```text
cd0e7789cb303ef2e89bad6efe96f90cfcda2cd839c7f0fdc4ee2380ad1cdfea  .cursor/rules/call-args-one-per-line.mdc
73bc1a30a873dc7f0cb018fec6aee5b44050eea1a69ae32ee6860e4a163d930f  .cursor/rules/conn-queryer-bind.mdc
87cb6b7c797b6304e5dee3cf053c932441c4606c0ca65ccb98e5699522346506  .cursor/rules/conn-tx-at-start.mdc
7557fb137e1acea56d76878fe2d371850a108f9fac5a21c5290cd1f402dba424  .cursor/rules/construct-time-deps.mdc
7bc869606ca41ab391a62d02a74c5064f51a2166dbbce38b8acacd942f90847d  .cursor/rules/dockerfile-named-user.mdc
795e046bccf206ead1f51a1843d5ddd50f6daa6b6feefdb3db0237edd0e9ede7  .cursor/rules/empty-list-get-200.mdc
68879b29b541dc31af396d145047ecee91c186b989612190809cd76fa9d49afc  .cursor/rules/err-check-spacing.mdc
f2fb8d2c9f126946f3b917e5cad103bbf621e23504ce6b7ef18875f985cb270b  .cursor/rules/generated-code.mdc
f8acb02fb5f089ceffc96cf5d196d38f09d438ea77312ba45d280a238a49ccf2  .cursor/rules/graphify.mdc
eec8cd73e33d2a0fdb6b67eb401de3bf74cb0b843be3f652100459f0031f7514  .cursor/rules/identity-boundaries.mdc
4d1bf473d08718c6ad61f44782be640006bda5db5e783b5f86e18932623ef899  .cursor/rules/op-error-traceability.mdc
090c0708760aab144987c25a7bff722e920458f6122c430e72d6f15bb0b2e10e  .cursor/rules/package-doc-file.mdc
4bb2d28556abe67463f3ee0a76fd8f4add3485b3619986559525387e3cca0972  .cursor/rules/scripts-test-flows.mdc
ab54936576a21c1cbecfb910fa2835cdf67a06adbc7fbbc16079dd3f08d7897e  .cursor/rules/set-business-metrics.mdc
73ed52cb3c3388d42ce91e8a13aa1d95e0b5eab53c3fcb16bcb9539569858b3c  .cursor/rules/sibling-if-spacing.mdc
b2522a54c0bfe64866a0e725fd271767d5e337e6cbdb8500493ab9d582464b2f  .cursor/rules/strongly-typed-id.mdc
6fb32e1298b4a29caa1262c8df17d3a3e55d5fcae3d50604c04eda8e733a5362  .cursor/rules/switch-case-spacing.mdc
d0e67af804d6d3aca5032b24bd29fdf36a0b153afc5cacc81a72b028ce0dd848  .cursor/rules/test-verification.mdc
```
