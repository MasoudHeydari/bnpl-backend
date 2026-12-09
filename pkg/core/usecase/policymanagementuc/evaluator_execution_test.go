package policymanagementuc_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutdecisionallocationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financingplanrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/businessrule"
	configured "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections"
	collectionsv3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v3"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
	"github.com/parstis/bnpl-backend/test/support/managedpolicyfixture"
)

type evaluatorTx struct{ repo.Tx }

type doubledLateFee struct{ collections.ManagedPolicy }

func (p doubledLateFee) LateFee(principal uint64) uint64 {
	return 2 * p.ManagedPolicy.LateFee(principal)
}

func TestManagedCollectionsExecutesExactCurrentAndHistoricalAlgorithms(t *testing.T) {
	t.Parallel()
	now := time.Date(
		2026,
		12,
		8,
		0,
		0,
		0,
		0,
		time.UTC,
	)
	oldFamily := collectionsv3.Family()
	newFamily := oldFamily
	newFamily.EvaluatorVersion = "generation-2"
	newFamily.Factory = dynamicpolicy.Factory[collections.ManagedPolicy](func(ref policy.Ref, raw json.RawMessage, loc *time.Location) (collections.ManagedPolicy, error) {
		p, err := collectionsv3.NewConfigured(ref, loc, raw)
		if err != nil {
			return nil, err
		}

		return doubledLateFee{p}, nil
	})
	registry, err := dynamicpolicy.NewRegistryWithHistorical([]dynamicpolicy.Family{newFamily}, []dynamicpolicy.Family{oldFamily})
	require.NoError(t, err)
	store := managedpolicyfixture.NewStore()
	r, err := policymanagementuc.NewRuntime(
		store,
		registry,
		adapterclock.NewFixed(now, time.UTC),
		checkoutdecisionallocationrp.New(),
		financingplanrp.New(),
	)
	require.NoError(t, err)
	old := managedpolicyfixture.Candidate{
		PolicyID: uuid.NewString(), Version: "1", Family: oldFamily.Code,
		ValidFrom: now.Add(-time.Hour), Priority: 1, Scope: "global", SubjectID: "*",
		SchemaVersion: 1, EvaluatorVersion: oldFamily.EvaluatorVersion,
		Configuration: json.RawMessage(`{"default_after_days":90,"late_fee_rate_numerator":100}`),
	}
	require.NoError(t, store.Add(old))

	tx := evaluatorTx{}
	ctx := context.Background()
	selected, err := r.CurrentCollections(ctx, tx, time.UTC)
	require.NoError(t, err)
	require.Equal(t, old.PolicyID, selected.ID())
	require.EqualValues(t, 100, selected.LateFee(100_000), "an old assignment still in effect uses its original algorithm")

	latest := old
	latest.PolicyID = uuid.NewString()
	latest.Priority = 2
	latest.EvaluatorVersion = newFamily.EvaluatorVersion
	require.NoError(t, store.Add(latest))
	selected, err = r.CurrentCollections(ctx, tx, time.UTC)
	require.NoError(t, err)
	require.Equal(t, latest.PolicyID, selected.ID())
	require.EqualValues(t, 200, selected.LateFee(100_000), "same configuration with new algorithm on a fresh decision")

	historical, err := r.CollectionsTerms(
		ctx,
		tx,
		old.PolicyID,
		old.Version,
		time.UTC,
	)
	require.NoError(t, err)
	require.Equal(t, old.PolicyID, historical.ID())
	require.EqualValues(t, 100, historical.LateFee(100_000), "historical financial calculation uses the original version")
	// A repeated lookup also exercises immutable version caching without
	// replacing the pinned evaluator with the current one.
	historical, err = r.CollectionsTerms(
		ctx,
		tx,
		old.PolicyID,
		old.Version,
		time.UTC,
	)
	require.NoError(t, err)
	require.EqualValues(t, 100, historical.LateFee(100_000))

	unknown := old
	unknown.PolicyID = uuid.NewString()
	unknown.EvaluatorVersion = "future-unsupported"
	require.NoError(t, store.Add(unknown))
	_, err = r.CollectionsTerms(
		ctx,
		tx,
		unknown.PolicyID,
		unknown.Version,
		time.UTC,
	)
	require.ErrorIs(t, err, dynamicpolicy.ErrEvaluatorUnavailable)
	_, err = r.CurrentCollections(ctx, tx, time.UTC)
	require.Error(t, err, "unsupported active generation is not silently discarded")
}

type frozenAllocationStore struct {
	repo.CheckoutDecisionAllocation
	allocation model.CheckoutDecisionAllocation
}

func (s frozenAllocationStore) Tx(repo.Tx) repo.CheckoutDecisionAllocationTxQueryer {
	return frozenAllocationReader{allocation: s.allocation}
}

type frozenAllocationReader struct {
	repo.CheckoutDecisionAllocationTxQueryer
	allocation model.CheckoutDecisionAllocation
}

func (s frozenAllocationReader) GetByDecisionID(_ context.Context, id model.DecisionID) (model.CheckoutDecisionAllocation, error) {
	return s.allocation, nil
}

type frozenPlanStore struct {
	repo.FinancingPlan
	reader frozenPlanReader
}

func (s frozenPlanStore) Tx(repo.Tx) repo.FinancingPlanTxQueryer { return s.reader }

type frozenPlanReader struct {
	repo.FinancingPlanTxQueryer
	version model.FinancingPlanVersion
	wantID  model.FinancingPlanVersionID
	t       *testing.T
}

