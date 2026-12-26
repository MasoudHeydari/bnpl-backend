package merchantsettlementuc

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type pointTestPeer struct {
	failFirst     bool
	positionCalls []extmerchantsettlement.NewPositionCommand
	requests      []extmerchantsettlement.SettlementCommand
}

func (p *pointTestPeer) ActivateNewPosition(_ context.Context, in extmerchantsettlement.NewPositionCommand) (extmerchantsettlement.SettlementPosition, error) {
	p.positionCalls = append(p.positionCalls, in)
	if p.failFirst && len(p.positionCalls) == 1 {
		return extmerchantsettlement.SettlementPosition{}, context.DeadlineExceeded
	}

	return extmerchantsettlement.SettlementPosition{ID: in.PositionID, Version: 2}, nil
}

func (p *pointTestPeer) RequestSettlement(_ context.Context, in extmerchantsettlement.SettlementCommand) (extmerchantsettlement.SettlementAcceptance, error) {
	p.requests = append(p.requests, in)
	if p.failFirst && len(p.requests) == 1 {
		return extmerchantsettlement.SettlementAcceptance{}, context.DeadlineExceeded
	}

	return extmerchantsettlement.SettlementAcceptance{AllocationID: "allocation", PayoutID: "payout", PayoutAttemptID: "attempt"}, nil
}

type pointTestReceipts map[uuid.UUID]repo.CommandReceipt

func (r pointTestReceipts) Read(_ context.Context, _ repo.Conn, id uuid.UUID) (repo.CommandReceipt, error) {
	v, found := r[id]
	if !found {
		return repo.CommandReceipt{}, cerr.ResourceNotFound(nil)
	}

	return v, nil
}

func (r pointTestReceipts) Lock(context.Context, repo.Tx, uuid.UUID) error { return nil }

func (r pointTestReceipts) Get(ctx context.Context, _ repo.Tx, id uuid.UUID) (repo.CommandReceipt, error) {
	return r.Read(ctx, nil, id)
}

func (r pointTestReceipts) Insert(_ context.Context, _ repo.Tx, receipt repo.CommandReceipt) error {
	r[receipt.ID] = receipt

	return nil
}

func TestPointSettlementRequiresPositionReceiptAndReplaysExactCommands(t *testing.T) {
	t.Parallel()

	h := newHarness(t, settlementAzarFifth)
	verifyPointSettlementLifecycle(t, h.useCase(defaultSettings("worker")).pool, pointTestReceipts{}, NewMemoryExecutions())
}

func TestPointSettlementTimeoutDoesNotReplayAmbiguousCommand(t *testing.T) {
	t.Parallel()

	h := newHarness(t, settlementAzarFifth)
	peer := &pointTestPeer{failFirst: true}
	executions := NewMemoryExecutions()
	worker, err := NewPointLifecycle(
		h.useCase(defaultSettings("worker")).pool,
		pointTestReceipts{},
		executions,
		adapterclock.NewFixed(time.Unix(1000, 0), time.UTC),
		peer,
		"confirmed-payout-provider",
	)
	require.NoError(t, err)

	posJournal := PointJournalKey{CommandID: uuid.New(), ReceiptID: uuid.New()}
	position := PointPositionIntent{
		Journal: posJournal,
		Command: extmerchantsettlement.NewPositionCommand{
			RequestID: posJournal.CommandID, PositionID: uuid.New(),
			MerchantID: model.ExternalMerchantID(uuid.New()), EntitlementID: "912b4b07-981c-5281-b287-f14ad88800e1",
		},
	}
	_, err = worker.ActivateNewPosition(context.Background(), position)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	_, err = worker.ActivateNewPosition(context.Background(), position)
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "%v", err)
	require.Len(t, peer.positionCalls, 1)
}

