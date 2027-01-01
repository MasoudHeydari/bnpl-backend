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

## Final Phase 3 corrective pass (P3-R01–P3-R05)

Baseline: `4fd7c62d` on `feat/person-shared-credit-v1-20261124`. This section supersedes earlier delivery status, not the historical test results above. No Phase 4, staging, commit, push, or production deployment was part of this pass.

### Findings and implementation

| ID | Root cause and correction | Evidence to inspect |
| --- | --- | --- |
| P3-R01 | Contract origination previously permitted a missing merchant admission service. `contractuc.New` now requires validated admission; no profile-only fallback. Preflight remains outside the transaction; final admission uses the governing evidence under the existing transaction/fence. Historical replay and servicing do not ask for a new admission. | `contractuc/{usecase,merchant_admission,create_contract}.go`, `merchantadmission/guard.go`, public Prepare and PostgreSQL final fence tests, test-only admission fixtures. |
| P3-R02 | Settlement could use current policies when the agreement service was missing. `merchantsettlementuc.New` requires Agreement and separate current, historical commission, and historical settlement ports. The originally accepted agreement governs with exact agreement, template, merchant, currency, plan and channel identity. A technical failure does not select a different rate. Typed absence/deny of the applicable effective policy or departure from signed bounds can resolve the pinned historical versions. Persisted quotes replay before further policy resolution. | `merchantsettlementuc/{usecase,agreement_terms,activation}.go`; constructor nil/typed-nil, terms drift, historical policy failure, and PostgreSQL quote pinning tests; typed terms in the settlement fixture. |
| P3-R03 | Guarantee resolution was optional at compile time. The Contract credit-usage port and the purchase gate require the resolver. Personal credit may return “no guarantee” as a valid result; an organizational offer needs its valid governing guarantee. Final resolution shares the existing transaction with origination. Historical obligations retain their original guarantee association. | `contractuc/{credit_usage_guard,merchant_admission}.go`, `purchasegate/guard.go`, focused evidence/transaction tests. |
| P3-R04 | Managed business policies and other required collaborators could be set after construction. Runtime now requires checkout-allocation and financing-plan history and validates configuration on construction; the bootstrap policy loop and late setters were removed. Origination previews use the actual managed financing plan, not an implicit compiled choice. Credit-allocation authoring checks structural bounds; grant-time policy still enforces the financial ceiling. Cancellation requires the settlement and customer-lock collaborators. Merchant participation requires Agreement and status writer. | `cmd/bnpl/bootstrap/usecase.go`; adapter config factories; `policymanagementuc`, `creditallocationuc`, `contractuc`, `merchantparticipationuc`, `checkoutsessionuc`, `decisionuc`, `customercredituc`, `collectionsuc`, `installmentlifecycleuc`, `repaymentreminderuc`; constructor fixtures and bootstrap tests. |
| P3-R05 | Remaining compact construction, ambiguous dependency errors, inline transaction queryers, and missing internal operation labels were corrected where verified in the phase diff. Existing public error contracts and identifier types were kept. | `agreementuc`, `merchantadmission`, `merchanteligibilityuc`, `merchantparticipationuc`, `commandreceipt`, `businesspartnermembershipuc`; constructor tests and code/architecture comparison. |

### Dependency inventory and scope boundaries

- **Mandatory business / security:** final Merchant Admission, merchant participation Agreement and status writer, current Policy Maker runtime and exact historical checkout readers. Required constructors reject absence; lack of a required applicable policy fails new origination closed, not prior obligation replay. An actual historical compiled policy explicitly referenced by a persisted Decision is not an implicit current-policy fallback.
- **Mandatory financial:** guarantee resolution, accepted agreement for assessed settlement, distinct exact historical commission and settlement evaluators, settlement planner for Contract and cancellation, default-notice evaluator in reminders, customer synchronization for cancellation. Current commercial ineligibility is separate from a transient service error. Store/provider errors cannot choose a different rate. Financial Core remains the authoritative financial source.
- **One composition exception:** Contract starts hosted expiry and the hosted checkout use case calls Contract for creation, forming an object cycle. A typed link binds exactly once and is checked before either use case is returned by bootstrap. An unbound link returns an error, not a successful no-op. This retains the same transaction and introduces no network call or event. Any existing reverse lock ordering in separate expiry/termination paths is not redesigned by this pass; verification is evidence for the paths exercised, not a global deadlock proof.
- **Explicitly optional:** failure/notification observation where it cannot change the transaction/financial result, in-process snapshots as an optimization (family revision fence remains durable); explicit accounting flags are not substituted for a missing dependency. Existing batch repayment instructions integration is a separately documented fail-closed provider limitation, not a replacement rate or policy bypass. No test fixture is used by the production composition root.
- Local `AGENTS.md` and all 18 recursive Cursor rule files were read, with in-repo constructor, queryer, error, clock and bootstrap examples. Rules, lint config, git hooks, and generated API stubs were not altered to make checks pass.

