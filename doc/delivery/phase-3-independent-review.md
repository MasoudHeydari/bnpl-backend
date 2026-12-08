# Phase 3 independent review remediation

Baseline: d610c4d5355d87fd7ffccacda36a30dcc5891345 on feat/person-shared-credit-v1-20261124.
Scope: merchant participation, agreement governance, signing authority, and new-credit origination.
Financial Core remains the sole source of financial outcomes. No commit, push, deployment, or Phase 4 review is authorized.

| Finding | Confirmed root cause and correction | Evidence / limitation |
|---|---|---|
| P3-01 | Free-form input could diverge from financial execution. BNPL pins typed issuer, verified counterparty, permitted product/channel, currency, commission, settlement, or guarantee terms. The PDF appends the same canonical terms. Checkout and settlement use those terms, not free-form document values. | agreementuc generation and merchantsettlementuc signed-quote tests; snapshots in agreements. The upstream Merchant/Identity legal facts and configured issuer are required for live issuance. Published free-form legal prose still requires review; a recorded acceptance is not a certificate-based signature. |
| P3-02 | Textual authority did not constrain use. Versioned scope validates the signer, exact party, agreement type, financial currency/limit, validity and signer threshold. | model signing-scope tests, agreementuc acceptance, signing_authorities and agreement_acceptances PostgreSQL guards. |
| P3-03 | Acceptance could race with revocation. Both paths lock the exact authority row under the same order and re-evaluate before mutation. | TestSigningAuthorityLifecycleAndAcceptanceFence observes real PG blocking in both commit orders and successful historical replay. |
| P3-04 | Evidence could be rewritten. Hash-addressed private documents, source, reviewer and immutable authority versions preserve exact historical attribution. | Signing Authority lifecycle & private-document tests with runtime privileges; no claim of independent legal evidence validation beyond the recorded process. |
| P3-05 | Issued terms could change before the first acceptance. Schema guards freeze material terms and document identity, separate from lifecycle state. | TestAgreementLegalRecordUnderRuntimePrivileges tests protected material, activation threshold, wrong signer/hash and append-only evidence. |
| P3-06 | An approval for a plan could implicitly apply to another version. Exact-version merchant approval and history replace plan-only eligibility; alterations to a display name do not create a new version. | TestPostgreSQLFinancingEligibilityPinsVersionAndPreservesCommercialHistory; mismatched schedules fail closed for new checkout, with historical evaluator untouched. |
| P3-07 | Latest-row selection could resurrect a retired agreement or make guarantees ambiguous. Explicit renewal, replacement and addendum have a common governing head, chronological predecessor and atomic cutover. Original contract guarantee identity is pinned. | Ten disposable-PG race tests cover future cutover, lower capacity, preserved history and no resurrection. Supersession does not automatically transfer old liabilities. |
| P3-08 | Offer-time admission was separate from contract persistence. Final Contract creation rechecks the exact agreement, merchant, outlet, version, channel and signed terms under common fences. External reference checks are not inside DB transactions. | TestPostgreSQLMerchantAdmissionObservedFence and TestPostgreSQLPrepareCheckoutContractUsesFinalMerchantFence (both payment modes). Authoritative settlement of a payment initiated before merchant suspension still posts once. |
| P3-09 | Retry could reproduce a mutation from current state instead of returning its historical result. Command receipts bind actor, authorization scope and canonical input; receipt and mutation are atomic. Generation also has a durable typed reservation. | PostgreSQL concurrency and late-replay checks for participation, channel, template, authority, agreement and plan approval. Technical faults do not record successful receipts. |
| P3-10 | A submitted signer could be confused with an authorized signer. Submission, verification, independent review, revocation and replacement are separately governed, with durable audit Decisions. | Real PostgreSQL lifecycle and evidence tests. Credentials or unreviewed documents are not accepted as signing authority. |
| P3-11 | Version, evidence and lifecycle invariants were incomplete at persistence. Added exact template FK, immutable material, same-document acceptance, scoped lineages and runtime privilege checks. | Canonical schema fingerprints and trigger registry, PostgreSQL runtime role / drift tests. No production migration. |
| 16.1 | Catalog visibility, requestability, approval and readiness are separate. | Exact-version catalog tests; monthly plan can be approved explicitly by staff without enabling self-service or purchasing automatically. |
| 16.2 | Stale facts could survive approval. Merchant/Outlet reference is rechecked before submit, review, approval and activation; persisted versions fence against drift. | Real PostgreSQL stale v2 after inactive v3 and fresh v4 tests. Legacy provisioning policy cannot evaluate missing external commercial declarations; no replacement data manufactured. |
| 16.3 | Generation could repeat or fail between upload and DB update. Conditional object storage, stored-object hash verification and durable reservation recover the same command without choosing new terms. | TestPostgreSQLAgreementGenerationRecoversAfterArtifactWrittenAndFinalizeRollsBack: forced finalize rollback, retry, two concurrent workers. Automatic orphan garbage collection is not enabled. |
| 16.4 | Publication during rendering could change which template revision a retry used. Verified published revision is pinned in the reservation. | PostgreSQL recovery publishes v2 during recovery and verifies exact preserved v1 bytes, one receipt. |
| 16.5 | Client metadata could become trusted evidence. The application derives actor, party, authority, acceptance time, exact document and correlation context from trusted state. | Real PostgreSQL hash/subject rejections and historical receipt; no raw arbitrary client evidence is promoted. |
| 16.6 | Document access needed scope separate from its storage key. Admin reads, merchant workspace, and partner context are checked; files are private and downloaded by the app. | Authorized historical document remains readable; unrelated merchant is denied. Live object store and trusted Gateway context remain deployment dependencies. |

