package grpc

import (
	"context"
	"fmt"
	"strings"
	"time"

	grpcclient "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	merchantsettlementv1 "github.com/parstis/bnpl-backend/gen/proto/financial/merchantsettlement/v1"
	financialcommonv1 "github.com/parstis/bnpl-backend/gen/proto/parstis/financial/common/v1"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/circuitbreaker"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
)

const correlationMetadataKey = "x-correlation-id"

var _ extmerchantsettlement.Client = (*Client)(nil)

// Client calls Financial Core MerchantSettlementService over gRPC.
type Client struct {
	client  merchantsettlementv1.MerchantSettlementServiceClient
	timeout time.Duration
	breaker circuitbreaker.CircuitBreaker
}

// New constructs a merchant settlement client on an existing connection.
func New(
	conn grpcclient.ClientConnInterface,
	timeout time.Duration,
	breaker circuitbreaker.CircuitBreaker,
) (*Client, error) {
	const op = "grpc.New"

	if conn == nil {
		return nil, fmt.Errorf("%s: financial core grpc connection is required", op)
	}

	if breaker == nil {
		return nil, fmt.Errorf("%s: circuit breaker is required", op)
	}

	if timeout <= 0 {
		timeout = 5 * time.Second
	}

	return &Client{
		client:  merchantsettlementv1.NewMerchantSettlementServiceClient(conn),
		timeout: timeout,
		breaker: breaker,
	}, nil
}

// Execute starts or replays one settlement installment instruction.
func (c *Client) Execute(
	ctx context.Context,
	input extmerchantsettlement.ExecuteInput,
) (extmerchantsettlement.ExecuteResult, error) {
	const op = "grpc.Client.Execute"

	entitlementID, err := model.ParseExternalMerchantEntitlementID(input.MerchantEntitlementID)
	if err != nil {
		return extmerchantsettlement.ExecuteResult{}, cerr.InvalidArgument(fmt.Errorf("%s: invalid entitlement UUID", op))
	}

	input.MerchantEntitlementID = entitlementID.String()

	if strings.TrimSpace(input.IdempotencyKey) == "" {
		return extmerchantsettlement.ExecuteResult{}, fmt.Errorf("%s: idempotency key is required", op)
	}

	callCtx, cancel, err := c.callContext(ctx)
	if err != nil {
		return extmerchantsettlement.ExecuteResult{}, fmt.Errorf("%s: %w", op, err)
	}
	defer cancel()

	request := ExecuteRequest(input)

	var response *merchantsettlementv1.ExecuteMerchantSettlementResponse
	err = c.breaker.Execute(callCtx, "external.financial_core.merchant_settlement.execute", func(ctx context.Context) error {
		var callErr error
		response, callErr = c.client.ExecuteMerchantSettlement(ctx, request)

		return callErr
	})
	if err != nil {
		return extmerchantsettlement.ExecuteResult{}, MapError(op, err)
	}

	if response == nil {
		return extmerchantsettlement.ExecuteResult{}, fmt.Errorf("%s: nil response", op)
	}

	return extmerchantsettlement.ExecuteResult{
		InstructionID:          strings.TrimSpace(response.GetSettlementInstructionId()),
		AttemptID:              strings.TrimSpace(response.GetSettlementAttemptId()),
		ReusedIdempotentResult: response.GetReusedIdempotentResult(),
		Accepted:               response.GetAccepted(),
	}, nil
}

