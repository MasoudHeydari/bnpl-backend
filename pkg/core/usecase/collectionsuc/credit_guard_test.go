package collectionsuc_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"

	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections"
	collectionsv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v1"
	collectionsv3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v3"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	sha256fingerprint "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/fingerprint/sha256"
	metricsnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/metrics/noop"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/collectionsuc"
	"github.com/parstis/bnpl-backend/test/support/managedpolicyfixture"
)

func newCollectionsUseCase(
	t *testing.T,
	pool *mock.Pool,
	customerProfile *mock.CustomerProfile,
	installment *mock.Installment,
	decision *mock.Decision,
	defaultEpisode *mock.DefaultEpisode,
	customerRestriction *mock.CustomerRestriction,
	collectionsCase *mock.CollectionsCase,
	outbox *mock.Outbox,
	clk *mock.Clock,
) *collectionsuc.UseCase {
	t.Helper()

	uc, err := collectionsuc.New(
		pool,
		customerProfile,
		installment,
		decision,
		defaultEpisode,
		customerRestriction,
		collectionsCase,
		outbox,
		clk,
		mock.NewIdentifierGenerator(t),
		sha256fingerprint.New(),
		metricsnoop.New(),
		"bnpl.audit.events.v1",
		10,
		testPolicies(),
		mock.NewSharedCredit(t),
		managedPolicyFixture(t, clk),
	)
	require.NoError(t, err)

	return uc
}

// managedPolicyFixture satisfies the mandatory Runtime requirement with an
// explicit fixture. These tests resolve only compiled (non-UUID) identities,
// which go through the use case's explicit legacy registry.
func managedPolicyFixture(t *testing.T, clk *mock.Clock) *policymanagementuc.Runtime {
	t.Helper()

	clk.EXPECT().BusinessLocation().Return(time.UTC).Maybe()

	return managedpolicyfixture.NewRuntime(t, clk)
}

func TestAssertNewCreditAllowed_LiveDefaultDoesNotMutateCollections(t *testing.T) {
	t.Parallel()

	pool := mock.NewPool(t)
	tx := mock.NewTx(t)
	clk := mock.NewClock(t)
	customerProfile := mock.NewCustomerProfile(t)
	installment := mock.NewInstallment(t)
	decision := mock.NewDecision(t)
	defaultEpisode := mock.NewDefaultEpisode(t)
	customerRestriction := mock.NewCustomerRestriction(t)
	collectionsCase := mock.NewCollectionsCase(t)
	outbox := mock.NewOutbox(t)

	customerID := model.CustomerID(uuid.New())
	contractID := model.ContractID(uuid.New())
	installmentID := model.InstallmentID(uuid.New())
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)

	restrictionTx := mock.NewCustomerRestrictionTxQueryer(t)
	customerRestriction.EXPECT().Tx(tx).Return(restrictionTx).Once()
	restrictionTx.EXPECT().
		ListActiveForCreditOwner(testifymock.Anything, customerID).
		Return(nil, nil).
		Once()

	episodeTx := mock.NewDefaultEpisodeTxQueryer(t)
	defaultEpisode.EXPECT().Tx(tx).Return(episodeTx).Once()
	episodeTx.EXPECT().
		HasActiveForCreditOwner(testifymock.Anything, customerID).
		Return(false, nil).
		Once()
	episodeTx.EXPECT().
		GetActiveByCustomerID(testifymock.Anything, customerID).
		Return(model.DefaultEpisode{}, cerr.ResourceNotFound(errors.New("none"))).
		Once()

	obligation := repo.CollectionsObligation{
		Installment: model.Installment{
			ID:                          installmentID,
			ContractID:                  &contractID,
			CustomerID:                  customerID,
			DueAt:                       now.Add(-72 * time.Hour),
			GracePeriodDays:             1,
			CollectionsPolicyID:         "collections_default",
			CollectionsPolicyVersion:    "v1",
			CollectionsDefaultAfterDays: 0,
			Status:                      model.OverdueInstallmentStatus,
		},
		HasUnresolvedPayment: false,
	}
	installmentTx := mock.NewInstallmentTxQueryer(t)
	installment.EXPECT().Tx(tx).Return(installmentTx).Once()
	installmentTx.EXPECT().
		ListCollectionsObligationsByCustomerID(testifymock.Anything, customerID).
		Return([]repo.CollectionsObligation{obligation}, nil).
		Once()

	// Decision / episode / restriction create paths must not be touched.
	decision.AssertNotCalled(t, "Tx", testifymock.Anything)
	collectionsCase.AssertNotCalled(t, "Tx", testifymock.Anything)
	outbox.AssertNotCalled(t, "Tx", testifymock.Anything)

	uc := newCollectionsUseCase(
		t,
		pool,
		customerProfile,
		installment,
		decision,
		defaultEpisode,
		customerRestriction,
		collectionsCase,
		outbox,
		clk,
	)

	err := uc.AssertNewCreditAllowed(context.Background(), tx, customerID, now)
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
}

