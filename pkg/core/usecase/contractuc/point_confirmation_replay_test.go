package contractuc

import (
	"context"
	"testing"
	"time"

	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func claimTime() time.Time { return time.Unix(1, 0).UTC() }

func TestSubmitPointCheckoutConfirmationDoesNotReopenCanceledContract(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	pool := mock.NewPool(t)
	conn := mock.NewConn(t)
	tx := mock.NewTx(t)
	contracts := mock.NewContract(t)
	contractQ := mock.NewContractTxQueryer(t)
	sessionID := model.CheckoutSessionID{2}
	contractID := model.ContractID{1}
	now := claimTime()
	claim := model.PointCheckoutFinancialConfirmation{
		Source: model.PointCheckoutSource{
			SessionID: sessionID, CustomerID: model.CustomerID{4}, MerchantProfileID: model.MerchantProfileID{5},
		},
		ContractID: contractID, DecisionID: model.DecisionID{3}, ActivationRevision: 1, ClaimedAt: now,
		Destination: model.SettlementDestinationReference{
			ID: model.ExternalSettlementDestinationID{6}, Version: 2, ObservedAt: now,
		},
	}
	canceled := model.Contract{
		ID: contractID, DecisionID: claim.DecisionID, CustomerID: claim.Source.CustomerID,
		MerchantProfileID: claim.Source.MerchantProfileID, PointCheckoutSessionID: &sessionID,
		Status: model.CanceledContractStatus, FinancingInitialPayment: true,
	}

	pool.EXPECT().Conn(ctx, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.ConnHandler) error {
			return handler(ctx, conn)
		},
	).Once()
	conn.EXPECT().Tx(ctx, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.TxHandler) error {
			return handler(ctx, tx)
		},
	).Once()
	contracts.EXPECT().Tx(tx).Return(contractQ).Once()
	contractQ.EXPECT().GetByID(ctx, contractID).Return(canceled, nil).Once()

	uc := &UseCase{pool: pool, contract: contracts}
	out, err := uc.SubmitPointCheckoutConfirmation(ctx, claim)
	require.NoError(t, err)
	require.Equal(t, model.CanceledContractStatus, out.Contract.Status)
	require.Equal(t, CreateContractResultAlreadyExists, out.Result)
	require.True(t, out.PaymentAttempt.ID.IsZero())
}