// GetStatus returns the authoritative settlement status of one instruction.
func (c *Client) GetStatus(
	ctx context.Context,
	input extmerchantsettlement.GetStatusInput,
) (extmerchantsettlement.GetStatusResult, error) {
	const op = "grpc.Client.GetStatus"

	if strings.TrimSpace(input.InstructionID) == "" && strings.TrimSpace(input.IdempotencyKey) == "" {
		return extmerchantsettlement.GetStatusResult{}, fmt.Errorf("%s: instruction id or idempotency key is required", op)
	}

	callCtx, cancel, err := c.callContext(ctx)
	if err != nil {
		return extmerchantsettlement.GetStatusResult{}, fmt.Errorf("%s: %w", op, err)
	}
	defer cancel()

	request := GetStatusRequest(input)

	var response *merchantsettlementv1.GetMerchantSettlementResponse
	err = c.breaker.Execute(callCtx, "external.financial_core.merchant_settlement.get", func(ctx context.Context) error {
		var callErr error
		response, callErr = c.client.GetMerchantSettlement(ctx, request)

		return callErr
	})
	if err != nil {
		return extmerchantsettlement.GetStatusResult{}, MapError(op, err)
	}

	if response == nil {
		return extmerchantsettlement.GetStatusResult{}, fmt.Errorf("%s: nil response", op)
	}

	entitlementID := response.GetMerchantEntitlementId()
	if entitlementID != "" {
		parsed, parseErr := model.ParseExternalMerchantEntitlementID(entitlementID)
		if parseErr != nil {
			return extmerchantsettlement.GetStatusResult{}, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: invalid entitlement UUID", op))
		}

		entitlementID = parsed.String()
	}

	result := extmerchantsettlement.GetStatusResult{
		InstructionID:          strings.TrimSpace(response.GetSettlementInstructionId()),
		AttemptID:              strings.TrimSpace(response.GetSettlementAttemptId()),
		Status:                 mapStatus(response.GetStatus()),
		FailureCode:            strings.TrimSpace(response.GetFailureCode()),
		NetAmountMinor:         response.GetNetAmountMinor(),
		Currency:               strings.TrimSpace(response.GetCurrency()),
		IdempotencyKey:         strings.TrimSpace(response.GetIdempotencyKey()),
		SourceType:             response.GetSource().GetType(),
		SourceID:               response.GetSource().GetId(),
		ExternalMerchantID:     response.GetMerchantId(),
		MerchantEntitlementID:  entitlementID,
		DefinitivelyNotSettled: response.GetDefinitivelyNotSettled(),
	}

	if occurredAt := response.GetOccurredAt(); occurredAt != nil && occurredAt.IsValid() {
		value := occurredAt.AsTime().UTC()
		result.OccurredAt = &value
	}

	if settledAt := response.GetSettledAt(); settledAt != nil && settledAt.IsValid() {
		value := settledAt.AsTime().UTC()
		result.SettledAt = &value
	}

	return result, nil
}

// Adjust submits a recovery instruction after a refund overpayment.
func (c *Client) Adjust(
	ctx context.Context,
	input extmerchantsettlement.AdjustInput,
) (extmerchantsettlement.AdjustResult, error) {
	const op = "grpc.Client.Adjust"

	entitlementID, err := model.ParseExternalMerchantEntitlementID(input.MerchantEntitlementID)
	if err != nil {
		return extmerchantsettlement.AdjustResult{}, cerr.InvalidArgument(fmt.Errorf("%s: invalid entitlement UUID", op))
	}

	input.MerchantEntitlementID = entitlementID.String()

	if strings.TrimSpace(input.IdempotencyKey) == "" {
		return extmerchantsettlement.AdjustResult{}, fmt.Errorf("%s: idempotency key is required", op)
	}

	callCtx, cancel, err := c.callContext(ctx)
	if err != nil {
		return extmerchantsettlement.AdjustResult{}, fmt.Errorf("%s: %w", op, err)
	}
	defer cancel()

	request := AdjustRequest(input)

	var response *merchantsettlementv1.AdjustMerchantSettlementResponse
	err = c.breaker.Execute(callCtx, "external.financial_core.merchant_settlement.adjust", func(ctx context.Context) error {
		var callErr error
		response, callErr = c.client.AdjustMerchantSettlement(ctx, request)

		return callErr
	})
	if err != nil {
		return extmerchantsettlement.AdjustResult{}, MapError(op, err)
	}

	if response == nil {
		return extmerchantsettlement.AdjustResult{}, fmt.Errorf("%s: nil response", op)
	}

	return extmerchantsettlement.AdjustResult{
		AdjustmentID:           strings.TrimSpace(response.GetSettlementAdjustmentId()),
		ReusedIdempotentResult: response.GetReusedIdempotentResult(),
		Accepted:               response.GetAccepted(),
	}, nil
}

