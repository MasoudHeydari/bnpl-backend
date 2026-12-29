//go:build e2e

package e2e_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/event/checkoutlifecycle"
	"github.com/parstis/bnpl-backend/pkg/core/external/contractcancellation"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/stretchr/testify/require"
)

type verificationCancellationFixture struct {
	entitlement string
	principal   uint64
	command     *contractcancellation.FinancingCancellationCommand
	receipt     contractcancellation.FinancingCancellationReceipt
	calls       int
	mismatch    bool
}

func (f *verificationCancellationFixture) ApplyFinancingCancellation(_ context.Context, cmd contractcancellation.FinancingCancellationCommand) (contractcancellation.FinancingCancellationReceipt, error) {
	f.calls++
	if cmd.MerchantEntitlementID != f.entitlement || cmd.Expected.PrincipalMinor != f.principal || cmd.Expected.UpfrontRefundMinor != 0 || cmd.Expected.Currency != model.IRRCurrency {
		return contractcancellation.FinancingCancellationReceipt{}, contractcancellation.Ambiguous(fmt.Errorf("fixture command was not bound to original recognized debt"))
	}
	if f.command != nil {
		return f.GetFinancingCancellationStatus(context.Background(), cmd)
	}
	f.command = &cmd
	f.receipt = contractcancellation.FinancingCancellationReceipt{
		CancellationID: uuid.NewString(), MerchantEntitlementID: f.entitlement, CommittedAt: time.Now().UTC(),
		DebtAdjustment: contractcancellation.CancellationDebtAdjustment{AdjustmentID: uuid.NewString(), Currency: model.IRRCurrency, PrincipalMinor: f.principal},
	}
	if f.mismatch {
		f.receipt.DebtAdjustment.PrincipalMinor--
		return f.receipt, nil
	}
	return contractcancellation.FinancingCancellationReceipt{}, context.DeadlineExceeded
}
func (f *verificationCancellationFixture) GetFinancingCancellationStatus(_ context.Context, cmd contractcancellation.FinancingCancellationCommand) (contractcancellation.FinancingCancellationReceipt, error) {
	if f.command == nil {
		return contractcancellation.FinancingCancellationReceipt{}, contractcancellation.ErrReceiptNotFound
	}
	if *f.command != cmd {
		return contractcancellation.FinancingCancellationReceipt{}, contractcancellation.Ambiguous(fmt.Errorf("fixture source changed"))
	}
	return f.receipt, nil
}

func TestE2E_VerificationTimeoutFinancingCancellationReceipt(t *testing.T) {
	for _, mismatch := range []bool{false, true} {
		t.Run(fmt.Sprintf("mismatch=%t", mismatch), func(t *testing.T) {
			resetDatabase(t)
			external := newExternalCustomer(t)
			fc := &verificationCancellationFixture{mismatch: mismatch}
			h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: external, cancellationClient: fc})
			seed := seedMerchantFundingCheckout(t, h, external)
			_, err := h.CheckoutSession.Confirm(h.ctx, confirmInputForSeed(seed))
			require.NoError(t, err)
			session := h.querySession(seed.Session.ID)
			require.Equal(t, model.VerifyPendingCheckoutSessionStatus, session.Status)
			require.NotNil(t, session.VerificationDeadlineAt)
			contract := h.queryContractBySession(session)
			require.NotNil(t, contract.FinancialMerchantEntitlementID)
			fc.entitlement = contract.FinancialMerchantEntitlementID.String()
			fc.principal = contract.RemainingPrincipalAmountMinor
			require.Positive(t, fc.principal)
			h.advanceClock(session.VerificationDeadlineAt.Sub(h.clock.Now()) + time.Second)
			_, err = h.CheckoutSession.ExpirePendingMerchantVerifications(h.ctx)
			require.NoError(t, err)
			require.NoError(t, h.CheckoutSession.ProcessPendingFinancingCancellations(h.ctx))
			pending := h.querySession(session.ID)
			require.Equal(t, model.CancellationPendingCheckoutSessionStatus, pending.Status)
			require.Equal(t, model.CancelingContractStatus, h.queryContractBySession(pending).Status)
			var exposure uint64
			require.NoError(t, testDB.QueryRow(h.ctx, "SELECT exposure_amount_minor FROM bnpl.credit_accounts WHERE id=$1", contract.CreditAccountID).Scan(&exposure))
			require.Equal(t, fc.principal, exposure)
			require.NoError(t, h.SagaExecutor.ProcessDue(h.ctx))
			require.Equal(t, 1, fc.calls)
			require.NoError(t, h.CheckoutSession.ProcessPendingFinancingCancellations(h.ctx))
			require.Equal(t, model.CancellationPendingCheckoutSessionStatus, h.querySession(session.ID).Status)
			require.NoError(t, testDB.QueryRow(h.ctx, "SELECT exposure_amount_minor FROM bnpl.credit_accounts WHERE id=$1", contract.CreditAccountID).Scan(&exposure))
			require.Equal(t, fc.principal, exposure)
			h.advanceClock(10 * time.Minute)
			restarted := h.newWorkerExecutor("verification-cancellation-restarted")
			require.NoError(t, restarted.ProcessDue(h.ctx))
			require.NoError(t, restarted.ProcessDue(h.ctx))
			require.NoError(t, h.CheckoutSession.ProcessPendingFinancingCancellations(h.ctx))
			final := h.querySession(session.ID)
			require.Equal(t, 1, fc.calls)
			if mismatch {
				require.Equal(t, model.CancellationPendingCheckoutSessionStatus, final.Status)
				require.Equal(t, model.CancelingContractStatus, h.queryContractBySession(final).Status)
				require.Zero(t, h.countOutboxEvents(checkoutlifecycle.EventTypeCanceled, session.PublicToken.String()))
				return
			}
			require.Equal(t, model.CanceledCheckoutSessionStatus, final.Status)
			require.NotNil(t, final.VerificationDeadlineAt)
			require.NotNil(t, final.CancellationPendingAt)
			require.Equal(t, *session.VerificationDeadlineAt, *final.VerificationDeadlineAt)
			finished := h.queryContractBySession(final)
			require.Equal(t, model.CanceledContractStatus, finished.Status)
			require.Zero(t, finished.RemainingPrincipalAmountMinor)
			require.NoError(t, testDB.QueryRow(h.ctx, "SELECT exposure_amount_minor FROM bnpl.credit_accounts WHERE id=$1", contract.CreditAccountID).Scan(&exposure))
			require.Zero(t, exposure)
			var canceled int
			require.NoError(t, testDB.QueryRow(h.ctx, "SELECT count(*) FROM bnpl.installments WHERE contract_id=$1 AND status='canceled'", contract.ID).Scan(&canceled))
			require.Equal(t, contract.InstallmentCount, canceled)
			require.NoError(t, h.CheckoutSession.ProcessPendingFinancingCancellations(h.ctx))
			require.Equal(t, 1, h.countOutboxEvents(checkoutlifecycle.EventTypeCanceled, session.PublicToken.String()))
		})
	}
}
