package merchantparticipationuc

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestOnboardingPlanCatalogTraversesEveryPage(t *testing.T) {
	ctx := t.Context()
	plans := mock.NewFinancingPlanTxQueryer(t)
	first := make([]model.FinancingPlan, onboardingPlanCatalogPageSize)
	for i := range first {
		first[i] = model.FinancingPlan{Code: fmt.Sprintf("plan_%04d", i)}
	}

	last := model.FinancingPlan{Code: "plan_0100"}
	filter := repo.FinancingPlanListFilter{Status: model.ActiveFinancingPlanStatus, CatalogVisibleOnly: true, Limit: onboardingPlanCatalogPageSize}
	plans.EXPECT().List(ctx, filter).Return(first, nil).Once()
	filter.AfterCode = first[len(first)-1].Code
	plans.EXPECT().List(ctx, filter).Return([]model.FinancingPlan{last}, nil).Once()
	got, err := onboardingPlanCatalog(ctx, plans)
	require.NoError(t, err)
	require.Len(t, got, len(first)+1)
	require.Equal(t, last, got[len(got)-1])
}

func TestOnboardingPlanCatalogDoesNotLoopOnInvalidCursor(t *testing.T) {
	ctx := t.Context()
	plans := mock.NewFinancingPlanTxQueryer(t)
	page := make([]model.FinancingPlan, onboardingPlanCatalogPageSize)
	for i := range page {
		page[i] = model.FinancingPlan{Code: fmt.Sprintf("plan_%04d", i)}
	}

	filter := repo.FinancingPlanListFilter{Status: model.ActiveFinancingPlanStatus, CatalogVisibleOnly: true, Limit: onboardingPlanCatalogPageSize}
	plans.EXPECT().List(ctx, filter).Return(page, nil).Once()
	filter.AfterCode = page[len(page)-1].Code
	plans.EXPECT().List(ctx, filter).Return(page, nil).Once()
	_, err := onboardingPlanCatalog(ctx, plans)
	require.Error(t, err)
}

func TestOnboardingWaitDistinguishesNoPlanFromExplicitChoice(t *testing.T) {
	require.Equal(t, "no_eligible_plan", onboardingPlanWait(OnboardingPlanSelectionOutput{}))
	require.Equal(t, "plan_selection", onboardingPlanWait(OnboardingPlanSelectionOutput{Available: []OnboardingPlanOption{{}, {}}}))
	require.Empty(t, onboardingPlanWait(OnboardingPlanSelectionOutput{Selected: []model.PointEligibilityEvent{{}}}))
}
