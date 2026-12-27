package grpc

import (
	"context"
	"fmt"

	payoutdestinationv1 "github.com/parstis/bnpl-backend/gen/proto/parstis/financial/payoutdestination/v1"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ReadSettlementDestination obtains a point-in-time FC reference for a merchant.
// It does not reserve the destination or mutate any financial position.
func (c *Client) ReadSettlementDestination(
	ctx context.Context,
	merchant model.ExternalMerchantID,
) (model.SettlementDestinationReference, error) {
	const op = "grpc.Client.ReadSettlementDestination"

	if merchant.IsZero() {
		return model.SettlementDestinationReference{}, cerr.InvalidArgument(fmt.Errorf("%s: merchant is required", op))
	}

	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	callCtx, err := withOutboundCorrelationMetadata(callCtx)
	if err != nil {
		return model.SettlementDestinationReference{}, fmt.Errorf("%s: %w", op, err)
	}

	request := &payoutdestinationv1.GetMerchantSettlementReadinessRequest{MerchantId: merchant.String()}
	var response *payoutdestinationv1.GetMerchantSettlementReadinessResponse
	err = c.breaker.Execute(callCtx, "external.financial_core.merchant_settlement.readiness", func(ctx context.Context) error {
		var callErr error
		response, callErr = c.payoutReadinessClient.GetMerchantSettlementReadiness(ctx, request)
		return callErr
	})
	if err != nil {
		return model.SettlementDestinationReference{}, MapFinancialCoreDependencyError(c.logger, op, err)
	}

	return MapSettlementReadinessResponse(response)
}

// MapSettlementReadinessResponse validates the official read response for both the real adapter and its fixture transport.
func MapSettlementReadinessResponse(response *payoutdestinationv1.GetMerchantSettlementReadinessResponse) (model.SettlementDestinationReference, error) {
	const op = "grpc.MapSettlementReadinessResponse"
	observedAt := response.GetObservedAt()
	if observedAt == nil || observedAt.CheckValid() != nil {
		return model.SettlementDestinationReference{}, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: invalid observation timestamp", op))
	}

	if notReady := response.GetNotReady(); notReady != nil {
		switch notReady.GetReason() {
		case payoutdestinationv1.GetMerchantSettlementReadinessResponse_NO_VERIFIED_DESTINATION,
			payoutdestinationv1.GetMerchantSettlementReadinessResponse_AMBIGUOUS_DESTINATION:
			return model.SettlementDestinationReference{}, cerr.Conflict(fmt.Errorf("%s: %w: %s", op, extcheckoutpayment.ErrSettlementDestinationNotReady, notReady.GetReason()))
		default:
			return model.SettlementDestinationReference{}, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: invalid not-ready reason", op))
		}
	}

	ready := response.GetReady()
	id, err := model.ParseExternalSettlementDestinationID(ready.GetDestinationId())
	if err != nil || id.IsZero() || ready.GetDestinationVersion() <= 0 {
		return model.SettlementDestinationReference{}, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: invalid ready destination reference", op))
	}

	observation := model.SettlementDestinationReference{
		ID: id, Version: ready.GetDestinationVersion(), ObservedAt: observedAt.AsTime(),
	}
	if !observation.IsValid() {
		return model.SettlementDestinationReference{}, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: incomplete settlement observation", op))
	}

	return observation, nil
}
