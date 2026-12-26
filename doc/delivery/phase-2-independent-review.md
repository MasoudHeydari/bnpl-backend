# Phase 2 independent review remediation

Verification date: 2026-12-08. Scope: BNPL credit architecture and BusinessPartner only. Base
`2a23a7afd403235a890b5a17d2b2a426cb2e44e7`, branch
`feat/person-shared-credit-v1-20261124`. Later-phase history is preserved.
Financial Core remains the only financial source of truth. This review
does not authorize a commit, push, deployment, or a Phase 3 review.

| Finding | Confirmed root cause | Remediation and evidence |
|---|---|---|
| P2-01 | Eligibility evidence was not bound to a single partner and consumption. | Membership eligibility bindings persist one approved Decision, owner and partner. Composite ownership/partner binding and unique consumption span retries and termination. Membership PostgreSQL checks cover lineage, lifecycle and contention. |
| P2-02 | Cancellation restored a caller-selected state. | The original status is recorded server-side and restored transactionally. Public request no longer accepts a restore status. Restrictions only change through governed transitions. Membership lifecycle tests cover suspension/cancellation. |
| P2-03 | Current status and open membership stood in for immutable replay. | Administrative operations look up a durable, actor- and payload-bound receipt and store outcomes with mutations. Membership replay returns the original operation's result. Late replay, concurrency and no second consumption are covered. |
| P2-04 | Different owners shared a financial capacity without a partner/common transaction fence. | Owner then partner fences, shared for agreement actions and credit operations. Guarantee data/capacity reads use the caller's PostgreSQL transaction; no Redis guarantee. See the PostgreSQL contention and agreement coordination checks. |
| P2-05 | Limit differences were mistaken for incremental commitment. | Usable commitment is the greater of the limit and the reserved exposure, otherwise reserved exposure alone. The evaluator is shared and uses consistent currency. Renewal and capacity checks apply even with zero increase. |
| P2-06 | The unique owner/kind/currency row could outlive the legal funding period and be reused. | Each period has a separate account identity and persistent optional membership FK. Current queries and new enrollments require the current generation. Historical account-ID operations and contracts remain on the original account. `TestCreditAccountPeriodsKeepHistoricalIdentity`. |
| P2-07 | A worker lease did not prove that the queued funding period was current. | Persist scope, generation and organizational membership. A committed generation transition atomically cancels older pending/processing rows. Claim and finalize independently recheck under the owner fence. `TestPostgreSQLCreditRequest_ClaimScopeTransitionLeaseAndTermination`. |
| P2-08 | Technical and replenishable guarantee failures were not distinguished from policy denial. | Typed reasons and bounded retry for recoverable dependency/capacity outcomes; no technical credit denial. Explicit Deny blocks new enrollment, not a usable enrollment already held by that exact profile. Submit and worker finalization use the same gate under the configuration and owner fences. Prior obligations remain serviceable; renewal and increase require the effective allocation rule. |
| P2-09 | Ordinary reads needed a currently active policy and did not return one consistent snapshot. | Summaries use the product registry, the IR product currency, existing account state and one read snapshot. Purchase checks do not expose scope or history to customers. |
| P2-10 | The durable owner-to-membership link was one-directional and lifecycle restrictions were incomplete. | Deferred reciprocal ownership/scope constraints and immutable transition identity; canonical schema, restricted grants and fingerprints are checked using a real PostgreSQL role. |
| 14.1 | A delayed import could apply stale membership effects again. | Durable batch receipts and payload fingerprints preserve original outcome; PostgreSQL checks include 1,000 alias rows, unchanged audit on replay and changed-payload conflict. |
| 14.2 | A late lifecycle retry could supersede a newer active plan. | Scoped administrative command receipts distinguish a new intentional operation from the original replay. PostgreSQL verifies parallel creation, publication replay, and v1 replay after v2 activation. |
| 14.3 | Identity validation before the transaction was the only precondition. | External validation remains outside the transaction; local partner and guarantee state are rechecked under the common fence. Replay need not consult new external state. |
| 14.4 | A joined owner lock can return a membership row from before waiting. | Lock owner in its own statement, then read membership in the same READ COMMITTED transaction. `TestCreditOwnerFenceReadsCommittedMembershipState` proves the waiter observes committed suspension from a separate connection. |

## Financial and operational boundaries

Existing obligation processing must stay tied to original account and payer
identities. Dynamic policies do not override guarantee, membership, exposure
or authorization checks. Restoration/deployment of existing databases and
real upstream service operations are not part of this verification. This is
a pre-release schema baseline, not a data migration.

All controlled tests use an isolated PostgreSQL instance and synthetic data.
An in-process repository load run is not an HTTP or production load test.

## PostgreSQL work and workload

- 1 million synthetic credit-group members were seeded. The benchmark sent
  balanced requests against 128 enrolled profiles, each with two independent
  credit products. Every request locked the owner first, read the current
  membership and generation, resolved the credit group, and read the two
  current account rows on one PostgreSQL transaction.
- PostgreSQL 17.12 loopback; 32 workers, 24 database connections, 30 seconds
  per open-loop phase. 5,000/5,000 at 10,000 RPM and 15,000/15,000 at 30,000 RPM
  completed with no errors; measured rates were 9,996.25 and 30,000 RPM,
  and response p99 was 111.82 and 73.34 ms. The host was
  shared with other development work, so the two latency points should not be
  treated as an isolated rate/latency curve. This was not an HTTP workload.
- Batch import: 1,000 alias rows for 500 synthetic people; 1.002 seconds in
  the ordinary run, 1.831 seconds under Race Detector in the final suite.
  Final in-memory batch prevalidation benchmark: 0.309–0.319 ms/op
  over two runs. Not a throughput
  assertion for a 1,000-row import at 30,000 RPM.
