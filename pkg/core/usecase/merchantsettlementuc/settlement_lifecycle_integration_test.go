//go:build development && integration

package merchantsettlementuc

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financialcommandexecutionrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestPointSettlementDurableReplayPostgreSQL(t *testing.T) {
	f := newPGSettlementFixture(t, settlementTwoMonths)
	verifySettlementLifecycle(t, f.pool, commandreceiptrp.New(), financialcommandexecutionrp.New())
}

func TestPointSettlementSharedPositionEntitlementFencingPostgreSQL(t *testing.T) {
	f := newPGSettlementFixture(t, settlementTwoMonths)
	verifySharedPositionEntitlementFencing(t, f.pool, commandreceiptrp.New(), financialcommandexecutionrp.New())
}

var errBindingInjected = errors.New("injected settlement transaction failure")

type bindingFailureReceipts struct {
	repo.CommandReceipts
	operation string
}

func (s bindingFailureReceipts) Insert(ctx context.Context, tx repo.Tx, row repo.CommandReceipt) error {
	err := s.CommandReceipts.Insert(ctx, tx, row)
	if err != nil {
		return err
	}

	if row.Operation == s.operation {
		return errBindingInjected
	}

	return nil
}

type bindingFailureExecutions struct {
	repo.FinancialCommandExecutions
	step string
}

func (s bindingFailureExecutions) Claim(
	ctx context.Context,
	tx repo.Tx,
	id uuid.UUID,
	token uuid.UUID,
	now time.Time,
	lease time.Duration,
) (repo.FinancialCommandExecution, bool, error) {
	row, owned, err := s.FinancialCommandExecutions.Claim(ctx, tx, id, token, now, lease)
	if err == nil && s.step == "claim" {
		return row, owned, errBindingInjected
	}

	return row, owned, err
}

func (s bindingFailureExecutions) MarkDispatching(
	ctx context.Context,
	tx repo.Tx,
	id uuid.UUID,
	generation int64,
	token uuid.UUID,
	now time.Time,
) error {
	err := s.FinancialCommandExecutions.MarkDispatching(ctx, tx, id, generation, token, now)
	if err == nil && s.step == "dispatch" {
		return errBindingInjected
	}

	return err
}

