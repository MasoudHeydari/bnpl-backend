package customercredituc_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
	"github.com/parstis/bnpl-backend/test/support/managedpolicyfixture"

	collectionsv2 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v2"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	sha256fingerprint "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/fingerprint/sha256"
	"github.com/parstis/bnpl-backend/pkg/core/external/creditassessment"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	corepolicy "github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit"
	initialcreditlimitv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit/v1"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/customercredituc"
)

func newAssessUseCase(
	t *testing.T,
	client *mock.CreditAssessmentClient,
	pool *mock.Pool,
	runtime *policymanagementuc.Runtime,
) (*customercredituc.UseCase, error) {
	t.Helper()

	return customercredituc.New(
		pool,
		mock.NewCustomerProfile(t),
		mock.NewCreditAccount(t),
		mock.NewDecision(t),
		mock.NewCustomerRestriction(t),
		mock.NewInstallment(t),
		mock.NewDefaultEpisode(t),
		mock.NewOutbox(t),
		adapterclock.NewFixed(assessTestNow, time.UTC),
		sha256fingerprint.New(),
		client,
		mock.NewCustomerSubjectResolver(t),
		"bnpl.audit.events.v1",
		mock.NewIdentifierGenerator(t),
		collectionsv2.New(time.UTC),
		newTestObserver(t),
		noExistingSharedCredit{},
		disabledCreditAllocation{},
		mock.NewLogger(t),
		purchasegate.AllowAll{},
		purchasegate.AllowOrganizationalGuarantee{},
		personalRequestOwners{},
		runtime,
	)
}

var assessTestNow = time.Date(2026, 7, 22, 12, 0, 0, 0, time.UTC)

func managedAssessPolicyFixture(t *testing.T, ref corepolicy.Ref, terms initialcreditlimit.Terms) *policymanagementuc.Runtime {
	t.Helper()

	configuration, err := json.Marshal(initialcreditlimit.Configuration{
		DefaultAmountMinor: terms.DefaultAmountMinor,
		MaxAmountMinor:     terms.MaxAmountMinor,
		ValidDays:          uint(terms.ValidFor / (24 * time.Hour)),
	})
	require.NoError(t, err)

	return managedpolicyfixture.NewRuntime(
		t,
		adapterclock.NewFixed(assessTestNow, time.UTC),
		managedpolicyfixture.WithCandidate(managedpolicyfixture.Candidate{
			Family:        initialcreditlimit.FamilyCode,
			PolicyID:      ref.ID,
			Version:       ref.Version,
			Configuration: configuration,
		}),
	)
}

func TestNew_RequiresManagedPolicyRuntime(t *testing.T) {
	t.Parallel()

	for _, runtime := range []*policymanagementuc.Runtime{nil, {}} {
		_, err := newAssessUseCase(
			t,
			mock.NewCreditAssessmentClient(t),
			mock.NewPool(t),
			runtime,
		)
		require.ErrorContains(t, err, "managed policy runtime is required")
	}
}

func expectAssessConnTx(
	t *testing.T,
	pool *mock.Pool,
	times int,
) {
	t.Helper()

	conn := mock.NewConn(t)
	tx := mock.NewTx(t)

	pool.EXPECT().Conn(testifymock.Anything, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.ConnHandler) error {
			return handler(ctx, conn)
		},
	).Times(times)
	conn.EXPECT().Tx(testifymock.Anything, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.TxHandler) error {
			return handler(ctx, tx)
		},
	).Times(times)
}

