//go:build development

package fake

import (
	"context"
	"strings"

	"github.com/google/uuid"

	businesssettlementv1 "github.com/parstis/bnpl-backend/gen/proto/parstis/financial/businesssettlement/v1"
	financialcommonv1 "github.com/parstis/bnpl-backend/gen/proto/parstis/financial/common/v1"
	checkoutgrpc "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/checkoutpayment/grpc"
	"github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fakerules"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

var _ extmerchantsettlement.BusinessSettlementClient = (*Client)(nil)

// This scope belongs exclusively to the synthetic FC authority. The explicit
// fixture destination, merchant and currency select a shared test position;
// no BNPL production code infers a scope from these values.
type fixtureSettlementScope struct {
	merchant, currency string
	destination        model.ExternalSettlementDestinationID
}

func settlementScope(ent *entitlement) (fixtureSettlementScope, bool) {
	if ent == nil || ent.settlementDestination == nil || !ent.settlementDestination.IsValid() {
		return fixtureSettlementScope{}, false
	}
	return fixtureSettlementScope{merchant: ent.merchantID, currency: ent.currency, destination: ent.settlementDestination.ID}, true
}

func (c *Client) LookupSettlementPosition(ctx context.Context, id model.ExternalMerchantEntitlementID) (extmerchantsettlement.PositionLookupResult, error) {
	const op = "financialcorefake.Client.LookupSettlementPosition"
	if err := ctx.Err(); err != nil {
		return extmerchantsettlement.PositionLookupResult{}, err
	}
	if _, err := fakerules.Select(ctx, c.rules, businesssettlementv1.SettlementPositionLookupService_LookupSettlementPosition_FullMethodName, &businesssettlementv1.LookupSettlementPositionRequest{MerchantEntitlementId: id.String()}, "state"); err != nil {
		return extmerchantsettlement.PositionLookupResult{}, checkoutgrpc.MapFinancialCoreDependencyError(lognoop.New(), op, err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	ent := c.entitlementsByID[id.String()]
	if ent == nil {
		return extmerchantsettlement.PositionLookupResult{}, notFound(op)
	}
	scope, valid := settlementScope(ent)
	if !valid {
		return extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupIneligible}, nil
	}
	if position, found := c.settlementPositions[scope]; found {
		return extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupActive, Position: position}, nil
	}
	return extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupNoActive}, nil
}

