package merchantsettlementuc

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestPositionLookupRequiresExactEntitlement(t *testing.T) {
	t.Parallel()
	h := newHarness(t, settlementAzarFifth)
	verifyPositionLookup(t, h.useCase(defaultSettings("worker")).pool, pointTestReceipts{}, NewMemoryExecutions())
}

func verifyPositionLookup(
	t *testing.T,
	pool repo.Pool,
	receipts repo.CommandReceipts,
	executions repo.FinancialCommandExecutions,
) {
	t.Helper()
	ctx := t.Context()
	clk := adapterclock.NewFixed(time.Unix(1000, 0), time.UTC)
	peer := &pointTestPeer{}
	worker, err := NewSettlementLifecycle(
		pool,
		receipts,
		executions,
		clk,
		peer,
		"confirmed-payout-provider",
	)
	require.NoError(t, err)
	entitlementID := mustPointEntitlement(t, uuid.NewString())
	sale := PositionLookupIntent{
		ContractID: model.ContractID(uuid.New()), MerchantID: model.ExternalMerchantID(uuid.New()), EntitlementID: entitlementID,
	}
	_, err = worker.LookupPosition(ctx, sale)
	require.Error(t, err)
	require.Empty(t, peer.lookupCalls)
	seedPointEntitlement(
		t,
		pool,
		executions,
		PositionActivationIntent{
			ContractID: sale.ContractID,
			Command: extmerchantsettlement.NewPositionCommand{
				EntitlementID: entitlementID.String(), MerchantID: sale.MerchantID,
			},
		},
		model.SettlementDestinationReference{},
		clk.Now(),
	)
	wrong := sale
	wrong.EntitlementID = mustPointEntitlement(t, uuid.NewString())
	_, err = worker.LookupPosition(ctx, wrong)
	require.Error(t, err)
	require.Empty(t, peer.lookupCalls)

	for _, out := range []extmerchantsettlement.PositionLookupResult{
		{Outcome: extmerchantsettlement.PositionLookupActive, Position: extmerchantsettlement.SettlementPosition{ID: uuid.New(), Version: 9}},
		{Outcome: extmerchantsettlement.PositionLookupNoActive},
		{Outcome: extmerchantsettlement.PositionLookupIneligible},
	} {
		peer.lookupResult = out
		evidence, err := worker.LookupPosition(ctx, sale)
		require.NoError(t, err)
		require.Equal(t, PositionLookupEvidence{Intent: sale, Result: out}, evidence)
	}

	peer.lookupResult = extmerchantsettlement.PositionLookupResult{
		Outcome:  extmerchantsettlement.PositionLookupActive,
		Position: extmerchantsettlement.SettlementPosition{Version: 2},
	}
	_, err = worker.LookupPosition(ctx, sale)
	require.Error(t, err)
	peer.lookupErr = context.DeadlineExceeded
	_, err = worker.LookupPosition(ctx, sale)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Len(t, peer.lookupCalls, 5)
	for _, id := range peer.lookupCalls {
		require.Equal(t, entitlementID, id)
	}

	// FC can have an eligible position, but that cannot bypass a conflict on
	// the entitlement of the sale which asked for it.
	conflictPointExecution(
		t,
		pool,
		executions,
		commandreceipt.MerchantEntitlementCommandID(sale.ContractID),
		json.RawMessage(`{"MerchantEntitlementID":"`+uuid.NewString()+`"}`),
		clk.Now(),
	)
	_, err = worker.LookupPosition(ctx, sale)
	require.ErrorIs(t, err, commandreceipt.ErrFinancialEvidenceConflict)
	require.Len(t, peer.lookupCalls, 5)
	require.Empty(t, peer.positionCalls)
	require.Empty(t, peer.requests)
}
