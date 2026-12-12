//go:build development && integration

package customercredituc

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutdecisionallocationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financingplanrp"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditaccountrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditallocationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditownerrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/customerprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/decisionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/managedpolicyrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/outboxrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	sha256fingerprint "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/fingerprint/sha256"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

type enrollmentDecisionObserver struct{ Observer }

func (enrollmentDecisionObserver) CustomerResolved(context.Context, model.ExternalCustomerID) {}
func (enrollmentDecisionObserver) LimitAssignmentAttempted(context.Context, model.ExternalSubjectID) {
}
func (enrollmentDecisionObserver) LimitAlreadyAssigned(context.Context, model.CustomerID, model.DecisionID) {
}
func (enrollmentDecisionObserver) LimitAssignmentDenied(context.Context, model.CustomerID, model.DecisionID, string) {
}

func (enrollmentDecisionObserver) LimitAssigned(context.Context, model.CustomerID, model.DecisionID) {
}

type enrollmentDecisionIDs struct{}

func (enrollmentDecisionIDs) Generate() string { return uuid.NewString() }

func TestPostgreSQLCreditRequest_ExplicitDenyBlocksNewEnrollmentButPreservesExisting(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	ctx = trace.WithTraceID(ctx, uuid.NewString())
	ctx = trace.WithCorrelationID(ctx, uuid.NewString())
	pool := newCreditRequestTestPool(t, ctx)
	now := time.Now().UTC().Truncate(time.Microsecond)
	expiry := now.Add(time.Hour)
	owner := model.CreditOwnerID(uuid.New())
	entry := uuid.New()
	const nationalCode = "0012345678"
	const kind = model.PayInInstallmentsCreditKind
	const currency = model.IRRCurrency
	accountStore, sharedStore := creditaccountrp.New(), creditaccountrp.NewSharedCredit()
	requests, owners, decisions := creditallocationrp.New(), creditownerrp.New(), decisionrp.New()
	run := func(do func(context.Context, repo.Tx) error) error {
		return pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error { return conn.Tx(ctx, do) })
	}
	_, err := pool.Exec(ctx, "INSERT INTO credit_owners(id,national_code) VALUES($1,$2)", owner.UUID(), nationalCode)
	require.NoError(t, err)
	_, err = pool.Exec(
		ctx,
		"INSERT INTO credit_eligibility_entries(id,national_code,credit_owner_id,created_by,created_at) VALUES($1,$2,$3,'test',$4)",
		entry,
		nationalCode,
		owner.UUID(),
		now,
	)
	require.NoError(t, err)

	type fixtureProfile struct {
		id       model.CustomerID
		subject  model.SubjectID
		external model.ExternalCustomerID
		mobile   string
	}
	profiles := make([]fixtureProfile, 4)
	byMobile := make(map[string]model.ExternalCustomerID)
	for i := range profiles {
		p := fixtureProfile{
			id: model.CustomerID(uuid.New()), subject: model.SubjectID(uuid.New()),
			external: model.ExternalCustomerID(uuid.New()), mobile: fmt.Sprintf("+9891212345%02d", i),
		}
		profiles[i], byMobile[p.mobile] = p, p.external
		_, err = pool.Exec(
			ctx,
			"INSERT INTO customer_profiles(id,external_subject_id,external_customer_id,credit_owner_id,jurisdiction,status) VALUES($1,$2,$3,$4,'IR','active')",
			p.id.UUID(),
			uuid.UUID(p.subject),
			p.external.UUID(),
			owner.UUID(),
		)
		require.NoError(t, err)
	}

	putRule := func(strategy model.CreditAllocationStrategy, version int64, limit uint64) (model.CreditAllocationRule, error) {
		var rule model.CreditAllocationRule
		err := run(func(ctx context.Context, tx repo.Tx) error {
			q := requests.Tx(tx)
			if err := q.LockConfiguration(ctx, true); err != nil {
				return err
			}

			var err error
			rule, err = q.PutRule(ctx, model.CreditAllocationRule{
				Scope: model.IndividualCreditAllocationScope, EligibilityID: &entry, CreditKind: kind,
				Currency: currency, Strategy: strategy, FixedAmountMinor: limit,
				Version: version, CreatedAt: now, CreatedBy: "test",
			})
			return err
		})
		return rule, err
	}

	_, err = putRule(model.FixedLimitCreditAllocationStrategy, 1, 1000)
	require.NoError(t, err)
	var grant model.Decision
	var account model.CreditAccount
	require.NoError(t, run(func(ctx context.Context, tx repo.Tx) error {
		if _, err := owners.Tx(tx).LockCreditState(ctx, owner); err != nil {
			return err
		}

		var err error
		grant, err = decisions.Tx(tx).Create(
			ctx,
			model.CreditLimitDecisionType,
			model.CustomerProfileDecisionTargetType,
			profiles[0].id.UUID(),
			model.LimitSetDecisionOutcome,
			[]string{"FIXED_CREDIT_ALLOCATION_APPROVED"},
			"fixture_existing_limit",
			"v1",
			model.IRJurisdiction,
			model.SystemDecisionActorType,
			nil,
			nil,
			nil,
			nil,
			now,
			now,
			"",
			"",
		)
		if err != nil {
			return err
		}

		account, err = accountStore.Tx(tx).CreateWithLimitForKind(
			ctx,
			profiles[0].id,
			currency,
			kind,
			1000,
			grant.ID,
			now,
			&expiry,
			now,
			now,
		)
		if err != nil {
			return err
		}

		_, err = sharedStore.Tx(tx).EnrollCustomer(
			ctx,
			profiles[1].id,
			account.ID,
			owner,
			now,
		)
		return err
	}))

	// Keep the initial-credit policy effective throughout. The separate allocation
	// rule alone changes from Deny to Allow and controls whether renewal proceeds.
	seedCreditRequestTestInitialPolicy(t, ctx, pool, now)
	clock := adapterclock.NewFixed(now, time.UTC)
	registry, err := dynamicpolicy.NewRegistry(initialcreditlimit.Family())
	require.NoError(t, err)
	runtime, err := policymanagementuc.NewRuntime(
		managedpolicyrp.New(),
		registry,
		clock,
		checkoutdecisionallocationrp.New(),
		financingplanrp.New(),
	)
	require.NoError(t, err)
	gate, err := purchasegate.New(owners)
	require.NoError(t, err)
	uc := UseCase{
		pool: pool, customerProfile: customerprofilerp.New(), creditAccount: accountStore, decision: decisions,
		creditOwners: owners, sharedCredit: sharedStore, creditAllocation: requests, clock: clock,
		managedRuntime: runtime, fingerprintHasher: sha256fingerprint.New(), observer: enrollmentDecisionObserver{},
		purchaseGate: gate, orgGuarantee: purchasegate.AllowOrganizationalGuarantee{},
	}
	resolve := func(_ context.Context, in extcustomer.ResolveByMobileInput) (extcustomer.ResolveByMobileOutput, error) {
		return extcustomer.ResolveByMobileOutput{ExternalCustomerID: byMobile[in.MobileE164], NationalCode: nationalCode, Status: extcustomer.ActiveStatus}, nil
	}

	// This member submitted while v1 was effective. Publish explicit Deny on
	// an independent configuration transaction after the worker claims it,
	// while the worker is in synthetic external identity revalidation.
	var queued model.CreditRequest
	require.NoError(t, run(func(ctx context.Context, tx repo.Tx) error {
		state, err := owners.Tx(tx).LockCreditState(ctx, owner)
		if err != nil {
			return err
		}

		scope, generation, membership := state.CreditRequestScope()
		source := model.NewCreditRequestQueueSource
		p := profiles[2]
		queued, err = requests.Tx(tx).InsertRequest(ctx, model.CreditRequest{
			CreditOwnerID: owner, Scope: scope, ScopeGeneration: generation, MembershipID: membership,
			CustomerID: p.id, ExternalCustomerID: p.external, MobileE164: p.mobile, NationalCode: nationalCode,
			CreditKind: kind, Currency: currency, RequestedAt: now, QueueSource: &source, NextAttemptAt: &now,
		})
		return err
	}))
	type ruleCommit struct {
		rule model.CreditAllocationRule
		err  error
	}
	type workerResult struct {
		value AssignInitialLimitOutput
		err   error
	}
	writerReady := make(chan int, 1)
	writerHolding := make(chan struct{})
	writerDone := make(chan ruleCommit, 1)
	workerDone := make(chan workerResult, 1)
	writerRelease := make(chan struct{})
	var released sync.Once
	release := func() { released.Do(func() { close(writerRelease) }) }
	defer release()

	uc.customerResolver = requestTestResolver(func(ctx context.Context, in extcustomer.ResolveByMobileInput) (extcustomer.ResolveByMobileOutput, error) {
		var status string
		if err := pool.QueryRow(ctx, "SELECT status FROM credit_requests WHERE id=$1", queued.ID.UUID()).Scan(&status); err != nil {
			return extcustomer.ResolveByMobileOutput{}, err
		}

		if status != string(model.ProcessingCreditRequestStatus) {
			return extcustomer.ResolveByMobileOutput{}, fmt.Errorf("expected a committed credit lease before identity recheck")
		}

		go func() {
			var result ruleCommit
			result.err = run(func(ctx context.Context, tx repo.Tx) error {
				q := requests.Tx(tx)
				if err := q.LockConfiguration(ctx, true); err != nil {
					return err
				}

				var err error
				result.rule, err = q.PutRule(ctx, model.CreditAllocationRule{
					Scope: model.IndividualCreditAllocationScope, EligibilityID: &entry, CreditKind: kind, Currency: currency,
					Strategy: model.DenyCreditAllocationStrategy, Version: 2, CreatedAt: now, CreatedBy: "test",
				})
				if err != nil {
					return err
				}

				type backendPID struct {
					PID int `db:"pid"`
				}
				pid, err := postgres.QueryOne[backendPID](ctx, postgres.MustTx(tx), "test writer pid", "SELECT pg_backend_pid() AS pid")
				if err != nil {
					return err
				}

				writerReady <- pid.PID
				close(writerHolding)
				select {
				case <-writerRelease:
					return nil

				case <-ctx.Done():
					return ctx.Err()
				}
			})
			writerDone <- result
		}()
		select {
		case <-writerHolding:
			return resolve(ctx, in)

		case <-ctx.Done():
			return extcustomer.ResolveByMobileOutput{}, ctx.Err()
		}
	})
	go func() {
		out, err := uc.processCreditRequest(ctx, queued.ID)
		workerDone <- workerResult{value: out, err: err}
	}()
	var writerPID int
	select {
	case writerPID = <-writerReady:

	case failed := <-writerDone:
		t.Fatalf("configuration writer failed before holding the fence: %v", failed.err)

	case premature := <-workerDone:
		t.Fatalf("worker didn't wait for the real configuration fence: %+v", premature)

	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	require.Eventually(
		t,
		func() bool {
			var waiting bool
			err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity
			WHERE $1 = ANY(pg_blocking_pids(pid)) AND query LIKE '%credit_allocation_control%FOR SHARE%')`, writerPID).Scan(&waiting)
			return err == nil && waiting
		},
		3*time.Second,
		10*time.Millisecond,
		"worker must wait for the independent writer's real PostgreSQL configuration lock",
	)
	release()
	committed := <-writerDone
	require.NoError(t, committed.err)
	denyRule := committed.rule
	result := <-workerDone
	worker, err := result.value, result.err
	require.NoError(t, err)
	require.Equal(t, AssignInitialLimitResultDenied, worker.Result)
	require.Equal(t, model.CreditRequestAllocationDeniedReason, worker.CreditRequest.ReasonCode)
	require.Equal(t, denyRule.ID.String(), worker.Decision.PolicyID)
	require.Equal(t, "2", worker.Decision.PolicyVersion)

	// A fresh profile gets the same durable denial in the normal authenticated
	// submit flow; a retry returns the exact same request and Decision.
	uc.customerResolver = requestTestResolver(resolve)
	submit := func(p fixtureProfile) AssignInitialLimitOutput {
		out, err := uc.AssignInitialLimit(ctx, AssignInitialLimitInput{SubjectID: p.subject, MobileE164: p.mobile, CreditKind: kind})
		require.NoError(t, err)
		return out
	}
	fresh := submit(profiles[3])
	require.Equal(t, AssignInitialLimitResultDenied, fresh.Result)
	require.Equal(t, model.CreditRequestAllocationDeniedReason, fresh.CreditRequest.ReasonCode)
	replay := submit(profiles[3])
	require.Equal(t, fresh.Decision.ID, replay.Decision.ID)
	require.Equal(t, fresh.CreditRequest.ID, replay.CreditRequest.ID)
	require.False(t, replay.RequestCreated)

	// Both enrolled profiles retain the preexisting grant with no new
	// mutation; the non-originating profile never receives private reasons.
	for i := 0; i < 2; i++ {
		existing := submit(profiles[i])
		require.Equal(t, AssignInitialLimitResultAlreadyAssigned, existing.Result)
		require.Equal(t, grant.ID, existing.Decision.ID)
		require.NotNil(t, existing.CreditLimit)
		require.Equal(t, account.ID, existing.CreditLimit.ID)
		require.Equal(t, profiles[i].id, existing.CreditLimit.CustomerID)
		if i != 0 {
			require.Empty(t, existing.Decision.ReasonCodes)
		}
	}

	// After expiry even the original enrollment does not authorize renewal
	// under the newly effective Deny.
	now = expiry.Add(time.Second)
	uc.clock = adapterclock.NewFixed(now, time.UTC)
	renewal := submit(profiles[0])
	require.Equal(t, AssignInitialLimitResultDenied, renewal.Result)
	require.Equal(t, denyRule.ID.String(), renewal.Decision.PolicyID)
	require.Nil(t, renewal.CreditLimit)

	var enrollments, accounts, amount, version, journals, reasons int
	require.NoError(t, pool.Pool.QueryRow(ctx, "SELECT count(*) FROM customer_credit_enrollments WHERE credit_account_id=$1", account.ID.UUID()).Scan(&enrollments))
	require.Equal(t, 2, enrollments)
	require.NoError(t, pool.Pool.QueryRow(ctx, "SELECT count(*),max(limit_amount_minor),max(version) FROM credit_accounts WHERE credit_owner_id=$1", owner.UUID()).Scan(&accounts, &amount, &version))
	require.Equal(t, 1, accounts)
	require.Equal(t, 1000, amount)
	require.EqualValues(t, account.Version, version)
	require.NoError(t, pool.Pool.QueryRow(ctx, "SELECT count(*) FROM credit_transactions WHERE credit_account_id=$1", account.ID.UUID()).Scan(&journals))
	require.Zero(t, journals)
	require.NoError(t, pool.Pool.QueryRow(
		ctx,
		"SELECT count(*) FROM decision_reasons WHERE decision_id IN ($1,$2,$3) AND rule_code='credit_allocation' AND rule_version='2' AND evidence->>'allocation_rule_id'=$4",
		worker.Decision.ID.UUID(),
		fresh.Decision.ID.UUID(),
		renewal.Decision.ID.UUID(),
		denyRule.ID.String(),
	).Scan(&reasons))
	require.Equal(t, 3, reasons)

	allowedRule, err := putRule(model.FixedLimitCreditAllocationStrategy, 3, 1250)
	require.NoError(t, err)
	uc.outbox, uc.idGenerator, uc.auditDestination = outboxrp.New(), enrollmentDecisionIDs{}, "bnpl.audit.events.v1"
	approved := submit(profiles[0])
	require.Equal(t, AssignInitialLimitResultCreated, approved.Result)
	require.Equal(t, model.ApprovedCreditRequestStatus, approved.CreditRequest.Status)
	require.NotNil(t, approved.CreditLimit)
	require.Equal(t, account.ID, approved.CreditLimit.ID)
	require.EqualValues(t, 1250, approved.CreditLimit.LimitAmountMinor)
	var allowedRequests int
	require.NoError(t, pool.QueryRow(
		ctx,
		"SELECT count(*) FROM credit_requests WHERE id=$1 AND allocation_rule_id=$2 AND decision_id=$3",
		approved.CreditRequest.ID.UUID(),
		allowedRule.ID.UUID(),
		approved.Decision.ID.UUID(),
	).Scan(&allowedRequests))
	require.Equal(t, 1, allowedRequests)
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM credit_transactions WHERE credit_account_id=$1", account.ID.UUID()).Scan(&journals))
	require.Equal(t, 1, journals)
}