func (c *Client) callContext(ctx context.Context) (context.Context, context.CancelFunc, error) {
	cid := strings.TrimSpace(trace.CorrelationID(ctx))
	if cid == "" {
		return nil, nil, fmt.Errorf("correlation id is required")
	}

	callCtx, cancel := context.WithTimeout(ctx, c.timeout)

	return metadata.AppendToOutgoingContext(callCtx, correlationMetadataKey, cid), cancel, nil
}

// MapError keeps gRPC codes inside the adapter. Unimplemented means the
// proposed service is not deployed and is reported as ErrNotSupported. Every
// other failure is ambiguous for the caller and reconciled by idempotency key.
func MapError(op string, err error) error {
	switch status.Code(err) {
	case codes.Unimplemented:
		return fmt.Errorf("%s: %w", op, extmerchantsettlement.ErrNotSupported)

	case codes.InvalidArgument, codes.OutOfRange:
		return cerr.InvalidArgument(fmt.Errorf("%s: financial core rejected settlement input: %w", op, err))

	case codes.FailedPrecondition, codes.AlreadyExists, codes.Aborted:
		return cerr.Conflict(fmt.Errorf("%s: financial core settlement conflict: %w", op, err))

	default:
		return cerr.ServiceUnavailable(fmt.Errorf("%s: financial core settlement call failed: %w", op, err))
	}
}

func mapStatus(value string) extmerchantsettlement.Status {
	switch extmerchantsettlement.Status(strings.ToLower(strings.TrimSpace(value))) {
	case extmerchantsettlement.StatusAccepted:
		return extmerchantsettlement.StatusAccepted

	case extmerchantsettlement.StatusSucceeded:
		return extmerchantsettlement.StatusSucceeded

	case extmerchantsettlement.StatusFailed:
		return extmerchantsettlement.StatusFailed

	case extmerchantsettlement.StatusCanceled:
		return extmerchantsettlement.StatusCanceled

	default:
		return extmerchantsettlement.StatusUnknown
	}
}

// ExecuteRequest encodes the settlement request for the service boundary.
func ExecuteRequest(input extmerchantsettlement.ExecuteInput) *merchantsettlementv1.ExecuteMerchantSettlementRequest {
	request := &merchantsettlementv1.ExecuteMerchantSettlementRequest{
		Source: &financialcommonv1.BusinessSourceReference{
			Type:    input.SourceType,
			Id:      input.SourceID,
			Version: input.SourceVersion,
		},
		IdempotencyKey:        input.IdempotencyKey,
		MerchantId:            input.ExternalMerchantID,
		MerchantEntitlementId: input.MerchantEntitlementID,
		Currency:              input.Currency,
		NetAmountMinor:        input.NetAmountMinor,
	}

	if !input.DueAt.IsZero() {
		request.DueAt = timestamppb.New(input.DueAt.UTC())
	}

	return request
}

// GetStatusRequest encodes the settlement request for the service boundary.
func GetStatusRequest(input extmerchantsettlement.GetStatusInput) *merchantsettlementv1.GetMerchantSettlementRequest {
	request := &merchantsettlementv1.GetMerchantSettlementRequest{
		SettlementInstructionId: strings.TrimSpace(input.InstructionID),
		IdempotencyKey:          strings.TrimSpace(input.IdempotencyKey),
	}

	return request
}

// AdjustRequest encodes the settlement request for the service boundary.
func AdjustRequest(input extmerchantsettlement.AdjustInput) *merchantsettlementv1.AdjustMerchantSettlementRequest {
	request := &merchantsettlementv1.AdjustMerchantSettlementRequest{
		Source: &financialcommonv1.BusinessSourceReference{
			Type: input.SourceType,
			Id:   input.SourceID,
		},
		IdempotencyKey:         input.IdempotencyKey,
		MerchantId:             input.ExternalMerchantID,
		MerchantEntitlementId:  input.MerchantEntitlementID,
		Currency:               input.Currency,
		RecoverableAmountMinor: input.RecoverableAmountMinor,
		ReasonCode:             input.ReasonCode,
	}

	return request
}