func TestPointSettlementPreDispatchRollbackPostgreSQL(t *testing.T) {
	f := newPGSettlementFixture(t, settlementTwoMonths)
	ctx := f.ctx
	receipts := commandreceiptrp.New()
	executions := financialcommandexecutionrp.New()
	clk := adapterclock.NewFixed(time.Unix(1000, 0), time.UTC)
	peer := &pointTestPeer{}
	newWorker := func(r repo.CommandReceipts, e repo.FinancialCommandExecutions) *SettlementLifecycle {
		w, err := NewSettlementLifecycle(
			f.pool,
			r,
			e,
			clk,
			peer,
			"confirmed-payout-provider",
		)
		require.NoError(t, err)
		return w
	}
	position := PositionActivationIntent{
		Journal:    SettlementJournalKey{CommandID: uuid.New(), ReceiptID: uuid.New()},
		ContractID: model.ContractID(uuid.New()),
		Command: extmerchantsettlement.NewPositionCommand{
			PositionID: uuid.New(), MerchantID: model.ExternalMerchantID(uuid.New()),
			EntitlementID: uuid.NewString(),
		},
	}
	position.Command.RequestID = position.Journal.CommandID
	destination := model.SettlementDestinationReference{
		ID: model.ExternalSettlementDestinationID(uuid.New()), Version: 7, ObservedAt: clk.Now(),
	}
	seedPointEntitlement(t, f.pool, executions, position, destination, clk.Now())
	w := newWorker(receipts, executions)
	_, err := w.activateNewPosition(ctx, position, nil)
	require.NoError(t, err)

	for _, name := range []string{"destination", "destination_version", "entitlement", "missing_prerequisite", "binding", "journal", "claim", "dispatch"} {
		t.Run(name, func(t *testing.T) {
			intent := SettlementPayoutIntent{
				Journal:    SettlementJournalKey{CommandID: uuid.New(), ReceiptID: uuid.New()},
				MerchantID: position.Command.MerchantID, ContractID: position.ContractID,
				EntitlementID: mustPointEntitlement(t, position.Command.EntitlementID),
				InstallmentID: model.MerchantSettlementInstallmentID(uuid.New()),
				Destination:   destination, Currency: model.Currency("IRR"), AmountMinor: 125,
			}
			bad := intent
			failed := w
			switch name {
			case "destination":
				bad.Destination.ID = model.ExternalSettlementDestinationID(uuid.New())

			case "destination_version":
				bad.Destination.Version++

			case "entitlement":
				bad.EntitlementID = mustPointEntitlement(t, uuid.NewString())

			case "missing_prerequisite":
				bad.ContractID = model.ContractID(uuid.New())
				intent.ContractID = bad.ContractID

			case "binding":
				failed = newWorker(bindingFailureReceipts{receipts, "merchant_settlement.installment_binding"}, executions)

			case "journal":
				failed = newWorker(bindingFailureReceipts{receipts, settlementPayoutCommand}, executions)

			case "claim", "dispatch":
				failed = newWorker(receipts, bindingFailureExecutions{executions, name})
			}

			before := len(peer.requests)
			_, err := failed.RequestSettlement(ctx, bad)
			require.Error(t, err)
			require.Len(t, peer.requests, before)
			slot := uuid.NewSHA1(uuid.NameSpaceOID, []byte("bnpl.merchant-settlement.installment.v1:"+intent.InstallmentID.String()))
			err = f.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
				for _, id := range []uuid.UUID{slot, intent.Journal.CommandID, intent.Journal.ReceiptID} {
					_, err := receipts.Read(ctx, conn, id)
					require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "unexpected receipt: %v", err)
				}
				return nil
			})
			require.NoError(t, err)
			err = f.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
				return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
					_, err := executions.Lock(ctx, tx, intent.Journal.CommandID)
					require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "unexpected execution: %v", err)
					return nil
				})
			})
			require.NoError(t, err)

			if name == "missing_prerequisite" {
				sale := position
				sale.ContractID = intent.ContractID
				seedPointEntitlement(t, f.pool, executions, sale, destination, clk.Now())
			}

			// A correction before dispatch uses the same installment AND
			// request identity. Any leaked binding, journal or execution
			// would reject a changed destination or entitlement here.
			accepted, err := w.RequestSettlement(ctx, intent)
			require.NoError(t, err)
			require.Equal(t, fakePayoutAcceptance(intent.Journal.CommandID).PayoutID, accepted.PayoutID)
			require.Len(t, peer.requests, before+1)
			require.Equal(t, intent.Journal.CommandID, peer.requests[before].RequestID)
			require.Equal(t, destination, peer.requests[before].Destination)
			_, err = w.RequestSettlement(ctx, intent)
			require.NoError(t, err)
			require.Len(t, peer.requests, before+1)
		})
	}

	t.Run("ambiguous_dispatch_keeps_binding", func(t *testing.T) {
		intent := SettlementPayoutIntent{
			Journal:    SettlementJournalKey{CommandID: uuid.New(), ReceiptID: uuid.New()},
			MerchantID: position.Command.MerchantID, ContractID: position.ContractID,
			EntitlementID: mustPointEntitlement(t, position.Command.EntitlementID),
			InstallmentID: model.MerchantSettlementInstallmentID(uuid.New()),
			Destination:   destination, Currency: model.Currency("IRR"), AmountMinor: 125,
		}
		timedOut := &pointTestPeer{
			failFirst: true,
			lookupResult: extmerchantsettlement.PositionLookupResult{
				Outcome:  extmerchantsettlement.PositionLookupActive,
				Position: extmerchantsettlement.SettlementPosition{ID: position.Command.PositionID, Version: 2},
			},
		}
		worker, err := NewSettlementLifecycle(
			f.pool,
			receipts,
			executions,
			clk,
			timedOut,
			"confirmed-payout-provider",
		)
		require.NoError(t, err)
		_, err = worker.RequestSettlement(ctx, intent)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Len(t, timedOut.requests, 1)
		changed := intent
		changed.Journal = SettlementJournalKey{CommandID: uuid.New(), ReceiptID: uuid.New()}
		changed.AmountMinor++
		_, err = worker.RequestSettlement(ctx, changed)
		require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict), "%v", err)
		accepted, err := worker.RequestSettlement(ctx, intent)
		require.NoError(t, err)
		require.Equal(t, fakePayoutAcceptance(intent.Journal.CommandID), accepted)
		require.Len(t, timedOut.requests, 2)
		require.Equal(t, timedOut.requests[0], timedOut.requests[1])
	})

	t.Run("concurrent_dispatch", func(t *testing.T) {
		intent := SettlementPayoutIntent{
			Journal:    SettlementJournalKey{CommandID: uuid.New(), ReceiptID: uuid.New()},
			MerchantID: position.Command.MerchantID, ContractID: position.ContractID,
			EntitlementID: mustPointEntitlement(t, position.Command.EntitlementID),
			InstallmentID: model.MerchantSettlementInstallmentID(uuid.New()),
			Destination:   destination, Currency: model.Currency("IRR"), AmountMinor: 125,
		}
		blocking := &bindingBlockingPeer{
			BusinessSettlementClient: peer,
			started:                  make(chan struct{}),
			release:                  make(chan struct{}),
		}
		newConcurrentWorker := func() *SettlementLifecycle {
			w, err := NewSettlementLifecycle(
				f.pool,
				receipts,
				executions,
				clk,
				blocking,
				"confirmed-payout-provider",
			)
			require.NoError(t, err)
			return w
		}
		workerA, workerB := newConcurrentWorker(), newConcurrentWorker()
		finished := make(chan error, 1)
		go func() {
			_, err := workerA.RequestSettlement(ctx, intent)
			finished <- err
		}()
		defer close(blocking.release)
		select {
		case <-blocking.started:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}

		// The first worker is waiting on the external RPC, after commit.
		// A second worker may neither dispatch the same command nor bind
		// a different command/payload for the same installment.
		_, err := workerB.RequestSettlement(ctx, intent)
		require.ErrorIs(t, err, commandreceipt.ErrExecutionInProgress)
		different := intent
		different.Journal = SettlementJournalKey{CommandID: uuid.New(), ReceiptID: uuid.New()}
		different.AmountMinor++
		_, err = workerB.RequestSettlement(ctx, different)
		require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict), "%v", err)
		require.EqualValues(t, 1, blocking.calls.Load())
		err = f.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				row, err := executions.Lock(ctx, tx, intent.Journal.CommandID)
				require.NoError(t, err)
				require.Equal(t, repo.FinancialCommandDispatching, row.Status)
				_, err = executions.Lock(ctx, tx, different.Journal.CommandID)
				require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
				return nil
			})
		})
		require.NoError(t, err)
		// Give the first worker a definite acceptance and wait for persistence.
		blocking.release <- struct{}{}
		select {
		case err := <-finished:
			require.NoError(t, err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}

		_, err = workerB.RequestSettlement(ctx, intent)
		require.NoError(t, err)
		require.EqualValues(t, 1, blocking.calls.Load())
	})

}

