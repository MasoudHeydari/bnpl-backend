package merchantsettlementuc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type partialPayoutPeer struct {
	pointTestPeer
	partial extmerchantsettlement.SettlementAcceptance
	failure error
	final   extmerchantsettlement.SettlementAcceptance
}

func (p *partialPayoutPeer) RequestSettlement(_ context.Context, in extmerchantsettlement.SettlementCommand) (extmerchantsettlement.SettlementAcceptance, error) {
	p.requests = append(p.requests, in)
	if len(p.requests) == 1 {
		return p.partial, p.failure
	}

	return p.final, nil
}

func TestSharedPayoutUsesCurrentPositionAndExactReplay(t *testing.T) {
	t.Parallel()
	h := newHarness(t, settlementAzarFifth)
	verifySharedPayout(t, h.useCase(defaultSettings("worker")).pool, pointTestReceipts{}, NewMemoryExecutions())
}

func verifySharedPayout(
	t *testing.T,
	pool repo.Pool,
	receipts repo.CommandReceipts,
	executions repo.FinancialCommandExecutions,
) {
	t.Helper()
	ctx := t.Context()
	clk := adapterclock.NewFixed(time.Unix(1000, 0), time.UTC)
	destination := model.SettlementDestinationReference{ID: model.ExternalSettlementDestinationID(uuid.New()), Version: 3, ObservedAt: clk.Now()}
	mkIntent := func() SettlementPayoutIntent {
		intent := SettlementPayoutIntent{
			Journal:    SettlementJournalKey{CommandID: uuid.New(), ReceiptID: uuid.New()},
			MerchantID: model.ExternalMerchantID(uuid.New()), ContractID: model.ContractID(uuid.New()),
			EntitlementID: mustPointEntitlement(t, uuid.NewString()),
			InstallmentID: model.MerchantSettlementInstallmentID(uuid.New()),
			Destination:   destination, Currency: model.Currency("IRR"), AmountMinor: 125,
		}
		seedPointEntitlement(t, pool, executions, PositionActivationIntent{
			ContractID: intent.ContractID,
			Command: extmerchantsettlement.NewPositionCommand{
				EntitlementID: intent.EntitlementID.String(), MerchantID: intent.MerchantID,
			},
		}, destination, clk.Now())
		return intent
	}
	newWorker := func(peer extmerchantsettlement.BusinessSettlementClient) *SettlementLifecycle {
		worker, err := NewSettlementLifecycle(
			pool,
			receipts,
			executions,
			clk,
			peer,
			"confirmed-payout-provider",
		)
		require.NoError(t, err)
		return worker
	}
	// A permanent rejection remains a durable review outcome across workers.
	for _, failureClass := range []extcheckoutpayment.FailureClass{extcheckoutpayment.FailureClassPermanentFailedPrecondition, extcheckoutpayment.FailureClassPermanentConflict} {
		intent := mkIntent()
		peer := &partialPayoutPeer{
			pointTestPeer: pointTestPeer{lookupResult: extmerchantsettlement.PositionLookupResult{
				Outcome:  extmerchantsettlement.PositionLookupActive,
				Position: extmerchantsettlement.SettlementPosition{ID: uuid.New(), Version: 2},
			}},
			failure: extcheckoutpayment.NewFailure(failureClass, errors.New("permanent rejection")),
			final:   fakePayoutAcceptance(intent.Journal.CommandID),
		}
		_, err := newWorker(peer).RequestSettlement(ctx, intent)
		require.Error(t, err)
		_, err = newWorker(peer).RequestSettlement(ctx, intent)
		require.Error(t, err)
		var classified *extcheckoutpayment.ClassifiedFailure
		require.ErrorAs(t, err, &classified)
		require.Equal(t, failureClass, classified.Class)
		require.Len(t, peer.requests, 1, "permanent rejection does not authorize another send")
		require.Len(t, peer.lookupCalls, 1)
	}
	for _, conflict := range []bool{false, true} {
		intent := mkIntent()
		current := extmerchantsettlement.PositionLookupResult{
			Outcome:  extmerchantsettlement.PositionLookupActive,
			Position: extmerchantsettlement.SettlementPosition{ID: uuid.New(), Version: 19},
		}
		acceptance := fakePayoutAcceptance(intent.Journal.CommandID)
		peer := &partialPayoutPeer{
			pointTestPeer: pointTestPeer{lookupResult: current},
			partial:       extmerchantsettlement.SettlementAcceptance{AllocationID: acceptance.AllocationID, PayoutID: "malformed"},
			final:         acceptance,
		}
		if conflict {
			peer.final.AllocationID = uuid.NewString()
		}

		worker := newWorker(peer)
		_, err := worker.RequestSettlement(ctx, intent)
		require.Error(t, err)
		require.Len(t, peer.requests, 1)
		require.Equal(t, current.Position, peer.requests[0].Position)
		require.Empty(t, peer.positionCalls, "remote-only Position must not produce an activation or a synthetic receipt")
		peer.lookupErr = context.DeadlineExceeded
		got, err := newWorker(peer).RequestSettlement(ctx, intent)
		require.Len(t, peer.requests, 2)
		require.Equal(t, peer.requests[0], peer.requests[1], "recovery must preserve the complete original request")
		require.Len(t, peer.lookupCalls, 1, "retry must not resolve a new position or version")
		if conflict {
			require.ErrorIs(t, err, commandreceipt.ErrFinancialEvidenceConflict)
			_, err = worker.RequestSettlement(ctx, intent)
			require.ErrorIs(t, err, commandreceipt.ErrFinancialEvidenceConflict)
		} else {
			require.NoError(t, err)
			require.Equal(t, acceptance, got)
			replay, err := worker.RequestSettlement(ctx, intent)
			require.NoError(t, err)
			require.Equal(t, got, replay)
		}

		require.Len(t, peer.requests, 2)
		changed := intent
		changed.AmountMinor++
		_, err = worker.RequestSettlement(ctx, changed)
		require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict))
		require.Len(t, peer.requests, 2)
	}
}
