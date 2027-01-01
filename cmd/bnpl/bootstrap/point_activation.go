package bootstrap

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantonboardingdraftrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

// AutoActivateMerchantPoint executes the internal Development onboarding
// command. It never grants legacy Outlet participation or publishes a link.
func (a *App) AutoActivateMerchantPoint(
	ctx context.Context,
	in merchantparticipationuc.AutoActivatePointInput,
) (merchantparticipationuc.AutoActivatePointOutput, error) {
	const op = "bootstrap.App.AutoActivateMerchantPoint"

	if a.UseCases.DevelopmentOnboardingDrafts == nil {
		return merchantparticipationuc.AutoActivatePointOutput{}, cerr.ResourceNotFound(fmt.Errorf("%s: point onboarding is unavailable", op))
	}

	return a.UseCases.DevelopmentOnboardingDrafts.AutoActivatePoint(ctx, a.onboardingPointActivationSources(), in)
}

// ResumeAcceptedMerchantPoint is used only by the durable onboarding worker.
func (a *App) ResumeAcceptedMerchantPoint(
	ctx context.Context,
	in merchantparticipationuc.AutoActivatePointInput,
	owner model.ExternalMerchantID,
	consent model.MerchantOnboardingConsent,
) (merchantparticipationuc.AutoActivatePointOutput, error) {
	if a.UseCases.DevelopmentOnboardingDrafts == nil {
		return merchantparticipationuc.AutoActivatePointOutput{}, cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	return a.UseCases.DevelopmentOnboardingDrafts.ResumeAcceptedPoint(ctx, a.onboardingPointActivationSources(), in, owner, consent)
}

func (a *App) onboardingPointActivationSources() merchantparticipationuc.AutoActivatePointSources {
	points := merchantacceptancepointrp.New()
	agreements := a.UseCases.Agreement
	annex := agreementuc.PointAnnexDraftSources{
		Points:   points,
		Plans:    a.Repos.FinancingPlan,
		Policies: a.UseCases.DevelopmentPointAnnexPolicies,
	}
	return merchantparticipationuc.AutoActivatePointSources{
		Profiles: a.Repos.MerchantProfile,
		ReadSelectedPlans: func(ctx context.Context, tx repo.Tx, scope model.MerchantPointPaymentLinkScope, draftID model.MerchantOnboardingDraftID) ([]model.PointActivationPlanSelection, error) {
			facts, err := merchantonboardingdraftrp.ReadWizardSnapshotTx(ctx, tx, scope.ExternalMerchantID, a.Infrastructure.Clock.Now().UTC(), draftID)
			if err != nil {
				return nil, err
			}

			for _, point := range facts.Points {
				if point.ID != scope.AcceptancePointID || !point.Selected {
					continue
				}

				var result []model.PointActivationPlanSelection
				for _, grant := range point.Eligibility {
					if grant.Current && grant.Status.IsApproved() && grant.Revision > 0 {
						result = append(result, model.PointActivationPlanSelection{PlanID: grant.PlanID, PlanVersionID: grant.PlanVersionID})
					}
				}

				pointQ := points.Tx(tx)
				bound, err := pointQ.GetByID(ctx, scope.MerchantProfileID, scope.AcceptancePointID)
				if err != nil {
					return nil, err
				}
				return agreementuc.FilterPointActivationPlans(ctx, tx, annex, bound, result)
			}

			return nil, cerr.Conflict(model.ErrOnboardingDraftChanged)
		},
		Points: points,
		LockEvidence: func(ctx context.Context, tx repo.Tx, scope model.MerchantPointPaymentLinkScope, selection model.PointActivationPlanSelection) (agreementuc.PointActivationEvidence, error) {
			return agreements.LockPointActivationEvidence(ctx, tx, annex, scope, selection)
		},
		RefreshLegal:     agreements.RefreshPointActivationLegal,
		RequireLegal:     agreements.RequireCurrentPointActivationLegal,
		ObserveProviders: a.ReadPointActivationObservation,
		ReadMasterConsent: func(ctx context.Context, tx repo.Tx, id model.AgreementID) (model.MerchantOnboardingConsent, error) {
			agreementsQ := a.Repos.Agreement.Tx(tx)
			return agreementsQ.GetMerchantOnboardingConsent(ctx, id)
		},
	}
}