func (s frozenPlanReader) GetVersion(_ context.Context, id model.FinancingPlanID, versionID model.FinancingPlanVersionID) (model.FinancingPlanVersion, error) {
	require.Equal(s.t, s.version.PlanID, id)
	require.Equal(s.t, s.wantID, versionID)
	return s.version, nil
}

func TestManagedCheckoutHistoryUsesExactPublishedFinancingPlanVersion(t *testing.T) {
	t.Parallel()
	now := time.Date(
		2026,
		12,
		8,
		0,
		0,
		0,
		0,
		time.UTC,
	)
	f := configured.Family()
	registry, err := dynamicpolicy.NewRegistry(f)
	require.NoError(t, err)
	store := managedpolicyfixture.NewStore()
	policyID := uuid.NewString()
	require.NoError(t, store.Add(managedpolicyfixture.Candidate{
		PolicyID: policyID, Version: "1", Family: f.Code,
		ValidFrom: now.Add(-time.Hour), Scope: "global", SubjectID: "*",
		SchemaVersion: f.SchemaVersion, EvaluatorVersion: f.EvaluatorVersion,
		Configuration: json.RawMessage(`{"credit_kind":"pay_in_installments","financing_plan_codes":["historical_plan"],"decision_ttl_seconds":600,"initial_payment_window_seconds":600,"max_financed_amount_minor":100000,"grace_period_days":4,"reminder_lead_days":3}`),
	}))
	decision := model.Decision{ID: model.DecisionID(uuid.New()), PolicyID: policyID, PolicyVersion: "1"}
	allocation := model.CheckoutDecisionAllocation{
		DecisionID: decision.ID, CreditKind: model.PayInInstallmentsCreditKind, InstallmentCount: 6,
		FinancingPlanID:        model.FinancingPlanID(uuid.New()),
		FinancingPlanVersionID: model.FinancingPlanVersionID(uuid.New()),
		FinancingPlanCode:      "historical_plan", InitialPaymentRequired: true,
		BusinessRuleID:      businessrule.PayDifferenceUpfrontRuleID,
		BusinessRuleVersion: businessrule.PayDifferenceUpfrontRuleVersion,
	}
	version := model.FinancingPlanVersion{
		ID: allocation.FinancingPlanVersionID, PlanID: allocation.FinancingPlanID,
		Version: 2, InstallmentCount: allocation.InstallmentCount, PublishedAt: &now,
		InitialPaymentRequired: allocation.InitialPaymentRequired,
	}
	reader := frozenPlanReader{version: version, wantID: version.ID, t: t}
	r, err := policymanagementuc.NewRuntime(
		store,
		registry,
		adapterclock.NewFixed(now, time.UTC),
		frozenAllocationStore{allocation: allocation},
		frozenPlanStore{reader: reader},
	)
	require.NoError(t, err)
	got, err := r.HistoricalCheckoutForDecision(context.Background(), evaluatorTx{}, nil, decision)
	require.NoError(t, err)
	require.Equal(t, policy.Ref{ID: policyID, Version: "1"}, got.Ref())
	require.Equal(t, 6, got.Terms().InstallmentCount)
	require.Equal(t, model.FinancingPlanPresentation{
		Code: "historical_plan", Version: 2, InstallmentCount: 6, InitialPaymentRequired: true,
	}, got.Terms().FinancingPlan)
	require.EqualValues(t, 4, got.Terms().Repayment.GracePeriodDays)
	financed := got.EvaluateFinancing(checkout.FinancingInput{
		CreditAccount:        model.CreditAccount{LimitAmountMinor: 120_000},
		RequestedAmountMinor: 150_000,
		Eligibility:          checkout.EligibilityResult{Outcome: model.ApprovedDecisionOutcome},
	})
	require.Equal(t, model.ConditionalDecisionOutcome, financed.Outcome)
	require.EqualValues(t, 100_000, financed.FinancedAmountMinor, "the financed principal, not the gross amount, is capped")
	require.EqualValues(t, 50_000, financed.UpfrontAmountMinor)

	fullAllocation := allocation
	fullAllocation.BusinessRuleID, fullAllocation.BusinessRuleVersion = businessrule.Active().ID(), businessrule.Active().Version()
	r, err = policymanagementuc.NewRuntime(
		store,
		registry,
		adapterclock.NewFixed(now, time.UTC),
		frozenAllocationStore{allocation: fullAllocation},
		frozenPlanStore{reader: reader},
	)
	require.NoError(t, err)
	got, err = r.HistoricalCheckoutForDecision(context.Background(), evaluatorTx{}, nil, decision)
	require.NoError(t, err)
	full := got.EvaluateFinancing(checkout.FinancingInput{
		CreditAccount:        model.CreditAccount{LimitAmountMinor: 200_000},
		RequestedAmountMinor: 150_000,
		Eligibility:          checkout.EligibilityResult{Outcome: model.ApprovedDecisionOutcome},
	})
	require.Equal(t, model.DeniedDecisionOutcome, full.Outcome, "the launch rule is not silently made more permissive")

	reader.version.ID = model.FinancingPlanVersionID(uuid.New())
	r, err = policymanagementuc.NewRuntime(
		store,
		registry,
		adapterclock.NewFixed(now, time.UTC),
		frozenAllocationStore{allocation: allocation},
		frozenPlanStore{reader: reader},
	)
	require.NoError(t, err)
	_, err = r.HistoricalCheckoutForDecision(context.Background(), evaluatorTx{}, nil, decision)
	require.ErrorContains(t, err, "version does not match the persisted freeze")
}
