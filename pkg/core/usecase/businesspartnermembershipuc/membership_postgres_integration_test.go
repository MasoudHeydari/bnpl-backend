//go:build development && integration

package businesspartnermembershipuc_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/businesspartnermembershiprp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/businesspartnerrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditownerrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/decisionrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/identityorg"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartnermembershipuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartneruc"
)

type pgMembershipFixture struct {
	ctx          context.Context
	pool         *postgres.Pool
	second       *postgres.Pool
	memberships  *businesspartnermembershiprp.Repo
	uc           *businesspartnermembershipuc.UseCase
	other        *businesspartnermembershipuc.UseCase
	validator    *noopPartnerValidator
	actor        uuid.UUID
	partner      model.BusinessPartnerID
	otherPartner model.BusinessPartnerID
	owner        model.CreditOwnerID
	otherOwner   model.CreditOwnerID
	now          time.Time
}

func newPGMembershipFixture(t *testing.T) pgMembershipFixture {
	t.Helper()
	dsn := os.Getenv("COLLECTIONS_TEST_DATABASE_URL")
	require.NotEmpty(t, dsn, "COLLECTIONS_TEST_DATABASE_URL must point to a disposable database")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	schema := "membership_it_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	newPool := func() *postgres.Pool {
		cfg, err := pgxpool.ParseConfig(dsn)
		require.NoError(t, err)
		cfg.ConnConfig.RuntimeParams["search_path"] = schema
		cfg.MaxConns = 3
		pool, err := postgres.NewPool(ctx, cfg)
		require.NoError(t, err)
		t.Cleanup(func() { _ = pool.Close() })
		return pool
	}
	pool := newPool()
	_, err := pool.Exec(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, cleanupErr := pool.Exec(context.WithoutCancel(ctx), "DROP SCHEMA "+schema+" CASCADE")
		if cleanupErr != nil {
			t.Errorf("drop membership test schema: %v", cleanupErr)
		}
	})
	ddl, err := os.ReadFile("../../../adapter/db/postgres/migrationsrp/000_schema.sql")
	require.NoError(t, err)
	sql := strings.SplitN(string(ddl), "-- MANAGED DATABASE PERMISSIONS: canonical initial grants (pre-release)", 2)[0]
	sql = strings.NewReplacer(
		"SET search_path TO bnpl;",
		"SET search_path TO "+schema+";",
		"bnpl.",
		schema+".",
		"SET search_path = bnpl, pg_temp",
		"SET search_path = "+schema+", pg_temp",
		"pg_catalog, bnpl",
		"pg_catalog, "+schema,
	).Replace(sql)
	_, err = pool.Exec(ctx, sql)
	require.NoError(t, err)

	now := time.Date(
		2026,
		12,
		8,
		12,
		0,
		0,
		0,
		time.UTC,
	)
	part, secondPart := model.BusinessPartnerID(uuid.New()), model.BusinessPartnerID(uuid.New())
	owner, otherOwner := model.CreditOwnerID(uuid.New()), model.CreditOwnerID(uuid.New())
	_, err = pool.Exec(
		ctx,
		`INSERT INTO business_partners(id,external_organization_id,display_name,status)
VALUES ($1,$2,'A','active'),($3,$4,'B','active')`,
		part,
		uuid.New(),
		secondPart,
		uuid.New(),
	)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO credit_owners(id,national_code) VALUES ($1,'1000000011'),($2,'1000000012')`, owner, otherOwner)
	require.NoError(t, err)
	membershipRepo := businesspartnermembershiprp.New()
	validator := &noopPartnerValidator{}
	newUC := func(p repo.Pool) *businesspartnermembershipuc.UseCase {
		uc, err := businesspartnermembershipuc.New(
			p,
			businesspartnerrp.New(),
			membershipRepo,
			creditownerrp.New(),
			decisionrp.New(),
			validator,
			commandreceiptrp.New(),
			adapterclock.NewFixed(now, time.UTC),
		)
		require.NoError(t, err)
		return uc
	}
	second := newPool()
	return pgMembershipFixture{ctx: ctx, pool: pool, second: second, uc: newUC(pool), other: newUC(second), memberships: membershipRepo, validator: validator, actor: uuid.New(), partner: part, otherPartner: secondPart, owner: owner, otherOwner: otherOwner, now: now}
}

func (f pgMembershipFixture) approve(t *testing.T, partner model.BusinessPartnerID, owner model.CreditOwnerID) model.DecisionID {
	t.Helper()
	out, err := f.uc.ApproveEligibility(f.ctx, businesspartnermembershipuc.ApproveEligibilityInput{BusinessPartnerID: partner, CreditOwnerID: owner, CommandID: uuid.New(), ActorID: f.actor})
	require.NoError(t, err)
	require.NotNil(t, out.Decision)
	return out.Decision.ID
}
func (f pgMembershipFixture) submitInput(id model.DecisionID) businesspartnermembershipuc.SubmitInput {
	return businesspartnermembershipuc.SubmitInput{BusinessPartnerID: f.partner, CreditOwnerID: f.owner, EligibilityDecisionID: id, CommandID: uuid.New(), ActorID: f.actor}
}
func (f pgMembershipFixture) memberInput(id model.BusinessPartnerMembershipID) businesspartnermembershipuc.MembershipInput {
	return businesspartnermembershipuc.MembershipInput{BusinessPartnerID: f.partner, MembershipID: id, CommandID: uuid.New(), ActorID: f.actor}
}
func (f pgMembershipFixture) read(t *testing.T, id model.BusinessPartnerMembershipID) model.BusinessPartnerMembership {
	t.Helper()
	var result model.BusinessPartnerMembership
	err := f.pool.Conn(f.ctx, func(ctx context.Context, c repo.Conn) error {
		var err error
		result, err = f.memberships.Conn(c).GetByID(ctx, id)
		return err
	})
	require.NoError(t, err)
	return result
}

func TestPostgreSQLMembership_EffectiveApprovalAndRepeatConsumption(t *testing.T) {
	f := newPGMembershipFixture(t)
	eligibility := f.approve(t, f.partner, f.owner)
	wrongPartner := f.submitInput(eligibility)
	wrongPartner.BusinessPartnerID = f.otherPartner
	_, err := f.uc.Submit(f.ctx, wrongPartner)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	wrongOwner := f.submitInput(eligibility)
	wrongOwner.CreditOwnerID = f.otherOwner
	_, err = f.uc.Submit(f.ctx, wrongOwner)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	_, err = f.uc.Submit(f.ctx, f.submitInput(model.DecisionID(uuid.New())))
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	type outcome struct {
		input  businesspartnermembershipuc.SubmitInput
		result businesspartnermembershipuc.Output
		err    error
	}
	result := make(chan outcome, 2)
	start := make(chan struct{})
	for _, uc := range []*businesspartnermembershipuc.UseCase{f.uc, f.other} {
		input := f.submitInput(eligibility)
		go func() {
			<-start
			out, err := uc.Submit(f.ctx, input)
			result <- outcome{input, out, err}
		}()
	}

	close(start)
	a, b := <-result, <-result
	if a.err != nil {
		a, b = b, a
	}

	require.NoError(t, a.err)
	require.True(t, cerr.IsCode(b.err, cerr.CodeConflict), "%v", b.err)

	activated, err := f.uc.Activate(f.ctx, f.memberInput(a.result.Membership.ID))
	require.NoError(t, err)
	require.Equal(t, model.ActiveBusinessPartnerMembershipStatus, activated.Membership.Status)
	closed, err := f.uc.Terminate(f.ctx, f.memberInput(a.result.Membership.ID))
	require.NoError(t, err)
	require.Equal(t, model.TerminatedBusinessPartnerMembershipStatus, closed.Membership.Status)
	again, err := f.uc.Submit(f.ctx, a.input)
	require.NoError(t, err)
	require.True(t, again.Replayed)
	require.Equal(t, a.result.Membership, again.Membership)
	_, err = f.uc.Submit(f.ctx, f.submitInput(eligibility))
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
}

func TestPostgreSQLMembership_TerminationRestoresServerStateAndDoesNotReplayMutation(t *testing.T) {
	f := newPGMembershipFixture(t)
	approved := f.approve(t, f.partner, f.owner)
	state, err := f.uc.Submit(f.ctx, f.submitInput(approved))
	require.NoError(t, err)
	_, err = f.uc.Activate(f.ctx, f.memberInput(state.Membership.ID))
	require.NoError(t, err)
	request := f.memberInput(state.Membership.ID)
	requested, err := f.uc.RequestTermination(f.ctx, request)
	require.NoError(t, err)
	require.NotNil(t, requested.Decision)
	require.NotNil(t, requested.Membership.TerminationPriorStatus)
	require.Equal(t, model.ActiveBusinessPartnerMembershipStatus, *requested.Membership.TerminationPriorStatus)
	canceled, err := f.uc.CancelTermination(f.ctx, f.memberInput(state.Membership.ID))
	require.NoError(t, err)
	require.True(t, canceled.Membership.PurchaseAllowed())
	require.NotNil(t, canceled.Decision)
	require.Nil(t, canceled.Membership.TerminationRequestedAt)
	require.Nil(t, canceled.Membership.TerminationPriorStatus)

	replayed, err := f.other.RequestTermination(f.ctx, request)
	require.NoError(t, err)
	require.True(t, replayed.Replayed)
	require.Equal(t, model.PendingTerminationBusinessPartnerMembershipStatus, replayed.Membership.Status)
	require.True(t, f.read(t, state.Membership.ID).PurchaseAllowed())

	suspended, err := f.uc.Suspend(f.ctx, f.memberInput(state.Membership.ID))
	require.NoError(t, err)
	requested, err = f.uc.RequestTermination(f.ctx, f.memberInput(state.Membership.ID))
	require.NoError(t, err)
	require.Nil(t, requested.Decision)
	canceled, err = f.uc.CancelTermination(f.ctx, f.memberInput(state.Membership.ID))
	require.NoError(t, err)
	require.Equal(t, model.SuspendedBusinessPartnerMembershipStatus, canceled.Membership.Status)
	require.Equal(t, suspended.Membership.SuspendedAt, canceled.Membership.SuspendedAt)
	require.False(t, canceled.Membership.PurchaseAllowed())
	require.Nil(t, canceled.Membership.TerminationPriorStatus)
}

func TestPostgreSQLMembership_TransferReceiptAndLocalValidation(t *testing.T) {
	f := newPGMembershipFixture(t)
	input := businesspartnermembershipuc.TransferInput{BusinessPartnerID: f.partner, CreditOwnerID: f.owner, EligibilityDecisionID: f.approve(t, f.partner, f.owner), CommandID: uuid.New(), ActorID: f.actor}
	f.validator.localErr = cerr.Conflict(fmt.Errorf("guarantee no longer valid"))
	_, err := f.uc.Transfer(f.ctx, input)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	f.validator.localErr = nil
	original, err := f.uc.Transfer(f.ctx, input)
	require.NoError(t, err)
	_, err = f.uc.Terminate(f.ctx, f.memberInput(original.Membership.ID))
	require.NoError(t, err)
	newMembership, err := f.uc.Submit(f.ctx, f.submitInput(f.approve(t, f.partner, f.owner)))
	require.NoError(t, err)
	require.NotEqual(t, original.Membership.ID, newMembership.Membership.ID)
	f.validator.externalErr = fmt.Errorf("identity temporarily unavailable")
	f.validator.localErr = fmt.Errorf("local validation temporarily unavailable")
	replayed, err := f.other.Transfer(f.ctx, input)
	require.NoError(t, err)
	require.True(t, replayed.Replayed)
	require.Equal(t, original.Membership, replayed.Membership)
	conflict := input
	conflict.ActorID = uuid.New()
	_, err = f.other.Transfer(f.ctx, conflict)
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict), "%v", err)
}

func TestPostgreSQLMembership_ReciprocalFenceAtCommit(t *testing.T) {
	f := newPGMembershipFixture(t)
	eligible := f.approve(t, f.partner, f.owner)
	err := f.pool.Conn(f.ctx, func(ctx context.Context, c repo.Conn) error {
		return c.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			_, err := f.memberships.Tx(tx).Insert(
				ctx,
				f.partner,
				f.owner,
				model.PendingBusinessPartnerMembershipStatus,
				eligible,
				&eligible,
				f.now,
				f.now,
			)
			return err
		})
	})
	require.ErrorContains(t, err, "credit owner and open membership must identify each other")
	valid, err := f.uc.Submit(f.ctx, f.submitInput(eligible))
	require.NoError(t, err, "rejected standalone row did not consume eligibility")
	closed, err := f.uc.Terminate(f.ctx, f.memberInput(valid.Membership.ID))
	require.NoError(t, err)
	require.Equal(t, model.TerminatedBusinessPartnerMembershipStatus, closed.Membership.Status)
}

type simulatedIdentityAdmission struct {
	*businesspartneruc.UseCase
	admitted chan struct{}
}

func (v simulatedIdentityAdmission) ValidatePartnerForCredit(_ context.Context, id model.BusinessPartnerID) (model.BusinessPartner, error) {
	close(v.admitted)
	return model.BusinessPartner{ID: id, Status: model.ActiveBusinessPartnerStatus}, nil
}

type identityPortNotCalled struct{ identityorg.OrganizationClient }

func TestPostgreSQLMembership_RevalidatesPartnerAfterWaitingForDeactivation(t *testing.T) {
	f := newPGMembershipFixture(t)
	pending, err := f.uc.Submit(f.ctx, f.submitInput(f.approve(t, f.partner, f.owner)))
	require.NoError(t, err)
	partRepo := businesspartnerrp.New()
	clk := adapterclock.NewFixed(f.now, time.UTC)
	actualLocalValidator, err := businesspartneruc.New(
		f.second,
		partRepo,
		identityPortNotCalled{},
		businesspartneruc.RequireGuarantee{},
		clk,
	)
	require.NoError(t, err)
	probe := simulatedIdentityAdmission{UseCase: actualLocalValidator, admitted: make(chan struct{})}
	activator, err := businesspartnermembershipuc.New(
		f.second,
		partRepo,
		f.memberships,
		creditownerrp.New(),
		decisionrp.New(),
		probe,
		commandreceiptrp.New(),
		clk,
	)
	require.NoError(t, err)

	deactivator, err := f.pool.Begin(f.ctx)
	require.NoError(t, err)
	defer func() {
		err := deactivator.Rollback(context.Background())
		if err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			t.Errorf("rollback membership fixture: %v", err)
		}
	}()
	var holderPID int32
	require.NoError(t, deactivator.QueryRow(f.ctx, `SELECT pg_backend_pid()`).Scan(&holderPID))
	_, err = deactivator.Exec(f.ctx, `UPDATE business_partners SET status='suspended' WHERE id=$1`, f.partner)
	require.NoError(t, err)

	terminal := make(chan error, 1)
	go func() {
		_, err := activator.Activate(f.ctx, f.memberInput(pending.Membership.ID))
		terminal <- err
	}()

	select {
	case <-probe.admitted:

	case <-f.ctx.Done():
		t.Fatal("external admission did not complete")
	}

	require.Eventually(
		t,
		func() bool {
			var blocked bool
			err := f.pool.Pool.QueryRow(f.ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE $1::integer=ANY(pg_blocking_pids(pid)))`, holderPID).Scan(&blocked)
			return err == nil && blocked
		},
		5*time.Second,
		10*time.Millisecond,
		"activation must wait for the in-flight partner mutation",
	)
	require.NoError(t, deactivator.Commit(f.ctx))
	select {
	case err := <-terminal:
		require.ErrorIs(t, err, purchasegate.ErrGuaranteeMembershipRestricted)

	case <-f.ctx.Done():
		t.Fatal("activation did not complete after the partner fence was released")
	}

	require.Equal(t, model.PendingBusinessPartnerMembershipStatus, f.read(t, pending.Membership.ID).Status)
}
