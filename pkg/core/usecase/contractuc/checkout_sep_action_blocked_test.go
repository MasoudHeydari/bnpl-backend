package contractuc

import (
	"context"
	"errors"
	"testing"

	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestCheckoutSepActionReadProjectionPreservesEvidenceWithoutTransaction(t *testing.T) {
	t.Parallel()

	readErr := errors.New("observation unavailable")
	for _, tc := range []struct {
		name        string
		positive    bool
		positiveErr error
		rows        []repo.FinancialCommandExecution
		journalErr  error
		blocked     bool
	}{
		{name: "no_evidence"},
		{name: "historical_positive", positive: true, blocked: true},
		{name: "positive_read_failed", positiveErr: readErr, blocked: true},
		{name: "in_flight", rows: []repo.FinancialCommandExecution{{Status: repo.FinancialCommandDispatching}}, blocked: true},
		{name: "accepted", rows: []repo.FinancialCommandExecution{{Status: repo.FinancialCommandSucceeded}}, blocked: true},
		{name: "journal_read_failed", journalErr: readErr, blocked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			attemptID := model.PaymentAttemptID{1}
			pool := mock.NewPool(t)
			conn := mock.NewConn(t)
			attempts := mock.NewPaymentAttempt(t)
			attemptQ := mock.NewPaymentAttemptConnQueryer(t)
			journal := mock.NewFinancialCommandExecutions(t)

			pool.EXPECT().Conn(ctx, testifymock.Anything).RunAndReturn(
				func(ctx context.Context, handler repo.ConnHandler) error { return handler(ctx, conn) },
			).Once()
			attempts.EXPECT().Conn(conn).Return(attemptQ).Once()
			attemptQ.EXPECT().HasCheckoutPositiveEvidence(ctx, attemptID).Return(tc.positive, tc.positiveErr).Once()
			if !tc.positive && tc.positiveErr == nil {
				journal.EXPECT().ReadCheckoutSepAdmissionExecutions(ctx, conn, attemptID).Return(tc.rows, tc.journalErr).Once()
			}
			uc := &UseCase{pool: pool, paymentAttempt: attempts, financialExecutions: journal}
			blocked, err := uc.CheckoutSepActionBlocked(ctx, nil, attemptID)
			require.Equal(t, tc.blocked, blocked)
			if tc.positiveErr != nil || tc.journalErr != nil {
				require.ErrorIs(t, err, readErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}
