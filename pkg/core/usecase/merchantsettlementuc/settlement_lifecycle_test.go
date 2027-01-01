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
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type pointTestPeer struct {
	failFirst       bool
	positionCalls   []extmerchantsettlement.NewPositionCommand
	requests        []extmerchantsettlement.SettlementCommand
	lookupCalls     []model.ExternalMerchantEntitlementID
	lookupResult    extmerchantsettlement.PositionLookupResult
	lookupErr       error
	activateErr     error
	lookupResponses []extmerchantsettlement.PositionLookupResult
}

func (p *pointTestPeer) GetSettlementPayoutStatus(context.Context, uuid.UUID) (extmerchantsettlement.PayoutStatusObservation, error) {
	return extmerchantsettlement.PayoutStatusObservation{}, extmerchantsettlement.ErrNotSupported
}

func (p *pointTestPeer) LookupSettlementPosition(_ context.Context, id model.ExternalMerchantEntitlementID) (extmerchantsettlement.PositionLookupResult, error) {
	p.lookupCalls = append(p.lookupCalls, id)
	if len(p.lookupResponses) > 0 {
		out := p.lookupResponses[0]
		p.lookupResponses = p.lookupResponses[1:]
		return out, p.lookupErr
	}

	if p.lookupResult.Outcome == "" && p.lookupErr == nil {
		return extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupNoActive}, nil
	}

	return p.lookupResult, p.lookupErr
}

func (p *pointTestPeer) ActivateNewPosition(_ context.Context, in extmerchantsettlement.NewPositionCommand) (extmerchantsettlement.SettlementPosition, error) {
	p.positionCalls = append(p.positionCalls, in)
	if p.failFirst && len(p.positionCalls) == 1 {
		return extmerchantsettlement.SettlementPosition{}, context.DeadlineExceeded
	}

	if p.activateErr != nil {
		return extmerchantsettlement.SettlementPosition{}, p.activateErr
	}

	accepted := extmerchantsettlement.SettlementPosition{ID: in.PositionID, Version: 2}
	p.lookupResult = extmerchantsettlement.PositionLookupResult{Outcome: extmerchantsettlement.PositionLookupActive, Position: accepted}
	return accepted, nil
}

func (p *pointTestPeer) RequestSettlement(_ context.Context, in extmerchantsettlement.SettlementCommand) (extmerchantsettlement.SettlementAcceptance, error) {
	p.requests = append(p.requests, in)
	if p.failFirst && len(p.requests) == 1 {
		return extmerchantsettlement.SettlementAcceptance{}, context.DeadlineExceeded
	}

	return fakePayoutAcceptance(in.RequestID), nil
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
	verifySettlementLifecycle(t, h.useCase(defaultSettings("worker")).pool, pointTestReceipts{}, NewMemoryExecutions())
}

func TestSettlementActivationTimeoutReplaysExactCommand(t *testing.T) {
	t.Parallel()

	h := newHarness(t, settlementAzarFifth)
	peer := &pointTestPeer{failFirst: true}
	executions := NewMemoryExecutions()
	pool := h.useCase(defaultSettings("worker")).pool
	clk := adapterclock.NewFixed(time.Unix(1000, 0), time.UTC)
	worker, err := NewSettlementLifecycle(
		pool,
		pointTestReceipts{},
		executions,
		clk,
		peer,
		"confirmed-payout-provider",
	)
	require.NoError(t, err)

	posJournal := SettlementJournalKey{CommandID: uuid.New(), ReceiptID: uuid.New()}
	position := PositionActivationIntent{
		Journal:    posJournal,
		ContractID: model.ContractID(uuid.New()),
		Command: extmerchantsettlement.NewPositionCommand{
			RequestID: posJournal.CommandID, PositionID: uuid.New(),
			MerchantID: model.ExternalMerchantID(uuid.New()), EntitlementID: "912b4b07-981c-5281-b287-f14ad88800e1",
		},
	}
	seedPointEntitlement(t, pool, executions, position, model.SettlementDestinationReference{}, clk.Now())
	_, err = worker.activateNewPosition(context.Background(), position, nil)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	accepted, err := worker.activateNewPosition(context.Background(), position, nil)
	require.NoError(t, err)
	require.Equal(t, position.Command.PositionID, accepted.ID)
	require.Len(t, peer.positionCalls, 2)
	require.Equal(t, peer.positionCalls[0], peer.positionCalls[1])
}