func verifyPointSettlementLifecycle(
	t *testing.T,
	pool repo.Pool,
	receipts repo.CommandReceipts,
	executions repo.FinancialCommandExecutions,
) {
	t.Helper()

	ctx := context.Background()
	peer := &pointTestPeer{}
	clk := adapterclock.NewFixed(time.Unix(1000, 0), time.UTC)
	newWorker := func(provider string) *PointLifecycle {
		worker, err := NewPointLifecycle(pool, receipts, executions, clk, peer, provider)
		require.NoError(t, err)

		return worker
	}
	worker := newWorker("confirmed-payout-provider")
	posJournal := PointJournalKey{CommandID: uuid.New(), ReceiptID: uuid.New()}
	position := PointPositionIntent{
		Journal: posJournal,
		Command: extmerchantsettlement.NewPositionCommand{
			RequestID: posJournal.CommandID, PositionID: uuid.New(),
			MerchantID: model.ExternalMerchantID(uuid.New()), EntitlementID: "912b4b07-981c-5281-b287-f14ad88800e1",
		},
	}
	intent := PointPayoutIntent{
		Journal:  PointJournalKey{CommandID: uuid.New(), ReceiptID: uuid.New()},
		Position: position, ContractID: model.ContractID(uuid.New()),
		InstallmentID: model.MerchantSettlementInstallmentID(uuid.New()),
		Destination:   model.SettlementDestinationReference{ID: model.ExternalSettlementDestinationID(uuid.New()), Version: 7, ObservedAt: time.Unix(1000, 0).UTC()},
		Currency:      model.Currency("IRR"), AmountMinor: 125,
	}
	_, err := worker.RequestSettlement(ctx, intent)
	require.Error(t, err)
	require.Empty(t, peer.requests)

	acceptedPosition, err := worker.ActivateNewPosition(ctx, position)
	require.NoError(t, err)
	require.EqualValues(t, 2, acceptedPosition.Version)
	require.Len(t, peer.positionCalls, 1)

	restarted := newWorker("confirmed-payout-provider")
	equivalent := position
	equivalent.Command.EntitlementID = strings.ToUpper(position.Command.EntitlementID)
	replayedPosition, err := restarted.ActivateNewPosition(ctx, equivalent)
	require.NoError(t, err)
	require.Equal(t, acceptedPosition, replayedPosition)
	require.Len(t, peer.positionCalls, 1)

	accepted, err := restarted.RequestSettlement(ctx, intent)
	require.NoError(t, err)
	require.Equal(t, "payout", accepted.PayoutID)
	require.Len(t, peer.requests, 1)

	changed := intent
	changed.Destination.Version++
	_, err = restarted.RequestSettlement(ctx, changed)
	require.Error(t, err)
	changed.Journal = PointJournalKey{CommandID: uuid.New(), ReceiptID: uuid.New()}
	_, err = restarted.RequestSettlement(ctx, changed)
	require.Error(t, err)
	_, err = newWorker("other-provider").RequestSettlement(ctx, intent)
	require.Error(t, err)
	require.Len(t, peer.requests, 1)

	replayed, err := newWorker("confirmed-payout-provider").RequestSettlement(ctx, intent)
	require.NoError(t, err)
	require.Equal(t, accepted, replayed)
	require.Len(t, peer.requests, 1)
}

func TestPointSettlementReceiptDoesNotBypassFinancialConflict(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	h := newHarness(t, settlementAzarFifth)
	peer := &pointTestPeer{}
	executions := NewMemoryExecutions()
	clk := adapterclock.NewFixed(time.Unix(1000, 0), time.UTC)
	worker, err := NewPointLifecycle(
		h.useCase(defaultSettings("worker")).pool,
		pointTestReceipts{},
		executions,
		clk,
		peer,
		"confirmed-payout-provider",
	)
	require.NoError(t, err)
	key := PointJournalKey{CommandID: uuid.New(), ReceiptID: uuid.New()}
	position := PointPositionIntent{
		Journal: key,
		Command: extmerchantsettlement.NewPositionCommand{
			RequestID: key.CommandID, PositionID: uuid.New(),
			MerchantID: model.ExternalMerchantID(uuid.New()), EntitlementID: "912b4b07-981c-5281-b287-f14ad88800e1",
		},
	}
	_, err = worker.ActivateNewPosition(ctx, position)
	require.NoError(t, err)
	row, err := executions.Lock(ctx, nil, key.CommandID)
	require.NoError(t, err)
	var tokens map[string]uuid.UUID
	require.NoError(t, json.Unmarshal(row.DispatchTokens, &tokens))
	conflict, err := executions.ReconcileAuthoritativeResult(ctx, nil, repo.FinancialCommandObservation{
		CommandID: key.CommandID, Operation: row.Operation, Fingerprint: row.Fingerprint,
		Generation: row.Generation, LeaseToken: tokens["1"], Result: json.RawMessage(`{"version":3}`),
	}, clk.Now())
	require.NoError(t, err)
	require.True(t, conflict)
	_, err = worker.ActivateNewPosition(ctx, position)
	require.ErrorIs(t, err, commandreceipt.ErrFinancialEvidenceConflict)
	_, err = worker.RequestSettlement(ctx, PointPayoutIntent{
		Journal:  PointJournalKey{CommandID: uuid.New(), ReceiptID: uuid.New()},
		Position: position, ContractID: model.ContractID(uuid.New()),
		InstallmentID: model.MerchantSettlementInstallmentID(uuid.New()),
		Destination:   model.SettlementDestinationReference{ID: model.ExternalSettlementDestinationID(uuid.New()), Version: 1, ObservedAt: clk.Now()},
		Currency:      model.Currency("IRR"), AmountMinor: 125,
	})
	require.ErrorIs(t, err, commandreceipt.ErrFinancialEvidenceConflict)
	require.Len(t, peer.positionCalls, 1)
	require.Empty(t, peer.requests)
}
