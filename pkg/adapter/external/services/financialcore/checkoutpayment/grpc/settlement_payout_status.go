package grpc

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	businesssettlementv1 "github.com/parstis/bnpl-backend/gen/proto/parstis/financial/businesssettlement/v1"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
)

var _ extmerchantsettlement.PayoutStatusClient = (*Client)(nil)

// GetSettlementPayoutStatus reads the current durable FC result for a payout.
// It neither calls the provider nor authorizes a replacement payment.
func (c *Client) GetSettlementPayoutStatus(
	ctx context.Context,
	payoutID uuid.UUID,
) (extmerchantsettlement.PayoutStatusObservation, error) {
	const op = "grpc.Client.GetSettlementPayoutStatus"
	var zero extmerchantsettlement.PayoutStatusObservation
	if payoutID == uuid.Nil {
		return zero, cerr.InvalidArgument(fmt.Errorf("%s: payout id is required", op))
	}

	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	callCtx, err := withOutboundCorrelationMetadata(callCtx)
	if err != nil {
		return zero, fmt.Errorf("%s: %w", op, err)
	}

	request := &businesssettlementv1.GetSettlementPayoutStatusRequest{PayoutId: payoutID.String()}
	var response *businesssettlementv1.GetSettlementPayoutStatusResponse
	err = c.breaker.Execute(callCtx, "external.financial_core.business_settlement.payout_status", func(ctx context.Context) error {
		var callErr error
		response, callErr = c.payoutStatusClient.GetSettlementPayoutStatus(ctx, request)
		return callErr
	})
	if err != nil {
		return zero, MapFinancialCoreDependencyError(c.logger, op, err)
	}

	return mapPayoutStatus(response, payoutID)
}

func mapPayoutStatus(response *businesssettlementv1.GetSettlementPayoutStatusResponse, expectedID uuid.UUID) (extmerchantsettlement.PayoutStatusObservation, error) {
	const op = "grpc.mapPayoutStatus"
	var zero extmerchantsettlement.PayoutStatusObservation
	parse := func(s string) (uuid.UUID, bool) {
		if uuid.Validate(s) != nil {
			return uuid.Nil, false
		}

		id, err := uuid.Parse(s)
		return id, err == nil && id != uuid.Nil
	}
	payoutID, valid := parse(response.GetPayoutId())
	if !valid || payoutID != expectedID {
		return zero, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: payout identity differs", op))
	}

	allocationID, valid := parse(response.GetAllocationId())
	if !valid {
		return zero, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: invalid allocation identity", op))
	}

	out := extmerchantsettlement.PayoutStatusObservation{PayoutID: payoutID, AllocationID: allocationID}
	if response.PayoutAttemptId != nil {
		attempt, valid := parse(response.GetPayoutAttemptId())
		if !valid {
			return zero, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: invalid payout attempt", op))
		}

		out.AttemptID = &attempt
	}

	switch response.GetStatus() {
	case businesssettlementv1.SettlementPayoutStatus_SETTLEMENT_PAYOUT_STATUS_REQUESTED:
		out.Status = extmerchantsettlement.PayoutRequested

	case businesssettlementv1.SettlementPayoutStatus_SETTLEMENT_PAYOUT_STATUS_PROCESSING:
		out.Status = extmerchantsettlement.PayoutProcessing

	case businesssettlementv1.SettlementPayoutStatus_SETTLEMENT_PAYOUT_STATUS_UNKNOWN:
		out.Status = extmerchantsettlement.PayoutUnknown

	case businesssettlementv1.SettlementPayoutStatus_SETTLEMENT_PAYOUT_STATUS_SUCCEEDED:
		out.Status = extmerchantsettlement.PayoutSucceeded

	case businesssettlementv1.SettlementPayoutStatus_SETTLEMENT_PAYOUT_STATUS_FAILED:
		out.Status = extmerchantsettlement.PayoutFailed

	case businesssettlementv1.SettlementPayoutStatus_SETTLEMENT_PAYOUT_STATUS_CANCELLED:
		out.Status = extmerchantsettlement.PayoutCancelled

	case businesssettlementv1.SettlementPayoutStatus_SETTLEMENT_PAYOUT_STATUS_REVERSED:
		out.Status = extmerchantsettlement.PayoutReversed

	default:
		return zero, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: unknown financial payout status", op))
	}

	if timestamp := response.GetStatusChangedAt(); timestamp != nil {
		if err := timestamp.CheckValid(); err != nil {
			return zero, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: invalid status timestamp: %w", op, err))
		}

		changedAt := timestamp.AsTime().UTC()
		out.ChangedAt = &changedAt
	}

	if !out.IsValid() {
		return zero, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: invalid payout observation", op))
	}

	return out, nil
}