func verifySettlementLifecycle(
	t *testing.T,
	pool repo.Pool,
	receipts repo.CommandReceipts,
	executions repo.FinancialCommandExecutions,
) {
	t.Helper()

	ctx := context.Background()
	peer := &pointTestPeer{}
	clk := adapterclock.NewFixed(time.Unix(1000, 0), time.UTC)
	newWorker := func(provider string) *SettlementLifecycle {
		worker, err := NewSettlementLifecycle(pool, receipts, executions, clk, peer, provider)
		require.NoError(t, err)

		return worker
	}
	worker := newWorker("confirmed-payout-provider")
	posJournal := SettlementJournalKey{CommandID: uuid.New(), ReceiptID: uuid.New()}
	position := PositionActivationIntent{
		Journal:    posJournal,
		ContractID: model.ContractID(uuid.New()),
		Command: extmerchantsettlement.NewPositionCommand{
			RequestID: posJournal.CommandID, PositionID: uuid.New(),
			MerchantID: model.ExternalMerchantID(uuid.New()), EntitlementID: "912b4b07-981c-5281-b287-f14ad88800e1",
		},
	}
	intent := SettlementPayoutIntent{
		Journal:    SettlementJournalKey{CommandID: uuid.New(), ReceiptID: uuid.New()},
		MerchantID: position.Command.MerchantID, ContractID: position.ContractID,
		EntitlementID: mustPointEntitlement(t, position.Command.EntitlementID),
		InstallmentID: model.MerchantSettlementInstallmentID(uuid.New()),
		Destination:   model.SettlementDestinationReference{ID: model.ExternalSettlementDestinationID(uuid.New()), Version: 7, ObservedAt: time.Unix(1000, 0).UTC()},
		Currency:      model.Currency("IRR"), AmountMinor: 125,
	}
	_, err := worker.RequestSettlement(ctx, intent)
	require.Error(t, err)
	require.Empty(t, peer.requests)

	seedPointEntitlement(t, pool, executions, position, intent.Destination, clk.Now())
	acceptedPosition, err := worker.activateNewPosition(ctx, position, nil)
	require.NoError(t, err)
	require.EqualValues(t, 2, acceptedPosition.Version)
	require.Len(t, peer.positionCalls, 1)

	restarted := newWorker("confirmed-payout-provider")
	equivalent := position
	equivalent.Command.EntitlementID = strings.ToUpper(position.Command.EntitlementID)
	replayedPosition, err := restarted.activateNewPosition(ctx, equivalent, nil)
	require.NoError(t, err)
	require.Equal(t, acceptedPosition, replayedPosition)
	require.Len(t, peer.positionCalls, 1)

	accepted, err := restarted.RequestSettlement(ctx, intent)
	require.NoError(t, err)
	require.Equal(t, fakePayoutAcceptance(intent.Journal.CommandID).PayoutID, accepted.PayoutID)
	require.Len(t, peer.requests, 1)

	changed := intent
	changed.Destination.Version++
	_, err = restarted.RequestSettlement(ctx, changed)
	require.Error(t, err)
	changed.Journal = SettlementJournalKey{CommandID: uuid.New(), ReceiptID: uuid.New()}
	_, err = restarted.RequestSettlement(ctx, changed)
	require.Error(t, err)
	// Configuration changes apply only to new requests. A previously
	// accepted command recovers its original provider and exact receipt.
	otherProviderReplay, err := newWorker("other-provider").RequestSettlement(ctx, intent)
	require.NoError(t, err)
	require.Equal(t, accepted, otherProviderReplay)
	require.Len(t, peer.requests, 1)
	require.Equal(t, "confirmed-payout-provider", peer.requests[0].ProviderCode)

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
	pool := h.useCase(defaultSettings("worker")).pool
	destination := model.SettlementDestinationReference{ID: model.ExternalSettlementDestinationID(uuid.New()), Version: 1, ObservedAt: clk.Now()}
	worker, err := NewSettlementLifecycle(
		pool,
		pointTestReceipts{},
		executions,
		clk,
		peer,
		"confirmed-payout-provider",
	)
	require.NoError(t, err)
	key := SettlementJournalKey{CommandID: uuid.New(), ReceiptID: uuid.New()}
	position := PositionActivationIntent{
		Journal:    key,
		ContractID: model.ContractID(uuid.New()),
		Command: extmerchantsettlement.NewPositionCommand{
			RequestID: key.CommandID, PositionID: uuid.New(),
			MerchantID: model.ExternalMerchantID(uuid.New()), EntitlementID: "912b4b07-981c-5281-b287-f14ad88800e1",
		},
	}
	seedPointEntitlement(t, pool, executions, position, destination, clk.Now())
	_, err = worker.activateNewPosition(ctx, position, nil)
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
	_, err = worker.activateNewPosition(ctx, position, nil)
	require.ErrorIs(t, err, commandreceipt.ErrFinancialEvidenceConflict)
	_, err = worker.RequestSettlement(ctx, SettlementPayoutIntent{
		Journal:    SettlementJournalKey{CommandID: uuid.New(), ReceiptID: uuid.New()},
		MerchantID: position.Command.MerchantID, ContractID: position.ContractID,
		EntitlementID: mustPointEntitlement(t, position.Command.EntitlementID),
		InstallmentID: model.MerchantSettlementInstallmentID(uuid.New()),
		Destination:   destination,
		Currency:      model.Currency("IRR"), AmountMinor: 125,
	})
	require.ErrorIs(t, err, commandreceipt.ErrFinancialEvidenceConflict)
	require.Len(t, peer.positionCalls, 1)
	require.Empty(t, peer.requests)
}

