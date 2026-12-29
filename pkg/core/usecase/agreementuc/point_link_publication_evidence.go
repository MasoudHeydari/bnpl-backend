package agreementuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// PointLinkPublicationEvidence ties a potential public issuance to the exact
// active lifecycle revision and the approvals used for that activation. It
// does not prove current upstream availability or enable customer checkout.
type PointLinkPublicationEvidence struct {
	Local      PointActivationEvidence
	Activation model.PointActivationEvidence
}

// LockPointLinkPublicationEvidence verifies the local, active point and
// unchanged activation facts before a new public link could be issued. It
// never upgrades an internal link or reads/writes a public token.
func (uc *UseCase) LockPointLinkPublicationEvidence(
	ctx context.Context,
	tx repo.Tx,
	sources PointAnnexDraftSources,
	scope model.MerchantPointPaymentLinkScope,
	readActivation func(context.Context, repo.Tx, model.MerchantPointPaymentLinkScope) (model.PointActivationEvidence, error),
	selection model.PointActivationPlanSelection,
) (PointLinkPublicationEvidence, error) {
	const op = "agreementuc.UseCase.LockPointLinkPublicationEvidence"

	if readActivation == nil {
		return PointLinkPublicationEvidence{}, cerr.InternalError(fmt.Errorf("%s: scoped activation reader is required", op))
	}

	activation, err := readActivation(ctx, tx, scope)
	if err != nil {
		return PointLinkPublicationEvidence{}, fmt.Errorf("%s: load exact active lifecycle record: %w", op, err)
	}

	return uc.lockPointLinkPublicationEvidence(ctx, tx, sources, scope, selection, activation)
}

func (uc *UseCase) lockPointLinkPublicationEvidence(
	ctx context.Context,
	tx repo.Tx,
	sources PointAnnexDraftSources,
	scope model.MerchantPointPaymentLinkScope,
	selection model.PointActivationPlanSelection,
	activation model.PointActivationEvidence,
) (PointLinkPublicationEvidence, error) {
	const op = "agreementuc.UseCase.lockPointLinkPublicationEvidence"
	if !selection.IsValid() {
		return PointLinkPublicationEvidence{}, cerr.Conflict(fmt.Errorf("%s: exact publication plan is required", op))
	}

	local, err := uc.lockPointLocalEvidence(
		ctx,
		tx,
		sources,
		scope,
		model.ActiveAcceptancePointStatus,
		selection,
	)
	if err != nil {
		return PointLinkPublicationEvidence{}, err
	}

	return pointLinkPublicationEvidence(local, activation)
}

func pointLinkPublicationEvidence(local PointActivationEvidence, activation model.PointActivationEvidence) (PointLinkPublicationEvidence, error) {
	const op = "agreementuc.pointLinkPublicationEvidence"
	if local.Point.LifecycleRevision <= 0 || !activation.SettlementDestination.IsValid() ||
		activation.Master != local.Master || activation.MasterConsentCommandID != local.Legal.MasterConsentCommandID ||
		local.Point.ValidateCurrentSalesChannel(activation.Channel) != nil {
		return PointLinkPublicationEvidence{}, cerr.Conflict(fmt.Errorf("%s: active Point security evidence no longer matches current facts", op))
	}

	return PointLinkPublicationEvidence{Local: local, Activation: activation}, nil
}
