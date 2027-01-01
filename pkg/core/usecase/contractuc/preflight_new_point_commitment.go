package contractuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// PointChannelReader reads the exact Merchant-owned channel, not an outlet.
// The provider adapter projects its response to a binding snapshot and
// normalizes a missing point channel to ErrReferenceNotFound.
type PointChannelReader func(context.Context, model.ExternalMerchantID, model.ExternalSalesChannelID) (model.SalesChannelSnapshot, error)

// PreflightNewPointCommitment refreshes buyer and channel evidence before a
// first commitment. Call outside the write transaction, after replay has
// been classified. This check is not sufficient to authorize a purchase:
// the caller still needs the transactional source, consent and terms fences
// and authoritative settlement readiness. It never drives recovery.
func (uc *UseCase) PreflightNewPointCommitment(
	ctx context.Context,
	readChannel PointChannelReader,
	source model.PointCheckoutSource,
	buyer model.CustomerProfile,
	point model.MerchantAcceptancePoint,
) (model.SalesChannelSnapshot, error) {
	const op = "contractuc.UseCase.PreflightNewPointCommitment"

	if readChannel == nil {
		return model.SalesChannelSnapshot{}, cerr.InternalError(fmt.Errorf("%s: channel reader is required", op))
	}

	if buyer.ID.IsZero() || source.CustomerID != buyer.ID ||
		buyer.ExternalSubjectID.IsZero() || buyer.ExternalCustomerID.IsZero() || !buyer.IsActive() {
		return model.SalesChannelSnapshot{}, extcustomer.VerifiedEvidenceRequired()
	}

	if source.SessionID.IsZero() || source.EvaluationGeneration <= 0 || source.PaymentLinkVersionID.IsZero() ||
		point.ID.IsZero() || point.MerchantProfileID.IsZero() ||
		source.AcceptancePointID != point.ID || source.MerchantProfileID != point.MerchantProfileID ||
		point.ChannelSuspended ||
		(point.Status != model.PendingReadinessAcceptancePointStatus && point.Status != model.ActiveAcceptancePointStatus) ||
		point.SalesChannel.ValidateBinding(point.SalesChannel.ExternalMerchantID, point.SalesChannel.ID) != nil {
		return model.SalesChannelSnapshot{}, fmt.Errorf("%s: mismatched point source: %w", op, merchantadmission.ErrDenied)
	}

	if err := uc.verifyPaymentLinkCustomer(ctx, buyer); err != nil {
		return model.SalesChannelSnapshot{}, fmt.Errorf("%s: refresh buyer binding: %w", op, err)
	}

	channel, err := readChannel(ctx, point.SalesChannel.ExternalMerchantID, point.SalesChannel.ID)
	if errors.Is(err, extmerchant.ErrReferenceNotFound) {
		return model.SalesChannelSnapshot{}, fmt.Errorf("%s: sales channel reference absent: %w", op, merchantadmission.ErrDenied)
	}

	if err != nil {
		return model.SalesChannelSnapshot{}, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: refresh sales channel: %w", op, err))
	}

	if channel.ObservedAt.Before(point.SalesChannel.ObservedAt) || channel.ObservedAt.After(uc.clock.Now().UTC()) {
		return model.SalesChannelSnapshot{}, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: invalid sales channel observation time", op))
	}

	if err := point.ValidateCurrentSalesChannel(channel); err != nil {
		return model.SalesChannelSnapshot{}, fmt.Errorf("%s: current channel does not match point: %w: %w", op, merchantadmission.ErrDenied, err)
	}

	return channel, nil
}
