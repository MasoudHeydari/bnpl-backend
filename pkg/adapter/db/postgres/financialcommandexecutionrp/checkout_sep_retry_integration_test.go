//go:build development && integration

package financialcommandexecutionrp_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financialcommandexecutionrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestCheckoutSepRetryDurableAdmissionPostgreSQL(t *testing.T) {
	ctx, pool := runtimePool(t)
	observer := secondRuntimePool(t, ctx)
	store := financialcommandexecutionrp.New()
	now := time.Now().UTC()
	predecessor := model.PaymentAttemptID(uuid.New())
	buyerCommandID := uuid.New()
	intent := commandreceipt.CheckoutSepRetryIntent{
		ClientCommandID: buyerCommandID,
		CustomerID:      model.CustomerID(uuid.New()), ContractID: model.ContractID(uuid.New()),
		InstallmentID: model.InstallmentID(uuid.New()), PredecessorID: predecessor,
		CollectionObligationID: uuid.NewString(), PreviousIntentID: uuid.NewString(), PreviousAttemptID: uuid.NewString(),
		AmountMinor: 10000, Currency: model.IRRCurrency,
		Consent: model.SepRetryConsent{
			OperationID: commandreceipt.CheckoutSepRetryAdmissionCommandID(predecessor, buyerCommandID),
			Mode:        model.SepRetryNeverDispatched, DisclosureVersion: "sep-never-dispatched-v1",
			EvidenceSHA256: strings.Repeat("a", 64), Confirmed: true,
		},
	}
	req := commandreceipt.ExecutionRequest{
		CommandID: intent.Consent.OperationID, Operation: commandreceipt.CheckoutSepRetryAdmissionOperation,
		Intent: intent, Policy: commandreceipt.ReplayExactIdempotent,
		Clock: adapterclock.NewSystem(time.UTC, time.UTC),
	}
	// This is synthetic FC receipt evidence for the persistence test, not a
	// claim that the actual FC candidate has been deployed or called.
	admission := model.SepRetryAdmission{
		ID: uuid.NewString(), PreviousPaymentAttemptID: intent.PreviousAttemptID,
		AcceptedAt: now, Mode: intent.Consent.Mode, Status: model.SepRetryRecordedUnconsumed,
	}
	guard := commandreceipt.CheckoutSepRetryPrerequisite(intent, admission.ID)
	require.Error(t, commandreceipt.RequireFinancialPrerequisites(ctx, pool, store, []commandreceipt.ExecutionPrerequisite{guard}))

	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	var sends atomic.Int32
	go func() {
		_, err := commandreceipt.RunExclusive(ctx, pool, store, req, func(context.Context) (model.SepRetryAdmission, error) {
			sends.Add(1)
			close(entered)
			<-release
			return admission, nil
		})
		done <- err
	}()
	released := false
	t.Cleanup(func() {
		if !released {
			close(release)
			<-done
		}
	})
	select {
	case <-entered:
	case err := <-done:
		close(release)
		released = true
		t.Fatalf("admission did not dispatch: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	shouldNotSend := func(context.Context) (model.SepRetryAdmission, error) {
		sends.Add(1)
		return model.SepRetryAdmission{}, nil
	}
	_, err := commandreceipt.RunExclusive(ctx, observer, store, req, shouldNotSend)
	require.ErrorIs(t, err, commandreceipt.ErrExecutionInProgress)
	require.Error(t, commandreceipt.RequireFinancialPrerequisites(ctx, observer, store, []commandreceipt.ExecutionPrerequisite{guard}))

	require.NoError(t, observer.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		rows, err := store.ReadCheckoutSepAdmissionExecutions(ctx, conn, predecessor)
		if err != nil {
			return err
		}
		require.Len(t, rows, 1)
		allowed, err := commandreceipt.CheckoutSepAdmissionAllowsAnotherExplicitCommand(rows[0])
		require.False(t, allowed)
		require.NoError(t, err)
		return nil
	}))

	close(release)
	released = true
	require.NoError(t, <-done)

	replayed, err := commandreceipt.RunExclusive(ctx, observer, store, req, shouldNotSend)
	require.NoError(t, err)
	require.Equal(t, admission.ID, replayed.ID)
	require.True(t, admission.AcceptedAt.Equal(replayed.AcceptedAt))
	require.Equal(t, admission.PreviousPaymentAttemptID, replayed.PreviousPaymentAttemptID)
	require.Equal(t, admission.Status, replayed.Status)
	require.NoError(t, commandreceipt.RequireFinancialPrerequisites(ctx, observer, store, []commandreceipt.ExecutionPrerequisite{guard}))

	changed := intent
	changed.AmountMinor++
	req.Intent = changed
	_, err = commandreceipt.RunExclusive(ctx, observer, store, req, shouldNotSend)
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict), "%v", err)
	changedGuard := commandreceipt.CheckoutSepRetryPrerequisite(changed, admission.ID)
	require.Error(t, commandreceipt.RequireFinancialPrerequisites(ctx, observer, store, []commandreceipt.ExecutionPrerequisite{changedGuard}))
	require.EqualValues(t, 1, sends.Load())
	stored := loadExecution(t, ctx, observer, store, intent.Consent.OperationID)
	require.Equal(t, repo.FinancialCommandSucceeded, stored.Status)
	require.EqualValues(t, 1, stored.Generation)

	require.NoError(t, observer.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		rows, err := store.ReadCheckoutSepAdmissionExecutions(ctx, conn, predecessor)
		if err != nil {
			return err
		}
		require.Len(t, rows, 1)
		require.Equal(t, stored.CommandID, rows[0].CommandID)
		require.Equal(t, stored.Status, rows[0].Status)
		require.Equal(t, stored.Result, rows[0].Result)
		allowed, err := commandreceipt.CheckoutSepAdmissionAllowsAnotherExplicitCommand(rows[0])
		require.False(t, allowed)
		return err
	}))
}