### Local source inventory

Candidate Go patch SHA-256: `d5d86568c02d72e6ef8352cc32c9abce69f2207bc0671a9de093271368aa2470`. Key: M modified, D deleted, A (local) new unstaged path.

```text
M	cmd/bnpl/bootstrap/usecase.go
M	cmd/bnpl/bootstrap/usecase_test.go
M	pkg/adapter/config/load.go
M	pkg/adapter/config/merchant_settlement.go
M	pkg/adapter/config/usecase.go
M	pkg/adapter/config/usecase_test.go
M	pkg/adapter/db/postgres/commandreceiptrp/admin_lifecycle_integration_test.go
M	pkg/adapter/db/postgres/commandreceiptrp/phase3_merchant_integration_test.go
M	pkg/core/commandreceipt/receipt.go
M	pkg/core/merchantadmission/guard.go
M	pkg/core/model/agreement_terms.go
M	pkg/core/purchasegate/gate_test.go
M	pkg/core/purchasegate/guard.go
M	pkg/core/usecase/agreementuc/accept.go
M	pkg/core/usecase/agreementuc/generate.go
M	pkg/core/usecase/agreementuc/generation_document.go
M	pkg/core/usecase/agreementuc/generation_source.go
M	pkg/core/usecase/agreementuc/guarantee.go
M	pkg/core/usecase/agreementuc/guarantee_test.go
M	pkg/core/usecase/agreementuc/lifecycle.go
M	pkg/core/usecase/agreementuc/owner_capacity.go
M	pkg/core/usecase/agreementuc/replacement.go
M	pkg/core/usecase/agreementuc/signing_authority.go
M	pkg/core/usecase/agreementuc/usecase.go
M	pkg/core/usecase/businesspartnermembershipuc/activate.go
M	pkg/core/usecase/businesspartnermembershipuc/approve_eligibility.go
M	pkg/core/usecase/businesspartnermembershipuc/common.go
M	pkg/core/usecase/businesspartnermembershipuc/receipt.go
M	pkg/core/usecase/businesspartnermembershipuc/submit.go
M	pkg/core/usecase/businesspartnermembershipuc/termination.go
M	pkg/core/usecase/checkoutsessionuc/credit_kinds_preview.go
M	pkg/core/usecase/checkoutsessionuc/credit_kinds_preview_test.go
D	pkg/core/usecase/checkoutsessionuc/harness_credit_account_test.go
M	pkg/core/usecase/checkoutsessionuc/harness_test.go
M	pkg/core/usecase/checkoutsessionuc/usecase.go
M	pkg/core/usecase/checkoutsessionuc/usecase_test.go
M	pkg/core/usecase/collectionsuc/credit_guard_test.go
M	pkg/core/usecase/collectionsuc/fingerprint.go
M	pkg/core/usecase/collectionsuc/fingerprint_test.go
M	pkg/core/usecase/collectionsuc/lifecycle_integration_test.go
M	pkg/core/usecase/collectionsuc/usecase.go
M	pkg/core/usecase/contractuc/atomic_activation_integration_test.go
M	pkg/core/usecase/contractuc/cancel_test.go
M	pkg/core/usecase/contractuc/cancellation_saga.go
M	pkg/core/usecase/contractuc/checkout_payment_session_recovery_test.go
M	pkg/core/usecase/contractuc/create_contract.go
M	pkg/core/usecase/contractuc/credit_usage_guard.go
M	pkg/core/usecase/contractuc/expire_payment_pending_test.go
M	pkg/core/usecase/contractuc/fee_aware_activation_integration_test.go
M	pkg/core/usecase/contractuc/hosted_checkout_sync.go
M	pkg/core/usecase/contractuc/managed_policies_test.go
M	pkg/core/usecase/contractuc/merchant_admission.go
M	pkg/core/usecase/contractuc/merchant_admission_integration_test.go
M	pkg/core/usecase/contractuc/merchant_entitlement_test.go
M	pkg/core/usecase/contractuc/merchant_settlement.go
M	pkg/core/usecase/contractuc/origination_test.go
M	pkg/core/usecase/contractuc/submit_prepared_checkout_fulfillment_test.go
M	pkg/core/usecase/contractuc/usecase.go
M	pkg/core/usecase/contractuc/usecase_test.go
M	pkg/core/usecase/creditallocationuc/rule.go
M	pkg/core/usecase/creditallocationuc/rule_bench_test.go
M	pkg/core/usecase/creditallocationuc/rule_test.go
M	pkg/core/usecase/creditallocationuc/usecase.go
M	pkg/core/usecase/customercredituc/assess.go
M	pkg/core/usecase/customercredituc/assessor_test.go
M	pkg/core/usecase/customercredituc/assign_initial_limit_test.go
M	pkg/core/usecase/customercredituc/credit_request.go
M	pkg/core/usecase/customercredituc/credit_request_deny_enrollment_integration_test.go
M	pkg/core/usecase/customercredituc/credit_request_grant_test.go
M	pkg/core/usecase/customercredituc/credit_request_rule_test.go
M	pkg/core/usecase/customercredituc/credit_request_scope_integration_test.go
M	pkg/core/usecase/customercredituc/get_summary_test.go
M	pkg/core/usecase/customercredituc/usecase.go
M	pkg/core/usecase/decisionuc/create_test.go
M	pkg/core/usecase/decisionuc/fingerprint_test.go
M	pkg/core/usecase/decisionuc/revalidate_test.go
M	pkg/core/usecase/decisionuc/usecase.go
M	pkg/core/usecase/decisionuc/usecase_test.go
D	pkg/core/usecase/installmentlifecycleuc/managed_policies_test.go
M	pkg/core/usecase/installmentlifecycleuc/mark_due_overdue_test.go
M	pkg/core/usecase/installmentlifecycleuc/usecase.go
M	pkg/core/usecase/merchanteligibilityuc/catalog.go
M	pkg/core/usecase/merchanteligibilityuc/financing.go
M	pkg/core/usecase/merchanteligibilityuc/usecase.go
M	pkg/core/usecase/merchanteligibilityuc/usecase_test.go
M	pkg/core/usecase/merchantparticipationuc/activation.go
M	pkg/core/usecase/merchantparticipationuc/harness_test.go
M	pkg/core/usecase/merchantparticipationuc/reference.go
M	pkg/core/usecase/merchantparticipationuc/usecase.go
M	pkg/core/usecase/merchantparticipationuc/usecase_test.go
M	pkg/core/usecase/merchantsettlementuc/activation.go
M	pkg/core/usecase/merchantsettlementuc/activation_test.go
M	pkg/core/usecase/merchantsettlementuc/agreement_terms.go
M	pkg/core/usecase/merchantsettlementuc/agreement_terms_test.go
D	pkg/core/usecase/merchantsettlementuc/disabled.go
M	pkg/core/usecase/merchantsettlementuc/harness_test.go
M	pkg/core/usecase/merchantsettlementuc/settlement_integration_test.go
M	pkg/core/usecase/merchantsettlementuc/usecase.go
M	pkg/core/usecase/policymanagementuc/checkout_history.go
M	pkg/core/usecase/policymanagementuc/evaluator_execution_integration_test.go
M	pkg/core/usecase/policymanagementuc/evaluator_execution_test.go
M	pkg/core/usecase/policymanagementuc/evidence_test.go
M	pkg/core/usecase/policymanagementuc/initial_credit_test.go
M	pkg/core/usecase/policymanagementuc/lifecycle_integration_test.go
M	pkg/core/usecase/policymanagementuc/runtime.go
M	pkg/core/usecase/policymanagementuc/simulation_composition_integration_test.go
M	pkg/core/usecase/repaymentreminderuc/contract_state_test.go
M	pkg/core/usecase/repaymentreminderuc/dispatch_test.go
M	pkg/core/usecase/repaymentreminderuc/managed_policies_test.go
M	pkg/core/usecase/repaymentreminderuc/revalidation_test.go
M	pkg/core/usecase/repaymentreminderuc/schema_v2_test.go
M	pkg/core/usecase/repaymentreminderuc/usecase.go
M	test/e2e/confirm_saga_harness_test.go
M	test/support/agreementfixture/seed.go
M	test/support/managedpolicyfixture/options.go
A (local)	pkg/core/usecase/agreementuc/generation_source_test.go
A (local)	pkg/core/usecase/contractuc/hosted_checkout_sync_test.go
A (local)	pkg/core/usecase/contractuc/merchant_admission_test.go
A (local)	pkg/core/usecase/creditallocationuc/usecase_test.go
A (local)	pkg/core/usecase/decisionuc/financing_plan_preview.go
A (local)	pkg/core/usecase/policymanagementuc/runtime_dependencies_test.go
A (local)	test/support/contractfixture/contractfixture.go
A (local)	test/support/contractfixture/dependencies.go
```

