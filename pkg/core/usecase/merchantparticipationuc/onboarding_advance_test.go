package merchantparticipationuc

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

func TestAdvanceApplicationStopsWithoutConsentAndDoesNotInventPlan(t *testing.T) {
	t.Parallel()
	owner := model.ExternalMerchantID{1}
	master := model.AgreementID{1}
	profile := model.MerchantProfileID{1}
	point := model.MerchantAcceptancePointID{1}
	grant := repo.OnboardingWizardEligibility{PlanID: model.FinancingPlanID{1}, PlanVersionID: model.FinancingPlanVersionID{1}, Current: true, Status: model.ApprovedEligibilityStatus, Revision: 2}
	source := OnboardingAdvanceSources{EnsureAnnex: func(context.Context, agreementuc.EnsureOnboardingAnnexInput) (agreementuc.Output, error) {
		t.Fatal("ambiguous plan or waiting consent cannot issue an Annex")
		return agreementuc.Output{}, nil
	}}
	facts := OnboardingWizardStatus{Draft: &repo.OnboardingWizardDraft{ID: model.MerchantOnboardingDraftID{1}, Sealed: true}, Profile: &repo.OnboardingWizardProfile{ID: profile}, Master: &OnboardingWizardDocument{ID: master}, Points: []OnboardingWizardPoint{{ID: point, Selected: true, Eligibility: []repo.OnboardingWizardEligibility{grant, {PlanID: model.FinancingPlanID{2}, PlanVersionID: model.FinancingPlanVersionID{2}, Current: true, Status: model.ApprovedEligibilityStatus, Revision: 1}}}}}
	for stage, want := range map[string]string{"master_acceptance": "master_consent", "annex_acceptance": "annex_consent", "eligibility_pending": "eligibility_approval", "annex_issuance_pending": "plan_selection"} {
		facts.CurrentStage = stage
		wait, err := runOnboardingStage(t.Context(), source, owner, permission.AuthContext{}, facts)
		require.NoError(t, err)
		require.Equal(t, want, wait)
	}
	facts.CurrentStage = "annex_issuance_pending"
	facts.Points[0].Eligibility = facts.Points[0].Eligibility[:1]
	calls := 0
	source.EnsureAnnex = func(_ context.Context, in agreementuc.EnsureOnboardingAnnexInput) (agreementuc.Output, error) {
		calls++
		require.Equal(t, owner, in.MerchantID)
		require.Equal(t, master, in.MasterID)
		require.Equal(t, profile, in.Scope.MerchantProfileID)
		require.Equal(t, point, in.Scope.AcceptancePointID)
		require.Equal(t, grant.PlanVersionID, in.Scope.PlanVersionID)
		require.Equal(t, grant.Revision, in.ApprovalRevision)
		return agreementuc.Output{}, nil
	}
	wait, err := runOnboardingStage(t.Context(), source, owner, permission.AuthContext{}, facts)
	require.NoError(t, err)
	require.Empty(t, wait)
	require.Equal(t, 1, calls)
}