func TestAssertNewCreditAllowed_DueBlocksWithoutDefault(t *testing.T) {
	t.Parallel()

	pool := mock.NewPool(t)
	tx := mock.NewTx(t)
	clk := mock.NewClock(t)
	customerProfile := mock.NewCustomerProfile(t)
	installment := mock.NewInstallment(t)
	decision := mock.NewDecision(t)
	defaultEpisode := mock.NewDefaultEpisode(t)
	customerRestriction := mock.NewCustomerRestriction(t)
	collectionsCase := mock.NewCollectionsCase(t)
	outbox := mock.NewOutbox(t)

	customerID := model.CustomerID(uuid.New())
	contractID := model.ContractID(uuid.New())
	installmentID := model.InstallmentID(uuid.New())
	loc := time.UTC
	dueAt := time.Date(2026, 11, 1, 12, 0, 0, 0, loc)
	now := dueAt.Add(2 * time.Hour) // due, still inside grace for v3

	restrictionTx := mock.NewCustomerRestrictionTxQueryer(t)
	customerRestriction.EXPECT().Tx(tx).Return(restrictionTx).Once()
	restrictionTx.EXPECT().
		ListActiveForCreditOwner(testifymock.Anything, customerID).
		Return(nil, nil).
		Once()

	episodeTx := mock.NewDefaultEpisodeTxQueryer(t)
	defaultEpisode.EXPECT().Tx(tx).Return(episodeTx).Once()
	episodeTx.EXPECT().
		HasActiveForCreditOwner(testifymock.Anything, customerID).
		Return(false, nil).
		Once()
	episodeTx.EXPECT().
		GetActiveByCustomerID(testifymock.Anything, customerID).
		Return(model.DefaultEpisode{}, cerr.ResourceNotFound(errors.New("none"))).
		Once()

	installmentTx := mock.NewInstallmentTxQueryer(t)
	installment.EXPECT().Tx(tx).Return(installmentTx).Once()
	installmentTx.EXPECT().
		ListCollectionsObligationsByCustomerID(testifymock.Anything, customerID).
		Return([]repo.CollectionsObligation{{
			Installment: model.Installment{
				ID:                          installmentID,
				ContractID:                  &contractID,
				CustomerID:                  customerID,
				DueAt:                       dueAt,
				GracePeriodDays:             4,
				CollectionsPolicyID:         "collections_default",
				CollectionsPolicyVersion:    "v3",
				CollectionsDefaultAfterDays: 90,
				Status:                      model.DueInstallmentStatus,
			},
			HasUnresolvedPayment: false,
		}}, nil).
		Once()

	uc, err := collectionsuc.New(
		pool,
		customerProfile,
		installment,
		decision,
		defaultEpisode,
		customerRestriction,
		collectionsCase,
		outbox,
		clk,
		mock.NewIdentifierGenerator(t),
		sha256fingerprint.New(),
		metricsnoop.New(),
		"bnpl.audit.events.v1",
		10,
		v3Policies(loc),
		mock.NewSharedCredit(t),
		managedPolicyFixture(t, clk),
	)
	require.NoError(t, err)

	err = uc.AssertNewCreditAllowed(context.Background(), tx, customerID, now)
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
}

func TestAssessBatchOutcomeLabel(t *testing.T) {
	t.Parallel()

	require.Equal(t, "success", collectionsuc.AssessBatchOutcomeLabel(0, 0))
	require.Equal(t, "success", collectionsuc.AssessBatchOutcomeLabel(3, 0))
	require.Equal(t, "partial_failure", collectionsuc.AssessBatchOutcomeLabel(3, 1))
	require.Equal(t, "failure", collectionsuc.AssessBatchOutcomeLabel(2, 2))
}

func testPolicies() *collections.Registry {
	r, _ := collections.NewRegistry(collectionsv1.New())
	return r
}

func v3Policies(loc *time.Location) *collections.Registry {
	r, _ := collections.NewRegistry(collectionsv3.New(loc), collectionsv1.New())
	return r
}

func TestNew_RequiresManagedPolicyRuntime(t *testing.T) {
	t.Parallel()

	construct := func(runtime *policymanagementuc.Runtime) (*collectionsuc.UseCase, error) {
		return collectionsuc.New(
			mock.NewPool(t),
			mock.NewCustomerProfile(t),
			mock.NewInstallment(t),
			mock.NewDecision(t),
			mock.NewDefaultEpisode(t),
			mock.NewCustomerRestriction(t),
			mock.NewCollectionsCase(t),
			mock.NewOutbox(t),
			mock.NewClock(t),
			mock.NewIdentifierGenerator(t),
			sha256fingerprint.New(),
			metricsnoop.New(),
			"bnpl.audit.events.v1",
			10,
			testPolicies(),
			mock.NewSharedCredit(t),
			runtime,
		)
	}

	_, err := construct(nil)
	require.ErrorContains(t, err, "managed policy runtime is required")
	_, err = construct(&policymanagementuc.Runtime{})
	require.ErrorContains(t, err, "managed policy runtime is required")
}
