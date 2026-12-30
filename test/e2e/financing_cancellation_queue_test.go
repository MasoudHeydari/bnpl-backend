//go:build e2e

package e2e_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/stretchr/testify/require"
)

// The oldest row cannot start its Saga and its follow-up Touch also fails.
// Neither failure authorizes financial compensation. A persistent claim must
// let the next healthy checkout progress without waiting for the damaged row.
func TestE2E_CancellationQueueProgressAfterTouchFailure(t *testing.T) {
	resetDatabase(t)
	t.Setenv("CHECKOUT_SESSION_EXPIRY_BATCH_SIZE", "1")

	firstCustomer := newExternalCustomer(t)
	firstWorker := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: firstCustomer})
	first := seedMerchantFundingCheckout(t, firstWorker, firstCustomer)
	_, err := firstWorker.CheckoutSession.Confirm(firstWorker.ctx, confirmInputForSeed(first))
	require.NoError(t, err)
	firstSession := firstWorker.querySession(first.Session.ID)
	require.NotNil(t, firstSession.VerificationDeadlineAt)
	firstWorker.advanceClock(firstSession.VerificationDeadlineAt.Sub(firstWorker.clock.Now()) + time.Second)
	_, err = firstWorker.CheckoutSession.ExpirePendingMerchantVerifications(firstWorker.ctx)
	require.NoError(t, err)
	firstSession = firstWorker.querySession(first.Session.ID)
	require.Equal(t, model.CancellationPendingCheckoutSessionStatus, firstSession.Status)
	firstContract := firstWorker.queryContractBySession(firstSession)

	secondCustomer := newExternalCustomer(t)
	secondWorker := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: secondCustomer})
	second := seedMerchantFundingCheckout(t, secondWorker, secondCustomer, 100002)
	_, err = secondWorker.CheckoutSession.Confirm(secondWorker.ctx, confirmInputForSeed(second))
	require.NoError(t, err)
	secondSession := secondWorker.querySession(second.Session.ID)
	require.NotNil(t, secondSession.VerificationDeadlineAt)
	due := secondSession.VerificationDeadlineAt.Add(time.Second)
	firstPending := firstSession.CancellationPendingAt.Add(time.Second)
	if due.Before(firstPending) {
		due = firstPending
	}

	secondWorker.advanceClock(due.Sub(secondWorker.clock.Now()))
	_, err = secondWorker.CheckoutSession.ExpirePendingMerchantVerifications(secondWorker.ctx)
	require.NoError(t, err)
	secondSession = secondWorker.querySession(second.Session.ID)
	require.Equal(t, model.CancellationPendingCheckoutSessionStatus, secondSession.Status)
	secondContract := secondWorker.queryContractBySession(secondSession)

	// Fault injection is confined to these two writes on the actual disposable
	// PostgreSQL database. The valid checkouts and recognition are produced by
	// Confirm and Expire, not hand-written financial rows.
	_, err = testDB.Exec(t.Context(), fmt.Sprintf(`
CREATE FUNCTION bnpl.test_cancellation_queue_start_fault() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.id = '%s'::uuid AND NEW.status = 'canceling' THEN
    RAISE EXCEPTION 'TEST_CANCEL_START_FAULT' USING ERRCODE = '40001';
  END IF;
  RETURN NEW;
END; $$;
CREATE TRIGGER test_cancellation_queue_start_fault BEFORE UPDATE OF status ON bnpl.contracts
FOR EACH ROW EXECUTE FUNCTION bnpl.test_cancellation_queue_start_fault();
CREATE FUNCTION bnpl.test_cancellation_queue_touch_fault() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.id = '%s'::uuid AND NEW.status = 'cancellation_pending' THEN
    RAISE EXCEPTION 'TEST_CANCEL_TOUCH_FAULT' USING ERRCODE = '40001';
  END IF;
  RETURN NEW;
END; $$;
CREATE TRIGGER test_cancellation_queue_touch_fault BEFORE UPDATE OF updated_at ON bnpl.checkout_sessions
FOR EACH ROW EXECUTE FUNCTION bnpl.test_cancellation_queue_touch_fault();
`, firstContract.ID.String(), firstSession.ID.String()))
	require.NoError(t, err)
	t.Cleanup(func() {
		_, cleanupErr := testDB.Exec(context.Background(), `
DROP TRIGGER IF EXISTS test_cancellation_queue_start_fault ON bnpl.contracts;
DROP TRIGGER IF EXISTS test_cancellation_queue_touch_fault ON bnpl.checkout_sessions;
DROP FUNCTION IF EXISTS bnpl.test_cancellation_queue_start_fault();
DROP FUNCTION IF EXISTS bnpl.test_cancellation_queue_touch_fault();`)
		require.NoError(t, cleanupErr)
	})

	firstErr := secondWorker.CheckoutSession.ProcessPendingFinancingCancellations(secondWorker.ctx)
	require.Error(t, firstErr)
	require.Contains(t, firstErr.Error(), "TEST_CANCEL_START_FAULT")
	require.Equal(t, model.ActiveContractStatus, secondWorker.queryContractBySession(firstSession).Status)

	// A fresh invocation simulates a restarted scheduler without any
	// in-memory queue cursor. The second row must not starve.
	secondErr := secondWorker.CheckoutSession.ProcessPendingFinancingCancellations(secondWorker.ctx)
	require.NoError(t, secondErr, "healthy checkout must not be starved by the first row")
	require.Equal(t, model.CancelingContractStatus, secondWorker.queryContractBySession(secondSession).Status)
	require.Equal(t, model.ActiveContractStatus, secondWorker.queryContractBySession(firstSession).Status)
	var exposure uint64
	for _, contract := range []model.Contract{firstContract, secondContract} {
		require.NoError(t, testDB.QueryRow(t.Context(), "SELECT exposure_amount_minor FROM bnpl.credit_accounts WHERE id=$1", contract.CreditAccountID).Scan(&exposure))
		require.Equal(t, contract.RemainingPrincipalAmountMinor, exposure)
	}
}
