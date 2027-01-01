package bootstrap

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantpaymentlinkrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/merchantpaymentlinkrs"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantpaymentlinkuc"
)

// pointPaymentLinkOptions binds informational publication without making FC
// availability a prerequisite. Financial confirmation has its own gate.
func (a *App) pointPaymentLinkOptions() merchantpaymentlinkrs.RegisterOptions {
	if a.UseCases.MerchantPaymentLink == nil ||
		a.UseCases.Agreement == nil || a.Repos.FinancingPlan == nil || a.UseCases.DevelopmentPointAnnexPolicies == nil ||
		a.External.MerchantReferenceClient == nil || a.External.MerchantSalesChannels == nil || a.Infrastructure.Clock == nil {
		return merchantpaymentlinkrs.RegisterOptions{}
	}

	points := merchantacceptancepointrp.New()
	links := merchantpaymentlinkrp.New()
	agreements := a.UseCases.Agreement
	annex := agreementuc.PointAnnexDraftSources{
		Points: points, Plans: a.Repos.FinancingPlan, Policies: a.UseCases.DevelopmentPointAnnexPolicies,
	}
	sources := merchantpaymentlinkuc.PointLinkIssuanceSources{
		LockEvidence: func(ctx context.Context, tx repo.Tx, scope model.MerchantPointPaymentLinkScope, selection model.PointActivationPlanSelection) (agreementuc.PointLinkPublicationEvidence, error) {
			if selection == (model.PointActivationPlanSelection{}) {
				return agreements.LockSharedPointPublicationEvidence(ctx, tx, annex, scope, points.ReadCurrentActivation, points.ReadLivePlanSelections)
			}
			return agreements.LockPointLinkPublicationEvidence(ctx, tx, annex, scope, points.ReadCurrentActivation, selection)
		},
		ObserveProviders: func(
			ctx context.Context,
			scope model.MerchantPointPaymentLinkScope,
			point model.MerchantAcceptancePoint,
		) (merchantadmission.PointActivationObservation, error) {
			return merchantadmission.ObservePointLinkCommercial(
				ctx,
				scope,
				point,
				a.External.MerchantReferenceClient.GetMerchant,
				a.readPointCheckoutSalesChannel,
				a.Infrastructure.Clock.Now,
			)
		},
		LockEvidenceForPlans: func(ctx context.Context, tx repo.Tx, scope model.MerchantPointPaymentLinkScope, selections []model.PointActivationPlanSelection) ([]agreementuc.PointLinkPublicationPlanEvidence, error) {
			return agreements.LockPointLinkPublicationPlans(ctx, tx, annex, scope, points.ReadCurrentActivation, selections)
		},
		RefreshLegalForPlans: agreements.RefreshActivePointLegalPlans,
		RequireLegalForPlans: agreements.RequireCurrentActivePointLegalPlans,
		RefreshLegal:         agreements.RefreshActivePointLegal,
		RequireLegal:         agreements.RequireCurrentActivePointLegal,
		CreateRoot:           links.CreatePublishedPointRoot,
		CreateSuccessor:      links.CreatePublishedPointSuccessor,
		ReadDeliveryToken:    links.ReadPublishedPointTokenForDelivery,
		ReadPublication:      links.GetPublishedPointLinkByTokenTx,
	}

	a.UseCases.MerchantPaymentLink.UsePointIssuanceSources(sources)

	return merchantpaymentlinkrs.RegisterOptions{
		IssuePointLink: func(ctx context.Context, input merchantpaymentlinkuc.IssuePointLinkInput) (merchantpaymentlinkuc.IssuePointLinkOutput, error) {
			return a.UseCases.MerchantPaymentLink.IssuePointLink(ctx, sources, input)
		},
	}
}