func TestPointPositionRejectsMissingEntitlement(t *testing.T) {
	t.Parallel()

	h := newHarness(t, settlementAzarFifth)
	peer := &pointTestPeer{}
	worker, err := NewSettlementLifecycle(
		h.useCase(defaultSettings("worker")).pool,
		pointTestReceipts{},
		NewMemoryExecutions(),
		adapterclock.NewFixed(time.Unix(1000, 0), time.UTC),
		peer,
		"confirmed-payout-provider",
	)
	require.NoError(t, err)
	key := SettlementJournalKey{CommandID: uuid.New(), ReceiptID: uuid.New()}
	_, err = worker.activateNewPosition(context.Background(), PositionActivationIntent{
		Journal:    key,
		ContractID: model.ContractID(uuid.New()),
		Command: extmerchantsettlement.NewPositionCommand{
			RequestID: key.CommandID, PositionID: uuid.New(),
			MerchantID: model.ExternalMerchantID(uuid.New()), EntitlementID: uuid.NewString(),
		},
	}, nil)
	require.Error(t, err)
	require.Empty(t, peer.positionCalls)
}

func mustPointEntitlement(t *testing.T, value string) model.ExternalMerchantEntitlementID {
	t.Helper()
	id, err := model.ParseExternalMerchantEntitlementID(value)
	require.NoError(t, err)
	return id
}

