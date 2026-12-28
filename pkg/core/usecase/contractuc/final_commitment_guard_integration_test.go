//go:build development && integration

package contractuc

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/agreementrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/businesspartnermembershiprp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/businesspartnerrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditaccountrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditownerrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/customerrestrictionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/decisionrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartnermembershipuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartneruc"
)

// commitmentState measures durable financial state independently of the
// use case return values. This boundary prepares, but never submits to FC.
type commitmentState struct {
	Contracts, Attempts, Exposure, Claims, Outbox int
}

func (f *finalCommitmentFixture) commitmentState(t *testing.T) commitmentState {
	t.Helper()

	var got commitmentState
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `
SELECT (SELECT count(*) FROM contracts),
       (SELECT count(*) FROM payment_attempts),
       (SELECT coalesce(sum(exposure_amount_minor),0) FROM credit_accounts),
       (SELECT count(*) FROM credit_owner_checkout_claims),
       (SELECT count(*) FROM integration_outbox)`).Scan(
		&got.Contracts, &got.Attempts, &got.Exposure, &got.Claims, &got.Outbox,
	))

	return got
}

func (f *finalCommitmentFixture) requireOwnerUnlocked(t *testing.T) {
	t.Helper()

	tx, err := f.pool.Begin(f.ctx)
	require.NoError(t, err)
	defer func() { require.NoError(t, tx.Rollback(f.ctx)) }()
	var owner uuid.UUID
	require.NoError(t, tx.QueryRow(f.ctx, `
SELECT o.id FROM credit_owners o JOIN customer_profiles p ON p.credit_owner_id=o.id
WHERE p.id=$1 FOR UPDATE OF o NOWAIT`, f.customer).Scan(&owner))
	require.NotEqual(t, uuid.Nil, owner)
}

func requireCommitmentConflict(t *testing.T, err error, message string) {
	t.Helper()

	var appErr *cerr.Error
	require.ErrorAs(t, err, &appErr)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	require.Equal(t, cerr.MessageKey(message), appErr.MessageKey)
}

func TestPostgreSQLFinalCheckoutCommitmentRejectsLiveCollectionsDebt(t *testing.T) {
	for _, tc := range []struct {
		name    string
		due     time.Duration
		elapsed time.Duration
	}{
		{name: "due_at_after_offer", due: time.Minute, elapsed: time.Minute},
		// This is an intentionally stale pre-existing approved allocation:
		// an already-overdue obligation must fail at the final guard.
		{name: "overdue_at_final_commitment", due: -4 * 24 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFinalCommitmentFixture(t)
			now := time.Now().UTC().Truncate(time.Microsecond)
			location, err := time.LoadLocation("Asia/Tehran")
			require.NoError(t, err)
			f.exec(t, "UPDATE installments SET due_at=$2 WHERE id=$1", f.installment, now.Add(tc.due))
			input := f.offer(t, model.PayInInstallmentsCreditKind, now)
			before := f.commitmentState(t)
			uc, fc := f.checkout(t, adapterclock.NewFixed(now.Add(tc.elapsed), location))
			ctx := trace.WithCorrelationID(trace.WithTraceID(f.ctx, "trace-collections-debt"), "corr-collections-debt")

			_, err = uc.PrepareCheckoutContract(ctx, input)
			requireCommitmentConflict(t, err, "error.collections_new_credit_usage_restricted")
			require.Equal(t, before, f.commitmentState(t))
			require.Zero(t, f.countNewContracts(t, input.DecisionID))
			require.Empty(t, fc.Calls)
			f.requireOwnerUnlocked(t)
		})
	}
}

