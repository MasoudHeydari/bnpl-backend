package bootstrap

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/contractuc"
)

type pointSettlementReadinessReader interface {
	ReadSettlementDestination(context.Context, model.ExternalMerchantID) (model.SettlementDestinationReference, error)
}

// PreparePointCheckoutCommitment connects the internal point checkout to the
// configured Merchant and Financial Core readers. It freezes the local contract
// facts but neither dispatches a payment nor records a financial entitlement.
func (a *App) PreparePointCheckoutCommitment(
	ctx context.Context,
	input checkoutsessionuc.PointCommitmentInput,
) (checkoutsessionuc.PointCommitmentOutput, error) {
	const op = "bootstrap.App.PreparePointCheckoutCommitment"

	sources, err := a.pointCheckoutCommitmentSources()
	if err != nil {
		return checkoutsessionuc.PointCommitmentOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	return a.UseCases.CheckoutSession.PreparePointCheckoutCommitment(ctx, sources, input)
}

// ResumePointCheckoutCommitment recovers durable local progress before using
// provider readers. A previously frozen destination is not fetched again.
func (a *App) ResumePointCheckoutCommitment(
	ctx context.Context,
	input checkoutsessionuc.PointCommitmentInput,
) (checkoutsessionuc.PointCommitmentProgress, error) {
	return a.UseCases.CheckoutSession.ResumePointCheckoutCommitment(ctx, a.runtimePointCheckoutSources(), input)
}

// ConfirmPublishedPointCheckout connects trusted buyer confirmation to the
// existing checkout/payment adapters. It is not a public HTTP route.
func (a *App) ConfirmPublishedPointCheckout(
	ctx context.Context,
	input checkoutsessionuc.PointConfirmationInput,
) (checkoutsessionuc.PointConfirmationOutput, error) {
	return a.UseCases.CheckoutSession.ConfirmPublishedPointCheckout(ctx, a.runtimePointCheckoutSources(), input)
}

func (a *App) pointCheckoutCommitmentSources() (checkoutsessionuc.PointCommitmentSources, error) {
	sources := a.runtimePointCheckoutSources()
	if sources.Preparation.ReadSettlementDestination == nil {
		return checkoutsessionuc.PointCommitmentSources{}, cerr.ServiceUnavailable(
			fmt.Errorf("bootstrap.App.pointCheckoutCommitmentSources: configured FC provider does not support settlement readiness"),
		)
	}

	return sources, nil
}

func (a *App) runtimePointCheckoutSources() checkoutsessionuc.PointCommitmentSources {
	sources := checkoutsessionuc.PointCommitmentSources{
		Contracts:              a.UseCases.Contract,
		RequireNewConfirmation: a.requireNewPointConfirmationSettlement,
		Preparation: contractuc.PointContractPreparationSources{
			Settlement: a.UseCases.MerchantSettlement,
			Review: contractuc.PointContractReviewSources{
				Agreements: a.UseCases.Agreement,
				Annex: agreementuc.PointAnnexDraftSources{
					Points:   merchantacceptancepointrp.New(),
					Plans:    a.Repos.FinancingPlan,
					Policies: a.UseCases.DevelopmentPointAnnexPolicies,
				},
				ReadChannel:    a.readPointCheckoutSalesChannel,
				ReadActivation: merchantacceptancepointrp.New().ReadCurrentActivation,
			},
		},
	}
	if reader, ok := a.External.CheckoutPaymentClient.(pointSettlementReadinessReader); ok {
		sources.Preparation.ReadSettlementDestination = reader.ReadSettlementDestination
	}

	return sources
}

func (a *App) readPointCheckoutSalesChannel(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	channelID model.ExternalSalesChannelID,
) (model.SalesChannelSnapshot, error) {
	reference, err := a.External.MerchantSalesChannels.GetSalesChannel(ctx, merchantID, channelID)
	if err != nil {
		return model.SalesChannelSnapshot{}, cerr.ExternalServiceUnavailable(fmt.Errorf("bootstrap.App.readPointCheckoutSalesChannel: %w", err))
	}

	snapshot, err := reference.BindingSnapshot()
	if err != nil {
		return model.SalesChannelSnapshot{}, cerr.ExternalServiceUnavailable(fmt.Errorf("bootstrap.App.readPointCheckoutSalesChannel: %w", err))
	}

	return snapshot, nil
}

// ReadPointActivationObservation connects the provider checks to the configured
// application adapters. It is an internal read, not an activation command.
func (a *App) ReadPointActivationObservation(
	ctx context.Context,
	scope model.MerchantPointPaymentLinkScope,
	point model.MerchantAcceptancePoint,
) (merchantadmission.PointActivationObservation, error) {
	reader, ok := a.External.CheckoutPaymentClient.(pointSettlementReadinessReader)
	if !ok {
		return merchantadmission.PointActivationObservation{}, cerr.ServiceUnavailable(
			fmt.Errorf("bootstrap.App.ReadPointActivationObservation: FC settlement readiness is not configured"),
		)
	}

	return merchantadmission.ObservePointActivation(
		ctx,
		scope,
		point,
		a.External.MerchantReferenceClient.GetMerchant,
		a.readPointCheckoutSalesChannel,
		reader.ReadSettlementDestination,
		a.Infrastructure.Clock.Now,
	)
}

// requireNewPointConfirmationSettlement gates a new financial commitment,
// never publication, read-only evaluation, or recovery of an existing claim.
func (a *App) requireNewPointConfirmationSettlement() error {
	const op = "bootstrap.App.requireNewPointConfirmationSettlement"
	if a.UseCases.PointSettlementLifecycle == nil {
		return cerr.ServiceUnavailable(fmt.Errorf("%s: Point settlement provider is not configured", op))
	}

	return cerr.ServiceUnavailable(fmt.Errorf("%s: authoritative Point settlement position scope is not configured", op))
}
