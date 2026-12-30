package bootstrap

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantonboardingdraftrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

// AdvanceMerchantOnboardingApplication wires real application stages. No new
// HTTP surface is registered here. The current build-profile boundary remains
// intact until the API exposure decision is complete.
func (a *App) AdvanceMerchantOnboardingApplication(ctx context.Context, draftID model.MerchantOnboardingDraftID) (merchantparticipationuc.OnboardingAdvanceOutput, error) {
	const op = "bootstrap.App.AdvanceMerchantOnboardingApplication"
	drafts := a.UseCases.DevelopmentOnboardingDrafts
	if drafts == nil || a.UseCases.MerchantAgreement == nil || a.UseCases.Agreement == nil {
		return merchantparticipationuc.OnboardingAdvanceOutput{}, cerr.ResourceNotFound(fmt.Errorf("%s: point onboarding is unavailable", op))
	}
	reader, err := merchantparticipationuc.NewOnboardingWizardReader(a.Pool, a.Infrastructure.Clock, merchantonboardingdraftrp.ReadWizardSnapshot)
	if err != nil {
		return merchantparticipationuc.OnboardingAdvanceOutput{}, err
	}
	if a.UseCases.MerchantPaymentLink != nil {
		reader.UsePublicationEvaluator(a.UseCases.MerchantPaymentLink.EvaluatePointPublicationCommercial)
	}
	if source, ok := a.External.CheckoutPaymentClient.(pointSettlementReadinessReader); ok && a.requireNewPointConfirmationSettlement() == nil {
		reader.UseSettlementReadinessEvaluator(source.ReadSettlementDestination)
	}
	pointRepo := merchantacceptancepointrp.New()
	agreements := a.UseCases.MerchantAgreement
	annex := agreementuc.PointAnnexDraftSources{Points: pointRepo, Plans: a.Repos.FinancingPlan, Policies: a.UseCases.DevelopmentPointAnnexPolicies}
	reader.UseAnnexTermsEvaluator(func(ctx context.Context, inputs []agreementuc.EnsureOnboardingAnnexInput) (map[model.AgreementID]bool, map[model.FinancingPlanVersionID]bool, error) {
		return agreements.ReadOnboardingAnnexReusability(ctx, annex, inputs)
	})
	workspace, _ := permission.MerchantWorkspaceFromContext(ctx)
	fence := func(ctx context.Context, tx repo.Tx) error {
		return drafts.RequireApplicationAdvance(ctx, tx, workspace.MerchantID, draftID)
	}
	review := merchantparticipationuc.OnboardingReviewSources{Profiles: a.Repos.MerchantProfile, ReadSnapshot: merchantonboardingdraftrp.ReadWizardSnapshotTx}
	sources := merchantparticipationuc.OnboardingAdvanceSources{
		SelectPlans: a.selectMerchantOnboardingPlans,
		EnsureMaster: func(ctx context.Context, in agreementuc.EnsureOnboardingMasterInput) (agreementuc.Output, error) {
			in.Fence = fence
			return agreements.EnsureOnboardingMaster(ctx, merchantonboardingdraftrp.New(), in)
		},
		ActivateMaster: func(ctx context.Context, merchant model.ExternalMerchantID, id model.AgreementID) (agreementuc.Output, error) {
			return agreements.ActivateOnboardingMaster(ctx, merchant, id, fence)
		},
		BindPoint: func(ctx context.Context, id model.MerchantOnboardingDraftID, revision int64) (model.MerchantAcceptancePoint, error) {
			return drafts.BindOnboardingPoint(ctx, a.Repos.MerchantProfile, pointRepo, a.UseCases.Agreement.RequireGoverningOnboardingMaster, id, revision, fence)
		},
		EnsureAnnex: func(ctx context.Context, in agreementuc.EnsureOnboardingAnnexInput) (agreementuc.Output, error) {
			in.Fence = fence
			return agreements.EnsureOnboardingAnnex(ctx, annex, in)
		},
		ActivateAnnex: func(ctx context.Context, merchant model.ExternalMerchantID, id model.AgreementID) (agreementuc.Output, error) {
			return agreements.ActivateOnboardingAnnex(ctx, annex, merchant, id, fence)
		},
		ActivatePoint: func(ctx context.Context, in merchantparticipationuc.AutoActivatePointInput) (merchantparticipationuc.AutoActivatePointOutput, error) {
			in.ApplicationFence = fence
			return a.AutoActivateMerchantPoint(ctx, in)
		},
		RecordOutcome: func(ctx context.Context, attempt uuid.UUID, id model.MerchantOnboardingDraftID, stage string, cause error) error {
			return drafts.RecordAdvanceOutcome(ctx, review, attempt, id, stage, cause)
		},
	}
	return reader.AdvanceApplication(ctx, sources, draftID)
}

// ReviewMerchantOnboardingApplication handles an actual operator exception
// decision through the same review store and Merchant fence. It is an internal
// application entry point; no new HTTP route is registered here.
func (a *App) ReviewMerchantOnboardingApplication(ctx context.Context, in merchantparticipationuc.ReviewOnboardingApplicationInput) (model.OnboardingApplicationReview, error) {
	const op = "bootstrap.App.ReviewMerchantOnboardingApplication"
	drafts := a.UseCases.DevelopmentOnboardingDrafts
	if drafts == nil {
		return model.OnboardingApplicationReview{}, cerr.ResourceNotFound(fmt.Errorf("%s: point onboarding is unavailable", op))
	}
	return drafts.ReviewApplication(ctx, merchantparticipationuc.OnboardingReviewSources{
		Profiles: a.Repos.MerchantProfile, ReadSnapshot: merchantonboardingdraftrp.ReadWizardSnapshotTx,
		ScheduleDecision: merchantonboardingdraftrp.ScheduleReviewContinuation,
	}, in)
}
