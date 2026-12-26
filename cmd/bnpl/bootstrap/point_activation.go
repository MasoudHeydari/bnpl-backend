package bootstrap

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/internal/buildprofile"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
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

	if !buildprofile.IsDevelopment() || a.UseCases.DevelopmentOnboardingDrafts == nil {
		return merchantparticipationuc.AutoActivatePointOutput{}, cerr.ResourceNotFound(fmt.Errorf("%s: point onboarding is unavailable", op))
	}

	points := merchantacceptancepointrp.New()
	agreements := a.UseCases.Agreement
	annex := agreementuc.PointAnnexDraftSources{
		Points:   points,
		Plans:    a.Repos.FinancingPlan,
		Policies: a.UseCases.DevelopmentPointAnnexPolicies,
	}
	sources := merchantparticipationuc.AutoActivatePointSources{
		Profiles: a.Repos.MerchantProfile,
		Points:   points,
		LockEvidence: func(ctx context.Context, tx repo.Tx, scope model.MerchantPointPaymentLinkScope) (agreementuc.PointActivationEvidence, error) {
			return agreements.LockPointActivationEvidence(ctx, tx, annex, scope)
		},
		RefreshLegal:     agreements.RefreshPointActivationLegal,
		RequireLegal:     agreements.RequireCurrentPointActivationLegal,
		ObserveProviders: a.ReadPointActivationObservation,
	}

	return a.UseCases.DevelopmentOnboardingDrafts.AutoActivatePoint(ctx, sources, in)
}
