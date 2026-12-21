package bootstrap

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/internal/buildprofile"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantpaymentlinkrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/merchantpaymentlinkrs"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantpaymentlinkuc"
)

type pointCheckoutPublicationGate func(
	context.Context, repo.Tx, model.MerchantPointPaymentLinkScope, agreementuc.PointLinkPublicationEvidence,
) error

// pointPaymentLinkOptions binds public issuance only when the runtime owns an
// actual checkout-execution gate. The presence of a read-only FC client alone
// cannot make an outlet-free link usable.
func (a *App) pointPaymentLinkOptions(requireCheckoutReady pointCheckoutPublicationGate) merchantpaymentlinkrs.RegisterOptions {
	if !buildprofile.IsDevelopment() || requireCheckoutReady == nil || a.UseCases.MerchantPaymentLink == nil ||
		a.UseCases.Agreement == nil || a.Repos.FinancingPlan == nil || a.UseCases.DevelopmentPointAnnexPolicies == nil ||
		a.External.MerchantReferenceClient == nil || a.External.MerchantSalesChannels == nil || a.Infrastructure.Clock == nil {
		return merchantpaymentlinkrs.RegisterOptions{}
	}

	reader, ok := a.External.CheckoutPaymentClient.(pointSettlementReadinessReader)
	if !ok {
		return merchantpaymentlinkrs.RegisterOptions{}
	}

	points := merchantacceptancepointrp.New()
	links := merchantpaymentlinkrp.New()
	agreements := a.UseCases.Agreement
	annex := agreementuc.PointAnnexDraftSources{
		Points: points, Plans: a.Repos.FinancingPlan, Policies: a.UseCases.DevelopmentPointAnnexPolicies,
	}
	sources := merchantpaymentlinkuc.PointLinkIssuanceSources{
		RequireCheckoutReady: requireCheckoutReady,
		LockEvidence: func(ctx context.Context, tx repo.Tx, scope model.MerchantPointPaymentLinkScope) (agreementuc.PointLinkPublicationEvidence, error) {
			return agreements.LockPointLinkPublicationEvidence(ctx, tx, annex, scope, points.ReadCurrentActivation)
		},
		ObserveProviders: func(
			ctx context.Context,
			scope model.MerchantPointPaymentLinkScope,
			point model.MerchantAcceptancePoint,
			activation model.PointActivationEvidence,
		) (merchantadmission.PointActivationObservation, error) {
			return merchantadmission.ObservePointLinkPublication(
				ctx,
				scope,
				point,
				activation,
				a.External.MerchantReferenceClient.GetMerchant,
				a.readPointCheckoutSalesChannel,
				reader.ReadSettlementDestination,
				a.Infrastructure.Clock.Now,
			)
		},
		RefreshLegal:      agreements.RefreshActivePointLegal,
		RequireLegal:      agreements.RequireCurrentActivePointLegal,
		CreateRoot:        links.CreatePublishedPointRoot,
		ReadDeliveryToken: links.ReadPublishedPointTokenForDelivery,
		ReadPublication:   links.GetPublishedPointLinkByTokenTx,
	}

	return merchantpaymentlinkrs.RegisterOptions{
		IssuePointLink: func(ctx context.Context, input merchantpaymentlinkuc.IssuePointLinkInput) (merchantpaymentlinkuc.IssuePointLinkOutput, error) {
			return a.UseCases.MerchantPaymentLink.IssuePointLink(ctx, sources, input)
		},
	}
}

// requirePointPublicationSettlement keeps the API available without treating
// an installed client or an FC readiness result as authority to issue a link.
// The supplied contracts do not identify a position scope or provide a way to
// recover an existing position when its authoritative binding is absent.
func (a *App) requirePointPublicationSettlement(
	_ context.Context,
	_ repo.Tx,
	_ model.MerchantPointPaymentLinkScope,
	_ agreementuc.PointLinkPublicationEvidence,
) error {
	const op = "bootstrap.App.requirePointPublicationSettlement"
	if a.UseCases.PointSettlementLifecycle == nil {
		return cerr.ServiceUnavailable(fmt.Errorf("%s: Point settlement provider is not configured", op))
	}

	return cerr.ServiceUnavailable(fmt.Errorf("%s: authoritative Point settlement position scope is not configured", op))
}