func seedPointEntitlement(
	t *testing.T,
	pool repo.Pool,
	executions repo.FinancialCommandExecutions,
	position PositionActivationIntent,
	destination model.SettlementDestinationReference,
	now time.Time,
) {
	t.Helper()

	version := int64(1)
	input := extcheckoutpayment.RecordMerchantEntitlementInput{
		SourceType: "bnpl_contract", SourceID: position.ContractID.String(), SourceVersion: &version,
		ExternalMerchantID: position.Command.MerchantID.String(), Currency: "IRR",
		SettlementDestination: &destination,
	}
	result := commandreceipt.MerchantEntitlementEvidence{
		MerchantEntitlementID: mustPointEntitlement(t, position.Command.EntitlementID), RecognizedAt: now,
	}
	_, err := commandreceipt.RunExclusive(
		context.Background(),
		pool,
		executions,
		commandreceipt.ExecutionRequest{
			CommandID: commandreceipt.MerchantEntitlementCommandID(position.ContractID),
			Operation: commandreceipt.MerchantEntitlementOperation,
			Clock:     adapterclock.NewFixed(now, time.UTC), Intent: input,
		},
		func(context.Context) (commandreceipt.MerchantEntitlementEvidence, error) { return result, nil },
	)
	require.NoError(t, err)
}

func conflictPointExecution(
	t *testing.T,
	pool repo.Pool,
	executions repo.FinancialCommandExecutions,
	id uuid.UUID,
	result json.RawMessage,
	now time.Time,
) {
	t.Helper()
	err := pool.Conn(context.Background(), func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			row, err := executions.Lock(ctx, tx, id)
			if err != nil {
				return err
			}

			var tokens map[string]uuid.UUID
			err = json.Unmarshal(row.DispatchTokens, &tokens)
			if err != nil {
				return err
			}

			conflict, err := executions.ReconcileAuthoritativeResult(ctx, tx, repo.FinancialCommandObservation{
				CommandID: id, Operation: row.Operation, Fingerprint: row.Fingerprint,
				Generation: row.Generation, LeaseToken: tokens["1"], Result: result,
			}, now)
			require.True(t, conflict)

			return err
		})
	})
	require.NoError(t, err)
}