### Verification on the frozen candidate

- Development build and Production build: exit 0. Bootstrap positive wiring and failure on a missing mandatory history repository passed in the repository test suites.
- `make test-all`: exit 0. 3,404 normal tests passed with no skips. The development + integration run reported 3,666 tests: 3,664 passed, 2 skipped, zero failures. Only `TestPhase3EffectiveAgreementReadLoad` and `TestPostgreSQLPhase2CreditReadLoad` were skipped (both explicitly opt-in throughput workloads); the numbers in the two suites overlap and should not be added as unique tests.
- The separately selected real PostgreSQL run passed four top-level tests with six admission subcases: `TestPostgreSQLPrepareCheckoutContractUsesFinalMerchantFence`, `TestPostgreSQLFirstInstallment_NonZeroFeeActivationKeepsFeeOutOfExposureEntitlementAndCommission`, `TestPostgreSQLCommissionQuote_SignedHistoricalTermsAndTechnicalFailure` and `TestPostgreSQLCreditRequest_ExplicitDenyBlocksNewEnrollmentButPreservesExisting`. Database invariant, privilege and command-receipt coverage ran in the full integration suite.
- The four real PDF tests passed: Persian multipage, external resource rejection, timeout handling, and agreement visual render (merchant and business partner). A transient renderer probe skip in an earlier candidate was not credited; the final normal and integration runs had no PDF skips.
- PostgreSQL 18.7 reported `io_method=sync` (command line, boot default `worker`, postmaster scope); the override applied solely to disposable loopback PostgreSQL. This repeats the previously isolated test I/O setting, not a change to deployed configuration or an assertion about Production. The real PDF renderer was disposable Gotenberg 8.20.1.
- `gofmt -l` on changed Go sources and `git diff --check`: clean. Graphify rebuilt its code graph; seven SQL inputs remained outside that output because the optional SQL parser is absent. PostgreSQL verification was executed directly.
- Changed-line development/integration Lint: exit 0, zero issues. Full development-profile repository Lint: exit 1, 1,538 inherited findings, not green. Clean `4fd7c62d` baseline: 1,555 findings. Compared path, linter, message, source mapping and column: 1,538 exact matches, 17 baseline findings no longer reported, zero unmatched candidate findings.
- The optional `e2e` build-tag suite is not a passing gate. An extra compile attempt and the unchanged baseline both fail older fixture references to `StartExternal` and `CreatePartnerOutput.Offer`. The use-case construction call sites in scope were migrated. No full E2E or live Financial Core exercise is claimed.
- Targeted Race Detector with PostgreSQL: exit 0 across 11 packages; 1,023 reported tests, 1,022 passed, 1 skipped (the optional Phase 2 throughput workload), zero failures and no reported races. The verified worktree is ready for independent Phase 3 review. This is not an independent sign-off or approval of Phase 4.