- Before a full release assessment, still test an actual gateway-to-HTTP
  scenario with dedicated infrastructure and real provider test contracts.
  Sponsor capacity evaluation uses an indexed partner/currency subset but
  still reads that sponsor’s attributed accounts. This workload does not
  establish performance for an individual sponsor with many historical accounts.

## Verification

- Production and development builds compiled. Changed-lines lint with
  both development and integration tags reported zero issues.
- Final focused Race Detector run: 1,132 tests/subtests passed in 13 packages.
  `TestGenerateAgreementVisualPersianPDF` was skipped because the local
  Gotenberg service was not running. The long workload is measured independently.
- Guarantee Transaction / role assertions: seven PostgreSQL race tests
  passed, including the two-owner limit contention, pending-to-booked
  conversion without double count, and a one-connection pool. Scope, replay,
  eligibility and privilege proofs use disposable PostgreSQL, not mocks alone.
- Explicit prior denials only replay for the exact rule ID and revision. For
  Option A, both entry points read the current rule in a transaction that
  holds the shared allocation-configuration fence. Policy publication takes
  the exclusive side of that fence. The owner fence serializes all profile
  enrollment operations, and current-generation, currency and kind checks
  bound which account is visible.
- Deny neither creates an enrollment nor changes the original account,
  limit, expiry or financial journal. It returns only a usable prior
  enrollment for the authenticated profile. Expired credit is not renewed
  via the existing-credit path; an effective permitting rule is required to
  renew or increase its terms. The preexisting membership, guarantee and
  profile-level authorization checks still apply.
- `TestExplicitAllocationDenyOnlyReturnsUsableEnrollment` covers six unit
  cases. `TestPostgreSQLCreditRequest_ExplicitDenyBlocksNewEnrollmentButPreservesExisting`
  proves that a worker with a committed lease is blocked by a concurrent
  writer's uncommitted rule. PostgreSQL reports the actual blocking backend.
  After the writer commits Deny v2, worker and fresh submit reject new
  enrollment and preserve two existing enrollments. That rule also blocks
  renewal and increase; Fixed v3 subsequently renews the same account under
  the new terms (1,000 → 1,250 test minor units). The contention regression
  also passed ten consecutive PostgreSQL runs under the Race Detector.
- Real PostgreSQL tests
  `TestPostgreSQLRepayment_FullCommandSettlementCompletionAndRecovery` and
  `TestPostgreSQLCollections_ReconciledSettlementTriggersRecovery` run after
  explicit Deny is published for the debtor and exact credit product. They
  verify legitimate repayment and reconciliation, original financial
  identity, no duplicate exposure adjustment on replay, and profile-level
  authorization. The Financial Core responses are simulated, not live.

## Implementation trace

- P2-01 / P2-02 / P2-03 / P2-10 / 14.3: `pkg/core/usecase/businesspartnermembershipuc/`, PostgreSQL `businesspartnermembershiprp`, REST `businesspartnerrs`; tables `business_partner_membership_eligibilities`, `business_partner_memberships`, `credit_owners`, `admin_command_receipts`.
- P2-04 / P2-05: `pkg/core/usecase/agreementuc/{owner_capacity,guarantee}.go`, `pkg/core/purchasegate/organizational_guarantee.go`, `creditaccountrp/guarantee.go`, request/decision/contract guarded origination; tables `business_partners`, `agreements`, `business_partner_memberships`, `credit_accounts`, `contracts`.
- P2-06 / 14.4: `pkg/core/model/{credit_account,credit_owner,credit_owner_obligations}.go`, `creditaccountrp/{query,product_query,shared_credit}.go`, `creditownerrp/query.go`; tables `credit_accounts`, `customer_credit_enrollments`, `credit_owners`, `repayment_batches`.
- P2-07 / P2-08 / P2-09: `pkg/core/usecase/customercredituc/{credit_request,shared_credit,get_summary,all_credits}.go`, `creditallocationrp/repo.go`, `policymanagementuc/evidence.go` and REST `customercreditrs`; tables `credit_requests`, `decisions`, `decision_reasons`.
- 14.1 / 14.2: `pkg/core/commandreceipt`, `commandreceiptrp`, use cases `creditallocationuc` and `financingplanuc`; `admin_command_receipts`, `credit_eligibility_entries`, `credit_group_memberships`, `financing_plans`, `financing_plan_versions`.
- Baseline and permission verification: `pkg/adapter/db/postgres/migrationsrp/{000_schema.sql,settler.go}`, `pkg/adapter/db/postgres/invariants/`. Swagger JSON/YAML/Go regenerated. Existing gateway forwarding already included `Idempotency-Key`; no routing or deployment action was necessary.

Full `make test-all` passed in the final isolated verification run (no failures):
3,287 passed plus 1 skipped in the normal phase; 3,510 passed plus 5
skipped in the integration phase. Counts overlap across phases. The
normal and integration runs skipped `TestGenerateAgreementVisualPersianPDF`;
integration also skipped `TestGotenbergIntegration_PersianMultiPage`,
`TestGotenbergIntegration_RejectsExternalResourceFetch` and
`TestGotenbergIntegration_Timeout`. Gotenberg was not running. The fifth
integration skip was opt-in `TestPostgreSQLPhase2CreditReadLoad`, which
passed separately with the documented load report.

Within the Phase 2 remediation scope, all ten findings (P2-01 through P2-10)
and supplemental findings 14.1 through 14.4 are implemented and verified
against the test evidence above; no product decision remains outstanding.
This does not constitute a production release or the subsequent independent
acceptance review. No commit, push, migration or Phase 3 review was performed.