type bindingBlockingPeer struct {
	extmerchantsettlement.BusinessSettlementClient
	started chan struct{}
	release chan struct{}
	calls   atomic.Int32
}

func (p *bindingBlockingPeer) RequestSettlement(ctx context.Context, cmd extmerchantsettlement.SettlementCommand) (extmerchantsettlement.SettlementAcceptance, error) {
	if p.calls.Add(1) == 1 {
		close(p.started)
	}

	select {
	case <-p.release:
		return p.BusinessSettlementClient.RequestSettlement(ctx, cmd)

	case <-ctx.Done():
		return extmerchantsettlement.SettlementAcceptance{}, ctx.Err()
	}
}

func TestPositionLookupRequiresExactEntitlementPostgreSQL(t *testing.T) {
	f := newPGSettlementFixture(t, settlementTwoMonths)
	verifyPositionLookup(t, f.pool, commandreceiptrp.New(), financialcommandexecutionrp.New())
}

func TestSharedPositionResolutionPostgreSQL(t *testing.T) {
	f := newPGSettlementFixture(t, settlementTwoMonths)
	verifySharedPositionResolution(t, f.pool, commandreceiptrp.New(), financialcommandexecutionrp.New())
}

func TestSharedPayoutUsesCurrentPositionAndExactReplayPostgreSQL(t *testing.T) {
	f := newPGSettlementFixture(t, settlementTwoMonths)
	verifySharedPayout(t, f.pool, commandreceiptrp.New(), financialcommandexecutionrp.New())
}
