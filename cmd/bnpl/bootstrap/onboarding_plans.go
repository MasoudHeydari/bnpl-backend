package bootstrap

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantonboardingdraftrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

// SelectMerchantOnboardingPlans handles explicit selection of published plans;
// an HTTP caller cannot invoke the internal singleton auto-selection mode.
func (a *App) SelectMerchantOnboardingPlans(ctx context.Context, draftID model.MerchantOnboardingDraftID, commandID uuid.UUID, versions []model.FinancingPlanVersionID) (merchantparticipationuc.OnboardingPlanSelectionOutput, error) {
	if len(versions) == 0 {
		return merchantparticipationuc.OnboardingPlanSelectionOutput{}, cerr.InvalidArgument(model.ErrInvalidOnboardingDraft)
	}

	return a.selectMerchantOnboardingPlans(ctx, draftID, commandID, versions)
}

func (a *App) selectMerchantOnboardingPlans(ctx context.Context, draftID model.MerchantOnboardingDraftID, commandID uuid.UUID, versions []model.FinancingPlanVersionID) (merchantparticipationuc.OnboardingPlanSelectionOutput, error) {
	const op = "bootstrap.App.selectMerchantOnboardingPlans"
	drafts := a.UseCases.DevelopmentOnboardingDrafts
	if drafts == nil || a.UseCases.Agreement == nil {
		return merchantparticipationuc.OnboardingPlanSelectionOutput{}, cerr.ResourceNotFound(fmt.Errorf("%s: point onboarding is unavailable", op))
	}

	return drafts.SelectOnboardingPlans(ctx, a.onboardingPlanSources(), draftID, commandID, versions)
}

func (a *App) onboardingPlanSources() merchantparticipationuc.OnboardingPlanSources {
	return merchantparticipationuc.OnboardingPlanSources{
		PointEligibilityRepositories: merchantparticipationuc.PointEligibilityRepositories{Profiles: a.Repos.MerchantProfile, Points: merchantacceptancepointrp.New(), Plans: a.Repos.FinancingPlan},
		Policies:                     a.UseCases.DevelopmentPointAnnexPolicies,
		RequireMaster:                a.UseCases.Agreement.RequireGoverningOnboardingMaster,
		ReadSnapshot:                 merchantonboardingdraftrp.ReadWizardSnapshotTx,
	}
}
