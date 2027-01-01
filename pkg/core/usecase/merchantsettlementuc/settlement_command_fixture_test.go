package merchantsettlementuc

import (
	"context"

	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// The standalone command-integrity tests intentionally use synthetic contract
// and installment IDs to exercise the journal in isolation. Their no-op guard
// exists only in test builds; production sends require the real worker fence.
func commandFixtureGuard(context.Context, repo.Tx) error { return nil }

func (w *SettlementLifecycle) RequestSettlement(ctx context.Context, intent SettlementPayoutIntent) (extmerchantsettlement.SettlementAcceptance, error) {
	return w.requestSettlement(ctx, intent, commandFixtureGuard, commandFixtureGuard)
}

func (w *SettlementLifecycle) ResolvePosition(ctx context.Context, intent PositionLookupIntent) (PositionLookupEvidence, error) {
	return w.resolvePosition(ctx, intent, commandFixtureGuard)
}

func (w *SettlementLifecycle) activateNewPosition(ctx context.Context, intent PositionActivationIntent, observation *PositionLookupEvidence) (extmerchantsettlement.SettlementPosition, error) {
	return w.authorizePositionActivation(ctx, intent, observation, commandFixtureGuard)
}