## Isolated performance evidence

- Indexed effective agreement read: 64 synthetic merchants, 24 workers, maximum nine PostgreSQL connections, two 10-second phases. 1,666 reads at 9,996 RPM and 5,000 at 30,000 RPM, zero errors, p99 58.0 ms and 48.7 ms. Repository read only, not HTTP or production capacity.
- One intentionally contended merchant guard: 361 operations at about 5.56 ms/op with the Go race detector; not a throughput claim.
- PDF baseline: four inherited cases ran with repository Docker image Gotenberg 8.20.1. Final patched-image evidence is tracked separately from the baseline.

## Implementation trace

- Typed legal facts, generation and material freeze: agreementuc generation_source.go,
  generate.go, generation_document.go and render_annex.go; agreementrp; agreements,
  agreement_templates and agreement_template_versions; merchantsettlementuc agreement_terms.go.
- Scope, authority, acceptance and private reads: model/signing_scope.go;
  agreementuc signing_authority.go, accept.go and read.go; signingauthorityrp and agreementrs;
  signing_authorities, agreement_acceptances and admin_command_receipts.
- Plan/catalog and merchant commands: merchanteligibilityuc and merchantparticipationuc;
  financing_plans, financing_plan_versions, merchant_financing_eligibilities,
  merchant_purchase_channel_eligibilities, merchant_reference_versions and admin_command_receipts.
- Governing handoff and origination: agreementuc replacement.go, lifecycle.go and
  owner_capacity.go; merchantadmission, contractuc merchant_admission.go, decisionuc;
  agreements, checkout_decision_allocations and contracts. Existing owner, sponsor,
  policy, account and repayment paths retain their previous ownership and historical identities.
- Runtime privilege and schema proof: migrationsrp/000_schema.sql and the invariants
  registry with body and migration fingerprints. Gin permission checks, generated
  Swagger and both checked-in Envoy route definitions are synchronized.

## Final verification

- Development and production builds, gofmt, Git whitespace checks and lint of
  changed lines passed. The lint result is not a claim that all historic
  repository lines are lint-clean.
- make test-all: 3,321 normal and 3,573 integration tests/subtests passed,
  no failures. The normal run skipped the Gotenberg visual case in cloud.
  Six integration cases were skipped in that environment: four Gotenberg
  tests and two opt-in load tests. Phase 3 load ran separately as described
  above; the Phase 2 large opt-in load was not repeated.
- Separate Race Detector run: 1,321 passing tests/subtests in 18 packages,
  six skips as above; real transaction order tests and runtime-role tests
  were also executed on PostgreSQL 17.12. Counts overlap between suites.
- Separately on masoud-heydari, all four renderer cases passed on the
  actual rebuilt Gotenberg 8.20.1 Docker image. Both typed fixture
  agreement PDFs were five pages; Vazirmatn Regular and Bold were actually
  embedded; the RTL layout and page 1/5 and 5/5 footers were checked.
  Extracted terms included the exact installment plan/channel or the
  500,000,000 IRR minor-unit guarantee from the typed snapshot. The
  stored PDF SHA-256 matched the actual bytes. The BNPL adapter rejected
  authored external assets and imports before sending them to the renderer.
  The converter must remain an internal trusted service, not a public
  unsanitized HTML endpoint.
- The results are an isolated code/DB/renderer verification, not live
  activation, a production rollout, independent acceptance or legal
  certification. The missing live contractual inputs, separately governed
  Gateway scopes, and disabled automatic orphan deletion remain explicit.


## Coding-standards follow-up on `23f9a230` plus local patch

The preceding verification is historical. The entry below records the subsequent conformance audit; it does not change the Phase 3 scope or supersede a production gate.