func TestAssessInitialLimit_UsesInjectedPolicyRef(t *testing.T) {
	t.Parallel()

	ref := corepolicy.Ref{ID: "distinguishable_policy_id", Version: "v42"}
	terms := initialcreditlimit.Terms{
		DefaultAmountMinor: 1_000,
		MaxAmountMinor:     1_000,
		Currency:           model.IRRCurrency,
		ValidFor:           24 * time.Hour,
	}

	pool := mock.NewPool(t)
	expectAssessConnTx(t, pool, 1)

	client := mock.NewCreditAssessmentClient(t)
	client.EXPECT().FetchSignals(testifymock.Anything, testifymock.Anything).
		Return(creditassessment.FetchSignalsResult{}, nil).Once()

	uc, err := newAssessUseCase(
		t,
		client,
		pool,
		managedAssessPolicyFixture(t, ref, terms),
	)
	require.NoError(t, err)

	result, err := uc.AssessInitialLimit(context.Background(), customercredituc.InitialLimitAssessmentInput{
		CustomerID:         model.CustomerID(uuid.New()),
		ExternalCustomerID: model.ExternalCustomerID(uuid.New()),
		Jurisdiction:       model.IRJurisdiction,
		RequestedAt: time.Date(
			2026,
			7,
			22,
			12,
			0,
			0,
			0,
			time.UTC,
		),
	})
	require.NoError(t, err)
	require.Equal(t, "distinguishable_policy_id", result.PolicyID)
	require.Equal(t, "v42", result.PolicyVersion)
	require.Equal(t, []string{"INITIAL_CREDIT_LIMIT_POLICY_APPROVED"}, result.ReasonCodes)
	require.Equal(t, terms.DefaultAmountMinor, result.AmountMinor)
	require.Equal(t, terms.ValidFor, result.ValidFor)
}

func TestAssessInitialLimit_DeterministicAgainstRealPolicy(t *testing.T) {
	t.Parallel()

	policy := initialcreditlimitv1.New()

	terms := policy.Terms()

	pool := mock.NewPool(t)
	expectAssessConnTx(t, pool, 2)

	client := mock.NewCreditAssessmentClient(t)
	client.EXPECT().FetchSignals(testifymock.Anything, testifymock.Anything).
		Return(creditassessment.FetchSignalsResult{}, nil).Twice()

	uc, err := newAssessUseCase(
		t,
		client,
		pool,
		managedAssessPolicyFixture(t, policy.Ref(), policy.Terms()),
	)
	require.NoError(t, err)

	input := customercredituc.InitialLimitAssessmentInput{
		CustomerID:         model.CustomerID(uuid.New()),
		ExternalCustomerID: model.ExternalCustomerID(uuid.New()),
		Jurisdiction:       model.IRJurisdiction,
		RequestedAt: time.Date(
			2026,
			7,
			22,
			12,
			0,
			0,
			0,
			time.UTC,
		),
	}

	first, err := uc.AssessInitialLimit(context.Background(), input)
	require.NoError(t, err)

	second, err := uc.AssessInitialLimit(context.Background(), input)
	require.NoError(t, err)

	require.Equal(t, first, second)
	require.Equal(t, policy.Ref().ID, first.PolicyID)
	require.Equal(t, policy.Ref().Version, first.PolicyVersion)
	require.Equal(t, terms.DefaultAmountMinor, first.AmountMinor)
	require.Equal(t, terms.Currency, first.Currency)
}

func TestAssessInitialLimit_PropagatesClientError(t *testing.T) {
	t.Parallel()

	policy := initialcreditlimitv1.New()

	pool := mock.NewPool(t)
	expectAssessConnTx(t, pool, 1)

	client := mock.NewCreditAssessmentClient(t)
	client.EXPECT().FetchSignals(testifymock.Anything, testifymock.Anything).
		Return(creditassessment.FetchSignalsResult{}, errors.New("bureau unavailable")).Once()

	uc, err := newAssessUseCase(
		t,
		client,
		pool,
		managedAssessPolicyFixture(t, policy.Ref(), policy.Terms()),
	)
	require.NoError(t, err)

	_, err = uc.AssessInitialLimit(context.Background(), customercredituc.InitialLimitAssessmentInput{
		CustomerID:         model.CustomerID(uuid.New()),
		ExternalCustomerID: model.ExternalCustomerID(uuid.New()),
		Jurisdiction:       model.IRJurisdiction,
		RequestedAt: time.Date(
			2026,
			7,
			22,
			12,
			0,
			0,
			0,
			time.UTC,
		),
	})
	require.Error(t, err)
	require.ErrorContains(t, err, "bureau unavailable")
}
