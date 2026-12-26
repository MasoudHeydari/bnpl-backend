package grpc

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	businesssettlementv1 "github.com/parstis/bnpl-backend/gen/proto/parstis/financial/businesssettlement/v1"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

var _ extmerchantsettlement.PositionLookupClient = (*Client)(nil)

// LookupSettlementPosition asks FC to resolve its own position scope for the
// exact entitlement. It never issues a financial command.
func (c *Client) LookupSettlementPosition(
	ctx context.Context,
	entitlementID model.ExternalMerchantEntitlementID,
) (extmerchantsettlement.PositionLookupResult, error) {
	const op = "grpc.Client.LookupSettlementPosition"

	var zero extmerchantsettlement.PositionLookupResult
	if entitlementID.IsZero() {
		return zero, cerr.InvalidArgument(fmt.Errorf("%s: entitlement is required", op))
	}

	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	callCtx, err := withOutboundCorrelationMetadata(callCtx)
	if err != nil {
		return zero, fmt.Errorf("%s: %w", op, err)
	}

	request := &businesssettlementv1.LookupSettlementPositionRequest{
		MerchantEntitlementId: entitlementID.String(),
	}
	var response *businesssettlementv1.LookupSettlementPositionResponse
	err = c.breaker.Execute(callCtx, "external.financial_core.business_settlement.lookup_position", func(ctx context.Context) error {
		var callErr error
		response, callErr = c.positionLookupClient.LookupSettlementPosition(ctx, request)
		return callErr
	})
	if err != nil {
		return zero, MapFinancialCoreDependencyError(c.logger, op, err)
	}

	switch value := response.GetOutcome().(type) {
	case *businesssettlementv1.LookupSettlementPositionResponse_Active:
		active := value.Active
		if active == nil || uuid.Validate(active.GetPositionId()) != nil {
			return zero, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: malformed active position", op))
		}

		id, err := uuid.Parse(active.GetPositionId())
		if err != nil || id == uuid.Nil || active.GetPositionVersion() <= 0 {
			return zero, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: invalid active position reference", op))
		}

		return extmerchantsettlement.PositionLookupResult{
			Outcome:  extmerchantsettlement.PositionLookupActive,
			Position: extmerchantsettlement.SettlementPosition{ID: id, Version: active.GetPositionVersion()},
		}, nil

	case *businesssettlementv1.LookupSettlementPositionResponse_NotEligible:
		switch value.NotEligible.GetReason() {
		case businesssettlementv1.SettlementPositionUnavailable_NO_ACTIVE_POSITION:
			return extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupNoActive}, nil

		case businesssettlementv1.SettlementPositionUnavailable_ACTIVE_POSITION_INELIGIBLE:
			return extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupIneligible}, nil
		}
	}

	return zero, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: missing or unknown lookup outcome", op))
}
