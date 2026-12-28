package bootstrap

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/internal/buildprofile"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantonboardingdraftrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

// AdvanceMerchantOnboardingApplication wires real application stages. No new
// HTTP surface is registered here. The current build-profile boundary remains
// intact until the API exposure decision is complete.
func (a *App) AdvanceMerchantOnboardingApplication(ctx context.Context, draftID model.MerchantOnboardingDraftID) (merchantparticipationuc.OnboardingAdvanceOutput, error) {
	const op = "bootstrap.App.AdvanceMerchantOnboardingApplication"
	drafts := a.UseCases.DevelopmentOnboardingDrafts
	if !buildprofile.IsDevelopment() || drafts == nil || a.UseCases.MerchantAgreement == nil || a.UseCases.Agreement == nil {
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
	sources := merchantparticipationuc.OnboardingAdvanceSources{
		EnsureMaster: func(ctx context.Context, in agreementuc.EnsureOnboardingMasterInput) (agreementuc.Output, error) {
			return agreements.EnsureOnboardingMaster(ctx, merchantonboardingdraftrp.New(), in)
		},
		ActivateMaster: agreements.ActivateOnboardingMaster,
		BindPoint: func(ctx context.Context, id model.MerchantOnboardingDraftID, revision int64) (model.MerchantAcceptancePoint, error) {
			return drafts.BindOnboardingPoint(ctx, a.Repos.MerchantProfile, pointRepo, a.UseCases.Agreement.RequireGoverningOnboardingMaster, id, revision)
		},
		EnsureAnnex: func(ctx context.Context, in agreementuc.EnsureOnboardingAnnexInput) (agreementuc.Output, error) {
			return agreements.EnsureOnboardingAnnex(ctx, annex, in)
		},
		ActivateAnnex: func(ctx context.Context, merchant model.ExternalMerchantID, id model.AgreementID) (agreementuc.Output, error) {
			return agreements.ActivateOnboardingAnnex(ctx, annex, merchant, id)
		},
		ActivatePoint: a.AutoActivateMerchantPoint,
	}
	return reader.AdvanceApplication(ctx, sources, draftID)
}