func verifySharedPositionEntitlementFencing(
	t *testing.T,
	pool repo.Pool,
	receipts repo.CommandReceipts,
	executions repo.FinancialCommandExecutions,
) {
	t.Helper()
	ctx := context.Background()
	clk := adapterclock.NewFixed(time.Unix(1000, 0), time.UTC)
	peer := &pointTestPeer{}
	newWorker := func() *SettlementLifecycle {
		worker, err := NewSettlementLifecycle(pool, receipts, executions, clk, peer, "confirmed-payout-provider")
		require.NoError(t, err)
		return worker
	}
	merchant := model.ExternalMerchantID(uuid.New())
	destination := model.SettlementDestinationReference{
		ID: model.ExternalSettlementDestinationID(uuid.New()), Version: 1, ObservedAt: clk.Now(),
	}
	makePosition := func() PositionActivationIntent {
		key := SettlementJournalKey{CommandID: uuid.New(), ReceiptID: uuid.New()}
		return PositionActivationIntent{
			Journal: key, ContractID: model.ContractID(uuid.New()),
			Command: extmerchantsettlement.NewPositionCommand{
				RequestID: key.CommandID, PositionID: uuid.New(),
				MerchantID: merchant, EntitlementID: uuid.NewString(),
			},
		}
	}
	origin := makePosition()
	seedPointEntitlement(t, pool, executions, origin, destination, clk.Now())
	badActivation := makePosition()
	seedPointEntitlement(t, pool, executions, badActivation, destination, clk.Now())
	conflictPointExecution(t, pool, executions, commandreceipt.MerchantEntitlementCommandID(badActivation.ContractID), json.RawMessage(`{"MerchantEntitlementID":"`+uuid.NewString()+`"}`), clk.Now())
	_, err := newWorker().activateNewPosition(ctx, badActivation, nil)
	require.ErrorIs(t, err, commandreceipt.ErrFinancialEvidenceConflict)
	require.Empty(t, peer.positionCalls)

	unrelated := origin
	unrelated.Journal = SettlementJournalKey{CommandID: uuid.New(), ReceiptID: uuid.New()}
	unrelated.Command.RequestID = unrelated.Journal.CommandID
	unrelated.Command.EntitlementID = uuid.NewString()
	_, err = newWorker().activateNewPosition(ctx, unrelated, nil)
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict))
	require.Empty(t, peer.positionCalls)
	_, err = newWorker().activateNewPosition(ctx, origin, nil)
	require.NoError(t, err)
	require.Len(t, peer.positionCalls, 1)

	other := makePosition()
	seedPointEntitlement(t, pool, executions, other, destination, clk.Now())
	makePayout := func(sale PositionActivationIntent) SettlementPayoutIntent {
		return SettlementPayoutIntent{
			Journal:    SettlementJournalKey{CommandID: uuid.New(), ReceiptID: uuid.New()},
			MerchantID: origin.Command.MerchantID, ContractID: sale.ContractID,
			EntitlementID: mustPointEntitlement(t, sale.Command.EntitlementID),
			InstallmentID: model.MerchantSettlementInstallmentID(uuid.New()),
			Destination:   destination, Currency: model.Currency("IRR"), AmountMinor: 125,
		}
	}
	// The initial sale becomes conflicted after activation. Existing Position
	// stays authoritative for independent, healthy sales at the same merchant.
	conflictPointExecution(t, pool, executions, commandreceipt.MerchantEntitlementCommandID(origin.ContractID), json.RawMessage(`{"MerchantEntitlementID":"`+uuid.NewString()+`"}`), clk.Now())
	payoutA := makePayout(origin)
	_, err = newWorker().RequestSettlement(ctx, payoutA)
	require.ErrorIs(t, err, commandreceipt.ErrFinancialEvidenceConflict)
	require.Empty(t, peer.requests)

	mismatched := makePayout(other)
	mismatched.EntitlementID = payoutA.EntitlementID
	_, err = newWorker().RequestSettlement(ctx, mismatched)
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict))
	require.Empty(t, peer.requests)

	// Correct the invalid pre-dispatch command for the same installment, not a
	// new installment. No RPC was attempted for the incorrect entitlement.
	payoutB := mismatched
	payoutB.EntitlementID = mustPointEntitlement(t, other.Command.EntitlementID)
	payoutB.Journal = SettlementJournalKey{CommandID: uuid.New(), ReceiptID: uuid.New()}
	_, err = newWorker().RequestSettlement(ctx, payoutB)
	require.NoError(t, err)
	require.Len(t, peer.requests, 1)
	require.Equal(t, other.Command.EntitlementID, peer.requests[0].EntitlementID)
	require.Equal(t, other.ContractID.String(), peer.requests[0].SourceID)
	require.Equal(t, origin.Command.PositionID, peer.requests[0].Position.ID)

	conflictPointExecution(t, pool, executions, origin.Journal.CommandID, json.RawMessage(`{"Version":3}`), clk.Now())
	_, err = newWorker().RequestSettlement(ctx, payoutB)
	require.ErrorIs(t, err, commandreceipt.ErrFinancialEvidenceConflict)
	_, err = newWorker().RequestSettlement(ctx, makePayout(other))
	require.ErrorIs(t, err, commandreceipt.ErrFinancialEvidenceConflict)
	require.Len(t, peer.requests, 1)
	_, err = newWorker().RequestSettlement(ctx, makePayout(origin))
	require.ErrorIs(t, err, commandreceipt.ErrFinancialEvidenceConflict)
	require.Len(t, peer.requests, 1)
}

func TestPointSettlementSharedPositionEntitlementFencing(t *testing.T) {
	t.Parallel()
	h := newHarness(t, settlementAzarFifth)
	verifySharedPositionEntitlementFencing(t, h.useCase(defaultSettings("worker")).pool, pointTestReceipts{}, NewMemoryExecutions())
}

func fakePayoutAcceptance(id uuid.UUID) extmerchantsettlement.SettlementAcceptance {
	return extmerchantsettlement.SettlementAcceptance{
		AllocationID:    uuid.NewSHA1(id, []byte("allocation")).String(),
		PayoutID:        uuid.NewSHA1(id, []byte("payout")).String(),
		PayoutAttemptID: uuid.NewSHA1(id, []byte("attempt")).String(),
	}
}
