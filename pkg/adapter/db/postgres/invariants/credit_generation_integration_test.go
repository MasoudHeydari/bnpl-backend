//go:build development && integration

package invariants

import (
	"context"
	"testing"
	"time"

	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditaccountrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditownerrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func seedPeriodFixture(t *testing.T, f *fixture) (uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID) {
	t.Helper()
	owner, customer, partner, approval := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	f.exec(t, `INSERT INTO credit_owners(id,national_code) VALUES($1,'7149036318')`, owner)
	f.exec(
		t,
		`INSERT INTO customer_profiles(id,external_subject_id,external_customer_id,credit_owner_id,jurisdiction,status)
 VALUES($1,$2,$3,$4,'IR','active')`,
		customer,
		uuid.New(),
		uuid.New(),
		owner,
	)
	f.exec(t, `INSERT INTO business_partners(id,external_organization_id,display_name,status) VALUES($1,$2,'Phase two test partner','active')`, partner, uuid.New())
	f.exec(
		t,
		`INSERT INTO decisions(id,type,target_type,target_id,outcome,reason_codes,policy_id,policy_version,jurisdiction,actor_type,decided_at,idempotency_key,idempotency_fingerprint)
 VALUES($1,'eligibility','credit_owner',$2,'approved',ARRAY['MEMBERSHIP_ELIGIBILITY_APPROVED'],'business-partner-membership','v1','IR','system',now(),$3,$4)`,
		approval,
		owner,
		uuid.NewString(),
		"sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	)
	f.exec(
		t,
		`INSERT INTO business_partner_membership_eligibilities(decision_id,business_partner_id,credit_owner_id) VALUES($1,$2,$3)`,
		approval,
		partner,
		owner,
	)
	return owner, customer, partner, approval
}
func periodDecision(t *testing.T, f *fixture, kind, targetType, outcome, reason string, target, prior uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	f.exec(
		t,
		`INSERT INTO decisions(id,type,target_type,target_id,outcome,reason_codes,policy_id,policy_version,jurisdiction,actor_type,decided_at,idempotency_key,idempotency_fingerprint,prior_decision_id)
 VALUES($1,$2,$3,$4,$5,ARRAY[$6]::text[],'business-partner-membership','v1','IR','system',now(),$7,$8,$9)`,
		id,
		kind,
		targetType,
		target,
		outcome,
		reason,
		uuid.NewString(),
		"sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		prior,
	)
	return id
}

func activateTestPeriod(t *testing.T, f *fixture, owner, partner, approval uuid.UUID) uuid.UUID {
	t.Helper()
	membership := uuid.New()
	decision := periodDecision(
		t,
		f,
		"credit_scope",
		"credit_owner",
		"approved",
		"CREDIT_SCOPE_TRANSFERRED_TO_ORGANIZATIONAL",
		owner,
		approval,
	)
	tx, e := f.pool.Begin(f.ctx)
	require.NoError(t, e)
	defer requirePeriodRollback(t, f.ctx, tx)
	_, e = tx.Exec(
		f.ctx,
		`INSERT INTO business_partner_memberships(id,business_partner_id,credit_owner_id,eligibility_decision_id,status,last_decision_id) VALUES($1,$2,$3,$4,'active',$5)`,
		membership,
		partner,
		owner,
		approval,
		decision,
	)
	require.NoError(t, e)
	_, e = tx.Exec(f.ctx, `UPDATE credit_owners SET credit_scope='organizational',open_membership_id=$2 WHERE id=$1`, owner, membership)
	require.NoError(t, e)
	require.NoError(t, tx.Commit(f.ctx))
	return membership
}
func TestCreditAccountPeriodsKeepHistoricalIdentity(t *testing.T) {
	f := newFixture(t, true)
	owner, customer, partner, approval := seedPeriodFixture(t, f)
	ca := creditaccountrp.New()
	current := func() (model.CreditAccount, error) {
		var a model.CreditAccount
		e := f.pool.Conn(f.ctx, func(ctx context.Context, c repo.Conn) error {
			var err error
			a, err = ca.Conn(c).GetByCustomerIDCurrencyAndKind(ctx, model.CustomerID(customer), model.IRRCurrency, model.PayInInstallmentsCreditKind)
			return err
		})
		return a, e
	}
	insert := func(limit int) uuid.UUID {
		var id uuid.UUID
		e := f.pool.Pool.QueryRow(f.ctx, `INSERT INTO credit_accounts(customer_id,currency,status,effective_from,limit_amount_minor)
    VALUES($1,'IRR','active',now(),$2) RETURNING id`, customer, limit).Scan(&id)
		require.NoError(t, e)
		return id
	}
	personal := insert(100)
	a, e := current()
	require.NoError(t, e)
	require.Equal(t, personal, a.ID.UUID())
	require.Equal(t, model.PersonalCreditScope, a.Scope)
	require.EqualValues(t, 1, a.ScopeGeneration)
	require.Nil(t, a.MembershipID)

	membership := activateTestPeriod(
		t,
		f,
		owner,
		partner,
		approval,
	)
	_, e = current()
	require.True(t, cerr.IsCode(e, cerr.CodeResourceNotFound), "%v", e)
	org := insert(300)
	require.NotEqual(t, personal, org)
	a, e = current()
	require.NoError(t, e)
	require.Equal(t, org, a.ID.UUID())
	require.Equal(t, model.OrganizationalCreditScope, a.Scope)
	require.EqualValues(t, 2, a.ScopeGeneration)
	require.NotNil(t, a.MembershipID)
	require.Equal(t, membership, a.MembershipID.UUID())

	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, c repo.Conn) error {
		old, err := ca.Conn(c).GetByID(ctx, model.CreditAccountID(personal))
		require.NoError(t, err)
		require.Equal(t, model.PersonalCreditScope, old.Scope)
		require.EqualValues(t, 100, old.LimitAmountMinor)
		return nil
	}))
	var prior uuid.UUID
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT last_decision_id FROM business_partner_memberships WHERE id=$1`, membership).Scan(&prior))
	decision := periodDecision(
		t,
		f,
		"membership",
		"business_partner_membership",
		"approved",
		"MEMBERSHIP_TERMINATED",
		membership,
		prior,
	)
	tx, e := f.pool.Begin(f.ctx)
	require.NoError(t, e)
	defer requirePeriodRollback(t, f.ctx, tx)
	_, e = tx.Exec(f.ctx, `UPDATE business_partner_memberships SET status='terminated',terminated_at=now(),last_decision_id=$2 WHERE id=$1`, membership, decision)
	require.NoError(t, e)
	_, e = tx.Exec(f.ctx, `UPDATE credit_owners SET credit_scope='personal',open_membership_id=NULL WHERE id=$1`, owner)
	require.NoError(t, e)
	require.NoError(t, tx.Commit(f.ctx))
	_, e = current()
	require.True(t, cerr.IsCode(e, cerr.CodeResourceNotFound), "%v", e)
	renewed := insert(350)
	require.NotEqual(t, personal, renewed)
	require.NotEqual(t, org, renewed)
	a, e = current()
	require.NoError(t, e)
	require.Equal(t, renewed, a.ID.UUID())
	require.EqualValues(t, 3, a.ScopeGeneration)
	require.EqualValues(t, 350, a.LimitAmountMinor)
}

func TestCreditOwnerFenceReadsCommittedMembershipState(t *testing.T) {
	f := newFixture(t, true)
	owner, customer, partner, approval := seedPeriodFixture(t, f)
	membership := activateTestPeriod(
		t,
		f,
		owner,
		partner,
		approval,
	)
	var prior uuid.UUID
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT last_decision_id FROM business_partner_memberships WHERE id=$1`, membership).Scan(&prior))
	decision := periodDecision(
		t,
		f,
		"restriction",
		"business_partner_membership",
		"restricted",
		"MEMBERSHIP_SUSPENDED",
		membership,
		prior,
	)
	writer, e := f.pool.Begin(f.ctx)
	require.NoError(t, e)
	defer requirePeriodRollback(t, f.ctx, writer)
	_, e = writer.Exec(f.ctx, `SELECT id FROM credit_owners WHERE id=$1 FOR UPDATE`, owner)
	require.NoError(t, e)
	_, e = writer.Exec(f.ctx, `UPDATE business_partner_memberships SET status='suspended',suspended_at=now(),last_decision_id=$2 WHERE id=$1`, membership, decision)
	require.NoError(t, e)
	type result struct {
		state model.CreditOwnerCreditState
		err   error
	}
	out := make(chan result, 1)
	store := creditownerrp.New()
	go func() {
		var state model.CreditOwnerCreditState
		err := f.pool.Conn(f.ctx, func(ctx context.Context, c repo.Conn) error {
			return c.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				var inner error
				state, inner = store.Tx(tx).LockCreditStateByCustomer(ctx, model.CustomerID(customer))
				return inner
			})
		})
		out <- result{state, err}
	}()
	require.Eventually(t, func() bool {
		var waiting bool
		err := f.pool.Pool.QueryRow(f.ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
    WHERE wait_event_type='Lock' AND query LIKE '%FOR UPDATE OF co%')`).Scan(&waiting)
		return err == nil && waiting
	}, 3*time.Second, 10*time.Millisecond)
	require.NoError(t, writer.Commit(f.ctx))
	res := <-out
	require.NoError(t, res.err)
	require.NotNil(t, res.state.OpenMembershipStatus)
	require.Equal(t, model.SuspendedBusinessPartnerMembershipStatus, *res.state.OpenMembershipStatus)
	require.EqualValues(t, 2, res.state.ScopeGeneration)
}

func TestCreditOwnerObligationsIncludeUnresolvedRepaymentBatch(t *testing.T) {
	f := newFixture(t, true)
	owner, customer, _, _ := seedPeriodFixture(t, f)
	store := creditownerrp.New()
	obligations := func() model.CreditOwnerObligations {
		var result model.CreditOwnerObligations
		e := f.pool.Conn(f.ctx, func(ctx context.Context, c repo.Conn) error {
			return c.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				q := store.Tx(tx)
				if _, err := q.LockCreditState(ctx, model.CreditOwnerID(owner)); err != nil {
					return err
				}

				var err error
				result, err = q.CountOpenObligations(ctx, model.CreditOwnerID(owner))
				return err
			})
		})
		require.NoError(t, e)
		return result
	}
	require.False(t, obligations().HasOpen())
	batch := uuid.New()
	f.exec(t, `INSERT INTO repayment_batches(id,customer_id,external_customer_id,idempotency_key,snapshot,currency,total_amount_minor,status,created_at,updated_at,create_request,create_fingerprint)
 SELECT $1,id,external_customer_id,'scope-fence-test','{}'::jsonb,'IRR',100,'manual_review',now(),now(),'{}','sha256:'||repeat('a',64) FROM customer_profiles WHERE id=$2`, batch, customer)
	result := obligations()
	require.EqualValues(t, 1, result.OpenRepaymentBatches)
	require.True(t, result.HasOpen())
	f.exec(t, `UPDATE repayment_batches SET status='failed' WHERE id=$1`, batch)
	require.False(t, obligations().HasOpen())
}

func requirePeriodRollback(t *testing.T, ctx context.Context, tx pgx.Tx) {
	t.Helper()
	err := tx.Rollback(ctx)
	if err != nil && !errors.Is(err, pgx.ErrTxClosed) {
		t.Errorf("rollback period test fixture: %v", err)
	}
}