func TestPostgreSQLFinalCheckoutCommitmentRechecksCommittedRestriction(t *testing.T) {
	f := newFinalCommitmentFixture(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	input := f.offer(t, model.PayInInstallmentsCreditKind, now)
	uc, fc := f.checkout(t, adapterclock.NewFixed(now, time.UTC))
	ctx := trace.WithCorrelationID(trace.WithTraceID(f.ctx, "trace-restriction"), "corr-restriction")
	decision := model.DecisionID(uuid.New())
	f.exec(t, `
INSERT INTO decisions(id,type,target_type,target_id,outcome,reason_codes,policy_id,policy_version,jurisdiction,actor_type,decided_at)
VALUES($1,'restriction','customer_profile',$2,'restricted',ARRAY['ADMINISTRATIVE_HOLD'],'collections_default','v3','IR','system',$3)`,
		decision, f.customer, now)
	before := f.commitmentState(t)

	// A restriction is applied with the same production repository and person
	// lock. Wait for the real Contract transaction to reach that lock, then
	// commit the newly active restriction before allowing it to proceed.
	writerReady, release := make(chan int, 1), make(chan struct{})
	writerDone := make(chan error, 1)
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	restriction := model.CustomerRestrictionID(uuid.New())
	go func() {
		writerDone <- f.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				sharedQ := creditaccountrp.NewSharedCredit().Tx(tx)
				if _, err := sharedQ.LockOwnerByCustomer(ctx, model.CustomerID(f.customer)); err != nil {
					return err
				}
				restrictionQ := customerrestrictionrp.New().Tx(tx)
				_, err := restrictionQ.Create(ctx, repo.CreateCustomerRestriction{
					ID: restriction, CustomerID: model.CustomerID(f.customer),
					RestrictionType:   model.NewCreditUsageCustomerRestrictionType,
					Reason:            model.AdministrativeHoldCustomerRestrictionReason,
					OpeningDecisionID: decision, AppliedAt: now, CreatedAt: now, UpdatedAt: now,
				})
				if err != nil {
					return err
				}
				var pid int
				if err := postgres.MustTx(tx).QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
					return err
				}
				writerReady <- pid
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			})
		})
	}()
	var pid int
	select {
	case pid = <-writerReady:
	case err := <-writerDone:
		t.Fatalf("restriction writer did not reach barrier: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	done := make(chan error, 1)
	go func() {
		_, err := uc.PrepareCheckoutContract(ctx, input)
		done <- err
	}()
	require.Eventually(t, func() bool {
		var waiting bool
		err := f.pool.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity
WHERE $1=ANY(pg_blocking_pids(pid)) AND query LIKE '%credit_owners%FOR UPDATE%')`, pid).Scan(&waiting)
		return err == nil && waiting
	}, time.Second, 10*time.Millisecond)
	close(release)
	require.NoError(t, <-writerDone)
	requireCommitmentConflict(t, <-done, "error.collections_new_credit_usage_restricted")
	require.Zero(t, f.countNewContracts(t, input.DecisionID))
	require.Equal(t, before, f.commitmentState(t))
	require.Empty(t, fc.Calls)
	f.requireOwnerUnlocked(t)
}

func TestPostgreSQLFinalCheckoutCommitmentIndependentOwners(t *testing.T) {
	f := newFinalCommitmentFixture(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	uc, fc := f.checkout(t, adapterclock.NewFixed(now, time.UTC))
	other, otherOwner, otherAccount, otherSubject := uuid.New(), uuid.New(), uuid.New(), model.ExternalSubjectID(uuid.New())
	f.exec(t, "INSERT INTO credit_owners(id,national_code) VALUES($1,'9999999999')", otherOwner)
	f.exec(t, `INSERT INTO customer_profiles(id,external_subject_id,external_customer_id,credit_owner_id,jurisdiction,status)
VALUES($1,$2,$3,$4,'IR','active')`, other, otherSubject, uuid.New(), otherOwner)
	f.exec(t, `INSERT INTO credit_accounts(id,customer_id,currency,credit_kind,status,effective_from,limit_amount_minor)
VALUES($1,$2,'IRR','pay_in_installments','active',$3,120)`, otherAccount, other, now.Add(-time.Hour))
	first := f.offer(t, model.PayInInstallmentsCreditKind, now)
	second := f.offerFor(t, other, otherSubject, model.PayInInstallmentsCreditKind, now)
	ctx := trace.WithCorrelationID(trace.WithTraceID(f.ctx, "trace-independent"), "corr-independent")
	writer, err := f.pool.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = writer.Rollback(context.WithoutCancel(ctx)) }()
	var pid int
	require.NoError(t, writer.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid))
	var owner uuid.UUID
	require.NoError(t, writer.QueryRow(ctx, `
SELECT o.id FROM credit_owners o JOIN customer_profiles p ON p.credit_owner_id=o.id
WHERE p.id=$1 FOR UPDATE OF o`, f.customer).Scan(&owner))
	firstDone := make(chan error, 1)
	go func() {
		_, err := uc.PrepareCheckoutContract(ctx, first)
		firstDone <- err
	}()
	require.Eventually(t, func() bool {
		var waiting bool
		err := f.pool.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity
WHERE $1=ANY(pg_blocking_pids(pid)) AND query LIKE '%credit_owners%FOR UPDATE%')`, pid).Scan(&waiting)
		return err == nil && waiting
	}, time.Second, 10*time.Millisecond)
	// While the first owner is observably locked, the other legal person
	// must independently commit. Use a bounded context, not a sleep.
	otherCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	secondOut, err := uc.PrepareCheckoutContract(otherCtx, second)
	require.NoError(t, err)
	require.Equal(t, CreateContractResultCreated, secondOut.Result)
	require.Equal(t, 1, f.countNewContracts(t, second.DecisionID))
	require.NoError(t, writer.Rollback(ctx))
	require.NoError(t, <-firstDone)
	require.Equal(t, 1, f.countNewContracts(t, first.DecisionID))
	require.Empty(t, fc.Calls)
	state := f.commitmentState(t)
	require.Equal(t, 3, state.Contracts)
	require.Equal(t, 2, state.Attempts)
	require.Equal(t, 100, state.Exposure)
}