- Development and production builds: exit 0
- Required `make test-all`, normal tests: 3,330 reported, 0 skipped, 0 failed, 0 harness errors (exit 0 for the command).
- PostgreSQL integration (same `make test-all`): 3,587 reported, 2 skipped, 0 failed, 0 harness errors (exit 0 for the command).
- Targeted PostgreSQL and Go Race Detector: 278 reported, 1 skipped, 0 failed, 0 harness errors (exit 0 for the command).
- Skips: `pkg/adapter/db/postgres/invariants.TestPhase3EffectiveAgreementReadLoad`, `pkg/core/usecase/policymanagementuc.TestPostgreSQLPhase2CreditReadLoad`.

The earlier disposable PostgreSQL 18.7 fixture stalled on forced test-database cleanup (`DROP DATABASE ... WITH (FORCE)`) under its image default. The unchanged singled-out policy-revision test passed in 6.31 seconds with `io_method=sync` on an image derived from the same pinned PostgreSQL image. The rerun uses `postgres -c io_method=sync` only in the isolated loopback test container. This changes the PostgreSQL I/O scheduling method; it does not change synchronous_commit, transaction isolation, SQL, roles, migrations, app code, assertions, or production settings. The tracked deployment and runtime configs contain no io_method override introduced by this audit. The effective I/O setting on any live cluster was not queried, and rerun timing is not a production performance claim. Framework harness uses separate temporary admin/migrator/runtime roles and Gotenberg 8.20.1; override the renderer URL on the Make command line so the tracked `.env.example` does not silently select port 3000. The final disposable server reported version 18.7 and `io_method=sync`, source `command line`, boot value `worker`, context `postmaster`. [PostgreSQL 18 documentation](https://www.postgresql.org/docs/18/runtime-config-resource.html#GUC-IO-METHOD) describes `worker` as the upstream default and confirms this parameter takes effect at server startup only. It does not establish the deployed value.

- Follow-up fixes kept the same transaction/lock order and repository interfaces: named Conn/Tx queryers in `policymanagementuc/{evidence,runtime,usecase}.go`; expanded governance decision call; one-per-line parameters and internal operation label in `agreementuc/generation_source.go`.
- Six remaining inline queryer arguments were bound locally in customer credit summary and merchant financing approval. Profile creation and repeatable read remain two deliberately separate steps on one leased connection, and repository reads, locks, decisions and audit evidence stay within their original transaction boundaries.
- Exact Git checkout testing exposed a missed assessor fixture from Phase 2 after constructor injection. `customercredituc/assessor_test.go` now uses the already-established `personalRequestOwners` fake. No assertions were disabled. The failed pre-fix checkout and the corrected source are reported separately.
- No new `nolint`, Linter config, Git Hook changes, generated-code edits, Phase 4 work, commit or push during the resumed work. The prior singular `23f9a230` commit was a separate, explicitly authorized action; the current follow-up is uncommitted.
- Taken together, 314 present non-generated Go files in 70 packages were inventoried. No added dependency of core production code on adapter/bootstrap, production environment read, new metrics setter, or inline queryer was found by the scoped scans; those scans do not substitute for a transaction or layering review. Three narrow historical suppressions (two non-secret business constants and a synthetic signing-test context) were preserved.
- Future task gate: read applicable local rules and analogous in-repository implementations before changing code. Verify business correctness, architecture and coding conventions before reporting completion.

[Full conformance and Lint evidence](coding-standards-conformance.md).

## Final Phase 3 corrective pass (P3-R01–P3-R05)

The mandatory dependency and historical-servicing gaps found on `4fd7c62d` received a corrective implementation on the same local branch. The root causes, wiring, fixture changes, residual one-shot hosted-expiry exception, and per-file inventory are in the [English conformance report](coding-standards-conformance.md#final-phase-3-corrective-pass-p3-r01p3-r05). Do not treat the previous verification table as proof of the new worktree.

- **P3-R01/R03:** first origination requires both merchant admission and guarantee resolution under the established fence; historical replay remains separate.
- **P3-R02:** assessment uses immutable accepted contract terms and exact historical evaluators where applicable. A technical error cannot change the financial rate and a retry cannot replace a pinned quote.
- **P3-R04/R05:** mandatory policy runtime and business ports move to validated construction. Historical policy references, cancellation and customer lock ordering, Option A, and transaction/error contracts remain in scope for verification.

**Verification on the final local source:** both builds and `make test-all` exit 0 (3,404 normal passes; 3,664 integration passes, 2 opt-in load skips). PostgreSQL Race across 11 packages exits 0 (1,022 passes, 1 opt-in load skip). All four real PDF checks pass. Changed-line lint is clean; full repository lint still exits 1, with 1,538 of the 1,555 inherited diagnostics and zero new diagnostics. See the conformance report for the wiring exception, full evidence, and the already-present optional E2E compile limitations.

**Acceptance:** P3-R01–P3-R05 have implementation and local verification evidence. This candidate is ready for independent Phase 3 review, not independently approved. No Phase 4, commit, push, or staging operation by this corrective pass.
