package contractuc

import (
	"context"
	"crypto/rand"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestCheckoutPaymentLinkReturnUsesOnlyTheBoundHostedSession(t *testing.T) {
	t.Parallel()

	token, err := model.GenerateCheckoutSessionToken(rand.Reader)
	require.NoError(t, err)
	fallback := "https://bnpl.example/payments/return"
	target := "https://bnpl.example/checkout/" + token.String()
	session := model.CheckoutSession{PublicToken: token, ReturnURL: target}
	contract := model.Contract{PurchaseChannel: model.PaymentLinkPurchaseChannel}

	got, err := checkoutAttemptReturnURL(fallback, contract, session, model.PaymentAttempt{})
	require.NoError(t, err)
	require.Equal(t, target, got)

	unrelated := session
	unrelated.ReturnURL = fallback
	_, err = checkoutAttemptReturnURL(fallback, contract, unrelated, model.PaymentAttempt{})
	require.Error(t, err)

	existing := model.PaymentAttempt{
		ID:               model.PaymentAttemptID(uuid.New()),
		SuccessReturnURL: &fallback,
	}
	got, err = checkoutAttemptReturnURL(fallback, contract, model.CheckoutSession{}, existing)
	require.NoError(t, err)
	require.Equal(t, fallback, got)

	contract.PurchaseChannel = model.OnlinePurchaseChannel
	got, err = checkoutAttemptReturnURL(fallback, contract, session, model.PaymentAttempt{})
	require.NoError(t, err)
	require.Equal(t, fallback, got)
}

func TestPaymentLinkContractReplayDoesNotTakeHistoricalCheckoutLock(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	tx := mock.NewTx(t)
	contract := mock.NewContract(t)
	rows := mock.NewContractTxQueryer(t)
	contract.EXPECT().Tx(tx).Return(rows).Once()

	decisionID := model.DecisionID(uuid.New())
	contractID := model.ContractID(uuid.New())
	rows.EXPECT().GetByDecisionID(ctx, decisionID).Return(model.Contract{ID: contractID}, nil).Once()

	checkout := mock.NewCheckoutSession(t)
	uc := &UseCase{contract: contract, checkoutSession: checkout}
	input := CreateContractInput{
		DecisionID:        decisionID,
		CheckoutSessionID: model.CheckoutSessionID(uuid.New()),
	}
	require.NoError(t, uc.lockPaymentLinkCommitment(ctx, tx, &input))
	require.True(t, input.linkSession.ID.IsZero())
}