func TestPostgreSQLFinalCheckoutCommitmentRechecksPendingMembership(t *testing.T) {
	f := newFinalCommitmentFixture(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	clk := adapterclock.NewFixed(now, time.UTC)
	input := f.offer(t, model.PayInInstallmentsCreditKind, now)
	uc, fc := f.checkout(t, clk)
	ctx := trace.WithCorrelationID(trace.WithTraceID(f.ctx, "trace-membership"), "corr-membership")

	partner := model.BusinessPartnerID(uuid.New())
	approval := model.DecisionID(uuid.New())
	var owner model.CreditOwnerID
	require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT credit_owner_id FROM customer_profiles WHERE id=$1", f.customer).Scan(&owner))
	f.exec(t, "INSERT INTO business_partners(id,external_organization_id,display_name,status) VALUES($1,$2,'Sponsor','active')", partner, uuid.New())
	f.exec(t, `
INSERT INTO decisions(id,type,target_type,target_id,outcome,reason_codes,policy_id,policy_version,jurisdiction,actor_type,decided_at)
VALUES($1,'eligibility','credit_owner',$2,'approved',ARRAY['MEMBERSHIP_ELIGIBILITY_APPROVED'],'business-partner-membership','v1','IR','system',$3)`,
		approval, owner, now)
	f.exec(t, "INSERT INTO business_partner_membership_eligibilities(decision_id,business_partner_id,credit_owner_id) VALUES($1,$2,$3)", approval, partner, owner)
	guarantees, err := agreementuc.NewGuaranteeValidator(f.pool, agreementrp.New(), creditaccountrp.NewGuaranteeRepo(), clk)
	require.NoError(t, err)
	identity := mock.NewOrganizationClient(t)
	partners, err := businesspartneruc.New(f.pool, businesspartnerrp.New(), identity, guarantees, clk)
	require.NoError(t, err)
	membership, err := businesspartnermembershipuc.New(
		f.pool,
		businesspartnerrp.New(),
		businesspartnermembershiprp.New(),
		creditownerrp.New(),
		decisionrp.New(),
		partners,
		commandreceiptrp.New(),
		clk,
	)
	require.NoError(t, err)
	before := f.commitmentState(t)

	// Production Submit acquires the owner before the partner. Hold the
	// partner with a distinct physical connection so Submit owns the owner
	// fence, then show Final Commitment actually waits on that same fence.
	writer, err := f.pool.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = writer.Rollback(context.WithoutCancel(ctx)) }()
	var pid int
	require.NoError(t, writer.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid))
	var partnerID uuid.UUID
	require.NoError(t, writer.QueryRow(ctx, "SELECT id FROM business_partners WHERE id=$1 FOR UPDATE", partner).Scan(&partnerID))
	type submitted struct {
		out businesspartnermembershipuc.Output
		err error
	}
	membershipDone := make(chan submitted, 1)
	go func() {
		out, err := membership.Submit(ctx, businesspartnermembershipuc.SubmitInput{
			BusinessPartnerID: partner, CreditOwnerID: owner, EligibilityDecisionID: approval,
			CommandID: uuid.New(), ActorID: uuid.New(),
		})
		membershipDone <- submitted{out, err}
	}()
	var membershipPID int
	require.Eventually(t, func() bool {
		err := f.pool.Pool.QueryRow(ctx, `SELECT pid FROM pg_stat_activity
WHERE $1=ANY(pg_blocking_pids(pid)) AND query LIKE '%business_partners%FOR UPDATE%'`, pid).Scan(&membershipPID)
		return err == nil && membershipPID != pid
	}, time.Second, 10*time.Millisecond)
	done := make(chan error, 1)
	go func() {
		_, err := uc.PrepareCheckoutContract(ctx, input)
		done <- err
	}()
	require.Eventually(t, func() bool {
		var waiting bool
		err := f.pool.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity
WHERE $1=ANY(pg_blocking_pids(pid)) AND query LIKE '%credit_owners%FOR UPDATE%')`, membershipPID).Scan(&waiting)
		return err == nil && waiting
	}, time.Second, 10*time.Millisecond)
	require.NoError(t, writer.Commit(ctx))
	result := <-membershipDone
	require.NoError(t, result.err)
	require.Equal(t, model.PendingBusinessPartnerMembershipStatus, result.out.Membership.Status)
	requireCommitmentConflict(t, <-done, "error.credit_purchase_not_allowed")
	require.Zero(t, f.countNewContracts(t, input.DecisionID))
	require.Equal(t, before, f.commitmentState(t))
	require.Empty(t, fc.Calls)
	require.Empty(t, identity.Calls)
	f.requireOwnerUnlocked(t)
}
