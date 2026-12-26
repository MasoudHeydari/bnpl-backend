package grpc

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	businesssettlementv1 "github.com/parstis/bnpl-backend/gen/proto/parstis/financial/businesssettlement/v1"
	financialcommonv1 "github.com/parstis/bnpl-backend/gen/proto/parstis/financial/common/v1"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// These aliases preserve the adapter-facing command names.
type NewPositionCommand = extmerchantsettlement.NewPositionCommand
type SettlementPosition = extmerchantsettlement.SettlementPosition
type SettlementCommand = extmerchantsettlement.SettlementCommand
type SettlementAcceptance = extmerchantsettlement.SettlementAcceptance

var _ extmerchantsettlement.BusinessSettlementClient = (*Client)(nil)

// ActivateNewPosition submits only an explicitly new position. A missing reference
// to an existing position must be resolved by the caller, not by calling this RPC.
func (c *Client) ActivateNewPosition(
	ctx context.Context,
	input NewPositionCommand,
) (SettlementPosition, error) {
	const op = "grpc.Client.ActivateNewPosition"

	entitlementID, err := model.ParseExternalMerchantEntitlementID(input.EntitlementID)
	if err != nil {
		return SettlementPosition{}, cerr.InvalidArgument(fmt.Errorf("%s: invalid entitlement UUID", op))
	}

	if input.RequestID == uuid.Nil || input.PositionID == uuid.Nil || input.RequestID == input.PositionID ||
		input.MerchantID.IsZero() || strings.TrimSpace(input.EntitlementID) == "" {
		return SettlementPosition{}, cerr.InvalidArgument(fmt.Errorf("%s: incomplete position command", op))
	}

	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	callCtx, err = withOutboundCorrelationMetadata(callCtx)
	if err != nil {
		return SettlementPosition{}, fmt.Errorf("%s: %w", op, err)
	}

	request := &businesssettlementv1.ActivateNewPositionRequest{
		RequestId:               input.RequestID.String(),
		PositionId:              input.PositionID.String(),
		MerchantEntitlementId:   entitlementID.String(),
		MerchantId:              input.MerchantID.String(),
		ExpectedPositionVersion: 1,
	}

	var response *businesssettlementv1.ActivateNewPositionResponse
	err = c.breaker.Execute(callCtx, "external.financial_core.business_settlement.activate_position", func(ctx context.Context) error {
		var callErr error
		response, callErr = c.businessSettlementClient.ActivateNewPosition(ctx, request)
		return callErr
	})
	if err != nil {
		return SettlementPosition{}, MapFinancialCoreDependencyError(c.logger, op, err)
	}

	if response.GetRequestId() != request.GetRequestId() ||
		response.GetPositionId() != request.GetPositionId() || response.GetAcceptedPositionVersion() != 2 {
		return SettlementPosition{}, invalidSettlementAcceptance(op)
	}

	return SettlementPosition{ID: input.PositionID, Version: response.GetAcceptedPositionVersion()}, nil
}

// RequestSettlement submits the pinned destination and previously accepted position.
// It neither falls back to another provider/destination nor retries with a new command.
func (c *Client) RequestSettlement(
	ctx context.Context,
	input SettlementCommand,
) (SettlementAcceptance, error) {
	const op = "grpc.Client.RequestSettlement"

	entitlementID, err := model.ParseExternalMerchantEntitlementID(input.EntitlementID)
	if err != nil {
		return SettlementAcceptance{}, cerr.InvalidArgument(fmt.Errorf("%s: invalid entitlement UUID", op))
	}

	if input.RequestID == uuid.Nil || input.MerchantID.IsZero() ||
		strings.TrimSpace(input.EntitlementID) == "" || input.AmountMinor <= 0 ||
		strings.TrimSpace(string(input.Currency)) == "" || strings.TrimSpace(input.SourceType) == "" ||
		strings.TrimSpace(input.SourceID) == "" || input.SourceVersion <= 0 ||
		input.Position.ID == uuid.Nil || input.Position.Version <= 0 ||
		!input.Destination.IsValid() || strings.TrimSpace(input.ProviderCode) == "" {
		return SettlementAcceptance{}, cerr.InvalidArgument(fmt.Errorf("%s: incomplete settlement command", op))
	}

	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	callCtx, err = withOutboundCorrelationMetadata(callCtx)
	if err != nil {
		return SettlementAcceptance{}, fmt.Errorf("%s: %w", op, err)
	}

	request := &businesssettlementv1.RequestSettlementRequest{
		RequestId:             input.RequestID.String(),
		MerchantEntitlementId: entitlementID.String(),
		MerchantId:            input.MerchantID.String(),
		Amount:                &financialcommonv1.Money{Currency: string(input.Currency), AmountMinor: input.AmountMinor},
		SourceType:            input.SourceType,
		SourceId:              input.SourceID,
		SourceVersion:         input.SourceVersion,
		PositionId:            input.Position.ID.String(),
		PositionVersion:       input.Position.Version,
		DestinationId:         input.Destination.ID.String(),
		DestinationVersion:    input.Destination.Version,
		ProviderCode:          input.ProviderCode,
	}

	var response *businesssettlementv1.RequestApprovedSettlementResponse
	err = c.breaker.Execute(callCtx, "external.financial_core.business_settlement.request", func(ctx context.Context) error {
		var callErr error
		response, callErr = c.businessSettlementClient.RequestSettlement(ctx, request)
		return callErr
	})
	if err != nil {
		return SettlementAcceptance{}, MapFinancialCoreDependencyError(c.logger, op, err)
	}

	if strings.TrimSpace(response.GetAllocationId()) == "" ||
		strings.TrimSpace(response.GetPayoutId()) == "" || strings.TrimSpace(response.GetPayoutAttemptId()) == "" {
		return SettlementAcceptance{}, invalidSettlementAcceptance(op)
	}

	return SettlementAcceptance{
		AllocationID:    response.GetAllocationId(),
		PayoutID:        response.GetPayoutId(),
		PayoutAttemptID: response.GetPayoutAttemptId(),
	}, nil
}

func invalidSettlementAcceptance(op string) error {
	return extcheckoutpayment.NewFailure(
		extcheckoutpayment.FailureClassAmbiguous,
		fmt.Errorf("%s: invalid financial core acceptance receipt", op),
	)
}