## Phase 4 independent-review follow-up (P4-R01–P4-R05)

The actual audit baseline is `da149ab2f97e088381abc1faeb7ea829d4fd57c6`. Re-read all 18 repository Cursor rules listed above and `AGENTS.md`, including Graphify, typed IDs, fixed dependency wiring, the Conn/Tx and bound-queryer patterns, generated-code rules, and `make test-all`. The change reuses existing settlement/recovery workers, repository contracts, transaction scopes, logging and read-only snapshots. Schema state guards use the canonical migration and registry, not a different production fixture. Financial calls stay outside PostgreSQL transactions; application statuses never substitute for Financial Core proof. Swagger is generator output, not hand-edited. No configuration change enables uncertified provider capability.

The actual baseline full development Lint has 1,534 findings; this is not an all-clean repository. New diagnostics must be compared by file, linter, message and mapped source line. See the [Phase 4 evidence](phase-4-independent-review.md) for the exact candidate, verification and limitations. No hook, Lint configuration, staging or commit was changed.

## Result on the tested Phase 4 candidate

On `b5454657`, both builds and the local functional suite passed. Full Development Lint yielded 1,535 findings versus 1,534 on `da149ab2`: one new line-length warning matched by file, linter, message and source-line mapping. Splitting the constant string preserved its value and leaves the finding resolved locally; changed-lines Development + Integration Lint and the invariant package unit test both exited 0. See [Phase 4 delivery](phase-4-independent-review.md) for exact test results, skipped cases and unresolved provider gates.