func (c *Client) ActivateNewPosition(ctx context.Context, in extmerchantsettlement.NewPositionCommand) (extmerchantsettlement.SettlementPosition, error) {
	const op = "financialcorefake.Client.ActivateNewPosition"
	var zero extmerchantsettlement.SettlementPosition
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if in.RequestID == uuid.Nil || in.PositionID == uuid.Nil || in.PositionID == in.RequestID || in.MerchantID.IsZero() {
		return zero, invalid(op, "incomplete position command")
	}
	digest, err := fingerprint(in)
	if err != nil {
		return zero, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if prior, ok := c.settlementPositionRequests[in.RequestID]; ok {
		if prior.digest != digest {
			return zero, conflict(op)
		}
		return prior.result, nil
	}
	if _, err := fakerules.Select(ctx, c.rules, businesssettlementv1.BusinessSettlementService_ActivateNewPosition_FullMethodName, &businesssettlementv1.ActivateNewPositionRequest{RequestId: in.RequestID.String(), PositionId: in.PositionID.String(), MerchantEntitlementId: in.EntitlementID, MerchantId: in.MerchantID.String(), ExpectedPositionVersion: 1}, "state"); err != nil {
		return zero, checkoutgrpc.MapFinancialCoreDependencyError(lognoop.New(), op, err)
	}
	ent := c.entitlementsByID[in.EntitlementID]
	scope, eligible := settlementScope(ent)
	if !eligible || ent.merchantID != in.MerchantID.String() {
		return zero, precondition(op, "entitlement not eligible")
	}
	if _, exists := c.settlementPositions[scope]; exists {
		return zero, precondition(op, "scope already has a position")
	}
	for _, p := range c.settlementPositions {
		if p.ID == in.PositionID {
			return zero, conflict(op)
		}
	}
	out := extmerchantsettlement.SettlementPosition{ID: in.PositionID, Version: 2}
	c.settlementPositions[scope] = out
	c.settlementPositionRequests[in.RequestID] = receipt[extmerchantsettlement.SettlementPosition]{digest, out}
	return out, nil
}

func (c *Client) RequestSettlement(ctx context.Context, in extmerchantsettlement.SettlementCommand) (extmerchantsettlement.SettlementAcceptance, error) {
	const op = "financialcorefake.Client.RequestSettlement"
	var zero extmerchantsettlement.SettlementAcceptance
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if in.RequestID == uuid.Nil || in.MerchantID.IsZero() || in.AmountMinor <= 0 || !in.Currency.IsValid() || !in.Destination.IsValid() || strings.TrimSpace(in.ProviderCode) == "" {
		return zero, invalid(op, "incomplete settlement command")
	}
	digest, err := fingerprint(in)
	if err != nil {
		return zero, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if prior, ok := c.settlementRequests[in.RequestID]; ok {
		if prior.digest != digest {
			return zero, conflict(op)
		}
		return prior.result, nil
	}
	ent := c.entitlementsByID[in.EntitlementID]
	scope, eligible := settlementScope(ent)
	if !eligible || ent.merchantID != in.MerchantID.String() || ent.currency != string(in.Currency) || !ent.source.versionSet || ent.source.version != in.SourceVersion || ent.source.typ != in.SourceType || ent.source.id != in.SourceID || ent.settlementDestination.ID != in.Destination.ID || ent.settlementDestination.Version != in.Destination.Version || c.settlementPositions[scope] != in.Position || in.AmountMinor > ent.merchantNet-ent.settlementAllocated {
		return zero, precondition(op, "settlement scope, pinned destination, or remaining allocation mismatch")
	}
	// Verify the explicitly configured current destination again. Replays have
	// already returned above and do not silently substitute this observation.
	current, err := c.ReadSettlementDestination(ctx, in.MerchantID)
	if err != nil {
		return zero, err
	}
	if current.ID != in.Destination.ID || current.Version != in.Destination.Version {
		return zero, precondition(op, "destination changed")
	}
	request := &businesssettlementv1.RequestSettlementRequest{RequestId: in.RequestID.String(), MerchantEntitlementId: in.EntitlementID, MerchantId: in.MerchantID.String(), Amount: &financialcommonv1.Money{Currency: string(in.Currency), AmountMinor: in.AmountMinor}, SourceType: in.SourceType, SourceId: in.SourceID, SourceVersion: in.SourceVersion, PositionId: in.Position.ID.String(), PositionVersion: in.Position.Version, DestinationId: in.Destination.ID.String(), DestinationVersion: in.Destination.Version, ProviderCode: in.ProviderCode}
	outcome, err := fakerules.Select(ctx, c.rules, businesssettlementv1.BusinessSettlementService_RequestSettlement_FullMethodName, request, "requested")
	if err != nil {
		return zero, checkoutgrpc.MapFinancialCoreDependencyError(lognoop.New(), op, err)
	}
	payout, allocation, attempt := uuid.New(), uuid.New(), uuid.New()
	out := extmerchantsettlement.SettlementAcceptance{AllocationID: allocation.String(), PayoutID: payout.String(), PayoutAttemptID: attempt.String()}
	state := extmerchantsettlement.PayoutStatus(outcome)
	if outcome == lostResponse {
		state = extmerchantsettlement.PayoutRequested
	}
	if !state.IsValid() {
		return zero, invalid(op, "invalid fixture payout state")
	}
	now := c.clock.Now().UTC()
	c.settlementPayouts[payout] = extmerchantsettlement.PayoutStatusObservation{PayoutID: payout, AllocationID: allocation, AttemptID: &attempt, Status: state, ChangedAt: &now}
	ent.settlementAllocated += in.AmountMinor // never released after failure, cancellation, or reversal
	c.settlementRequests[in.RequestID] = receipt[extmerchantsettlement.SettlementAcceptance]{digest, out}
	if outcome == lostResponse {
		return zero, lostResponseFailure()
	}
	return out, nil
}

func (c *Client) GetSettlementPayoutStatus(ctx context.Context, id uuid.UUID) (extmerchantsettlement.PayoutStatusObservation, error) {
	const op = "financialcorefake.Client.GetSettlementPayoutStatus"
	if err := ctx.Err(); err != nil {
		return extmerchantsettlement.PayoutStatusObservation{}, err
	}
	if _, err := fakerules.Select(ctx, c.rules, businesssettlementv1.SettlementPayoutStatusService_GetSettlementPayoutStatus_FullMethodName, &businesssettlementv1.GetSettlementPayoutStatusRequest{PayoutId: id.String()}, "state"); err != nil {
		return extmerchantsettlement.PayoutStatusObservation{}, checkoutgrpc.MapFinancialCoreDependencyError(lognoop.New(), op, err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out, ok := c.settlementPayouts[id]
	if !ok {
		return out, notFound(op)
	}
	if out.AttemptID != nil {
		copyID := *out.AttemptID
		out.AttemptID = &copyID
	}
	if out.ChangedAt != nil {
		copyTime := *out.ChangedAt
		out.ChangedAt = &copyTime
	}
	return out, nil
}
