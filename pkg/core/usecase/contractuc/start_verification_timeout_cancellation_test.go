package contractuc

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestVerificationTimeoutCancellationPreservesPreflightEvidenceErrors(t *testing.T) {
	t.Parallel()

	dbFailure := errors.New("journal database unavailable")
	for _, tc := range []struct {
		name    string
		lockErr error
		edit    func(*repo.FinancialCommandExecution)
		want    error
	}{
		{name: "infrastructure failure", lockErr: dbFailure, want: dbFailure},
		{name: "context cancellation", lockErr: context.Canceled, want: context.Canceled},
		{name: "context deadline", lockErr: context.DeadlineExceeded, want: context.DeadlineExceeded},
		{name: "financial evidence conflict", edit: func(row *repo.FinancialCommandExecution) {
			row.ConflictEvidence = json.RawMessage(`{"reason":"conflicting evidence"}`)
		}, want: commandreceipt.ErrFinancialEvidenceConflict},
		{name: "invalid command JSON", edit: func(row *repo.FinancialCommandExecution) {
			row.ImmutableInput = json.RawMessage(`{`)
		}, want: ErrCancellationPreflightIntegrity},
		{name: "inconsistent recognition economics", want: ErrCancellationPreflightIntegrity},
		{name: "command operation mismatch", edit: func(row *repo.FinancialCommandExecution) {
			row.Operation = "other_operation"
		}},
		{name: "pending financial outcome", edit: func(row *repo.FinancialCommandExecution) {
			row.Status = repo.FinancialCommandDispatching
		}, want: commandreceipt.ErrFinancialResultPending},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			now := time.Date(2026, 12, 30, 8, 0, 0, 0, time.UTC)
			deadline := now.Add(-time.Minute)
			contractID := model.ContractID{1}
			customerID := model.CustomerID{2}
			sessionID := model.CheckoutSessionID{3}
			entitlementID := model.ExternalMerchantEntitlementID{4}
			contract := model.Contract{
				ID: contractID, CustomerID: customerID, Status: model.ActiveContractStatus,
				PurchaseChannel: model.POSPurchaseChannel, FinancialMerchantEntitlementID: &entitlementID,
			}
			session := model.CheckoutSession{
				ID: sessionID, CustomerID: &customerID, ContractID: &contractID,
				Status: model.CancellationPendingCheckoutSessionStatus, PurchaseChannel: model.POSPurchaseChannel,
				VerificationDeadlineAt: &deadline, CancellationPendingAt: &deadline,
			}
			execution := repo.FinancialCommandExecution{
				CommandID: merchantEntitlementCommandID(contractID), Operation: merchantEntitlementOperation,
				Status: repo.FinancialCommandSucceeded, ImmutableInput: json.RawMessage(`{}`),
				Result: json.RawMessage(`{}`),
			}
			if tc.edit != nil {
				tc.edit(&execution)
			}

			pool := mock.NewPool(t)
			conn := mock.NewConn(t)
			tx := mock.NewTx(t)
			checkout := mock.NewCheckoutSession(t)
			checkoutConn := mock.NewCheckoutSessionConnQueryer(t)
			checkoutTx := mock.NewCheckoutSessionTxQueryer(t)
			customers := mock.NewCustomerProfile(t)
			customerQ := mock.NewCustomerProfileTxQueryer(t)
			contracts := mock.NewContract(t)
			contractQ := mock.NewContractTxQueryer(t)
			attempts := mock.NewPaymentAttempt(t)
			attemptQ := mock.NewPaymentAttemptTxQueryer(t)
			installments := mock.NewInstallment(t)
			installmentQ := mock.NewInstallmentTxQueryer(t)
			journal := mock.NewFinancialCommandExecutions(t)

			pool.EXPECT().Conn(ctx, testifymock.Anything).RunAndReturn(
				func(ctx context.Context, handler repo.ConnHandler) error { return handler(ctx, conn) },
			).Once()
			conn.EXPECT().Tx(ctx, testifymock.Anything).RunAndReturn(
				func(ctx context.Context, handler repo.TxHandler) error { return handler(ctx, tx) },
			).Once()
			checkout.EXPECT().Conn(conn).Return(checkoutConn).Once()
			checkoutConn.EXPECT().GetByID(ctx, sessionID).Return(session, nil).Once()
			customers.EXPECT().Tx(tx).Return(customerQ).Once()
			customerQ.EXPECT().LockByID(ctx, customerID).Return(model.CustomerProfile{ID: customerID}, nil).Once()
			contracts.EXPECT().Tx(tx).Return(contractQ).Once()
			contractQ.EXPECT().LockByID(ctx, contractID).Return(contract, nil).Once()
			checkout.EXPECT().Tx(tx).Return(checkoutTx).Once()
			checkoutTx.EXPECT().LockByID(ctx, sessionID).Return(session, nil).Once()
			attempts.EXPECT().Tx(tx).Return(attemptQ).Once()
			attemptQ.EXPECT().HasBlockingAttemptForContract(ctx, contractID).Return(false, nil).Once()
			installments.EXPECT().Tx(tx).Return(installmentQ).Once()
			installmentQ.EXPECT().HasUnreleasedRepaymentClaims(ctx, contractID).Return(false, nil).Once()
			installmentQ.EXPECT().LockByContractID(ctx, contractID).Return(nil, nil).Once()
			journal.EXPECT().Lock(ctx, tx, execution.CommandID).Return(execution, tc.lockErr).Once()

			uc := &UseCase{
				pool: pool, checkoutSession: checkout, customerProfile: customers,
				contract: contracts, paymentAttempt: attempts, installment: installments,
				financialExecutions: journal, clock: adapterclock.NewFixed(now, time.UTC),
			}
			started, err := uc.StartVerificationTimeoutCancellation(ctx, sessionID)
			require.False(t, started)
			require.Error(t, err)
			if tc.want != nil {
				require.ErrorIs(t, err, tc.want)
			}
		})
	}
}