## Phase 5 independent remediation

Scope: current checkout branch after the Phase 4 reduced-scope closure. All 18 local `.cursor/rules/` files, `AGENTS.md`, existing policy/runtime repositories and the previous review reports were used as the architecture reference. New reads bind queryers once on a read-only snapshot. Final origination uses the existing transaction/fences and pinned financial facts, with no external calls inside its transaction. Checkout uses typed plan IDs and exact immutable versions; semantic errors preserve internal causes without exposing them. The guard is required through the existing typed collaborator seam. The project clock, existing OTP/authorization, generated Swagger workflow, and lint/hook configuration are unchanged.

Source-specific checks include the separate read-only projection of plan metadata without requiring plan joins on mutation paths; matching standard row projections are maintained for strict SQL decoding. Missing/technical decisions, prior-stage replay and new origination are not conflated. [Current verification and open limits](phase-5-independent-review.md#verification-and-disposition).

## Phase 6 independent remediation

Read root AGENTS.md and all 18 recursively discovered local Cursor rules (805 lines): call-args-one-per-line, conn-queryer-bind, conn-tx-at-start, construct-time-deps, dockerfile-named-user, empty-list-get-200, err-check-spacing, generated-code, graphify, identity-boundaries, op-error-traceability, package-doc-file, scripts-test-flows, set-business-metrics, sibling-if-spacing, strongly-typed-id, switch-case-spacing, test-verification. Scoped code comparison reviewed typed identities and configuration, mandatory constructor injection, external calls outside financial write transactions, Conn-to-Tx and local queryer conventions, current merchant scope, injected clock, semantic errors, API projection, named container users (no new image), and generated Swagger/mocks. The root-order and aggregate-version decisions are in the Payment Link architecture. No production I/O configuration or lint policy changed. Actual commands and lint comparison are in [Phase 6 evidence](phase-6-independent-review.md).

Whole-repository clean-cache development lint: 1,527 baseline issues, 1,523 candidate issues, all 1,523 traceable to unchanged baseline lines, four removed. Changed-line development plus integration returned zero issues. The whole run is not a clean pass (exit 1 on inherited issues); lint config was unchanged.

### Phase 6 final-verification follow-up

Re-read root `AGENTS.md` and all 18 local rules. Reviewed the modified E2E tests against the established managed-policy fixture, typed identifiers, injected clock, existing Gin harness, PostgreSQL fixture and production business guards. No generated source, lint configuration, hooks, deployment setting, or production source changed. The 1,827 inherited diagnostics remained exactly matched in a same-path archive comparison including E2E and integration tags, with zero new diagnostics. See [the final Phase 6 verification ledger](phase-6-independent-review.md#verified-existing-suite-candidate) for the corresponding tested candidate.
