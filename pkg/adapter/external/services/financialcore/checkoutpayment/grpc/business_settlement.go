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
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// NewPositionCommand is the FC wire-boundary command for an explicitly new position.
// Its IDs must already be durable; this adapter never generates or recovers them.
type NewPositionCommand struct {
	RequestID     uuid.UUID
	PositionID    uuid.UUID
	EntitlementID string
	MerchantID    model.ExternalMerchantID
}

// SettlementPosition is the FC acceptance reference, not a current eligibility check.
type SettlementPosition struct {
	ID      uuid.UUID
	Version int64
}

// SettlementCommand contains the exact persisted FC write facts for one attempt.
// Retries must reuse the entire command, including RequestID and ProviderCode.
type SettlementCommand struct {
	RequestID     uuid.UUID
	EntitlementID string
	MerchantID    model.ExternalMerchantID
	AmountMinor   int64
	Currency      model.Currency
	SourceType    string
	SourceID      string
	SourceVersion int64
	Position      SettlementPosition
	Destination   model.SettlementDestinationReference
	ProviderCode  string
}

// SettlementAcceptance identifies the accepted request, not the result of a bank payout.
type SettlementAcceptance struct {
	AllocationID    string
	PayoutID        string
	PayoutAttemptID string
}

// ActivateNewPosition submits only an explicitly new position. A missing reference
// to an existing position must be resolved by the caller, not by calling this RPC.
func (c *Client) ActivateNewPosition(
	ctx context.Context,
	input NewPositionCommand,
) (SettlementPosition, error) {
	const op = "grpc.Client.ActivateNewPosition"

	if input.RequestID == uuid.Nil || input.PositionID == uuid.Nil || input.RequestID == input.PositionID ||
		input.MerchantID.IsZero() || strings.TrimSpace(input.EntitlementID) == "" {
		return SettlementPosition{}, cerr.InvalidArgument(fmt.Errorf("%s: incomplete position command", op))
	}

	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	callCtx, err := withOutboundCorrelationMetadata(callCtx)
	if err != nil {
		return SettlementPosition{}, fmt.Errorf("%s: %w", op, err)
	}

	request := &businesssettlementv1.ActivateNewPositionRequest{
		RequestId:               input.RequestID.String(),
		PositionId:              input.PositionID.String(),
		MerchantEntitlementId:   input.EntitlementID,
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

	callCtx, err := withOutboundCorrelationMetadata(callCtx)
	if err != nil {
		return SettlementAcceptance{}, fmt.Errorf("%s: %w", op, err)
	}

	request := &businesssettlementv1.RequestSettlementRequest{
		RequestId:             input.RequestID.String(),
		MerchantEntitlementId: input.EntitlementID,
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
