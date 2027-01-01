package contractuc

import (
	"context"
	"testing"
	"time"

	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	checkoutv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v1"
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
		Status: model.CanceledContractStatus, FinancingInitialPayment: false,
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

	decisions := expectPointReplayActivationDecision(t, ctx, tx, claim.DecisionID)
	uc := &UseCase{pool: pool, contract: contracts, decision: decisions, checkoutPolicies: mustTestCheckoutRegistry(t)}
	out, err := uc.SubmitPointCheckoutConfirmation(ctx, claim)
	require.NoError(t, err)
	require.Equal(t, model.CanceledContractStatus, out.Contract.Status)
	require.Equal(t, CreateContractResultAlreadyExists, out.Result)
	require.True(t, out.PaymentAttempt.ID.IsZero())
	require.False(t, out.PaymentRequired, "canceled contract must not request payment")
	require.Empty(t, out.Payment.PaymentLink)
}

func TestOriginalPointConfirmationCannotReplayReplacementAttempt(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := mock.NewPool(t)
	conn := mock.NewConn(t)
	tx := mock.NewTx(t)
	contracts := mock.NewContract(t)
	contractQ := mock.NewContractTxQueryer(t)
	attempts := mock.NewPaymentAttempt(t)
	attemptQ := mock.NewPaymentAttemptTxQueryer(t)
	now := claimTime()
	sessionID := model.CheckoutSessionID{2}
	claim := model.PointCheckoutFinancialConfirmation{
		Source:     model.PointCheckoutSource{SessionID: sessionID, CustomerID: model.CustomerID{4}, MerchantProfileID: model.MerchantProfileID{5}},
		ContractID: model.ContractID{1}, DecisionID: model.DecisionID{3}, ActivationRevision: 1, ClaimedAt: now,
		Destination: model.SettlementDestinationReference{ID: model.ExternalSettlementDestinationID{6}, Version: 2, ObservedAt: now},
	}
	contractRow := model.Contract{
		ID: claim.ContractID, DecisionID: claim.DecisionID, CustomerID: claim.Source.CustomerID,
		MerchantProfileID: claim.Source.MerchantProfileID, PointCheckoutSessionID: &sessionID,
		Status: model.PaymentPendingContractStatus, FinancingInitialPayment: false,
	}
	original := model.PaymentAttempt{ID: model.PaymentAttemptID{7}, ContractID: contractRow.ID, InstallmentID: model.InstallmentID{8}, State: model.FailedPaymentAttemptState, FinancialOutcomeResolved: true, Purpose: model.CheckoutFirstInstallmentFinancialCorePaymentPurpose, IdempotencyKey: checkoutPaymentIdempotencyKey(contractRow.ID)}
	newer := original
	newer.ID[0]++
	newer.State = model.CreatedPaymentAttemptState
	newer.IdempotencyKey += ":00000000-0000-0000-0000-000000000001"
	pool.EXPECT().Conn(ctx, testifymock.Anything).RunAndReturn(func(ctx context.Context, handler repo.ConnHandler) error { return handler(ctx, conn) }).Once()
	conn.EXPECT().Tx(ctx, testifymock.Anything).RunAndReturn(func(ctx context.Context, handler repo.TxHandler) error { return handler(ctx, tx) }).Once()
	contracts.EXPECT().Tx(tx).Return(contractQ).Once()
	contractQ.EXPECT().GetByID(ctx, claim.ContractID).Return(contractRow, nil).Once()
	attempts.EXPECT().Tx(tx).Return(attemptQ).Once()
	attemptQ.EXPECT().GetByContractIDAndPurposeWithItems(ctx, contractRow.ID, original.Purpose).Return(newer, nil).Once()
	attemptQ.EXPECT().GetByInstallmentIDAndIdempotencyKeyWithItems(ctx, original.InstallmentID, original.IdempotencyKey).Return(original, nil).Once()
	decisions := expectPointReplayActivationDecision(t, ctx, tx, claim.DecisionID)
	uc := &UseCase{pool: pool, contract: contracts, paymentAttempt: attempts, decision: decisions, checkoutPolicies: mustTestCheckoutRegistry(t)}
	_, err := uc.SubmitPointCheckoutConfirmation(ctx, claim)
	require.Error(t, err, "original terminal command cannot submit a replacement attempt")
}

func expectPointReplayActivationDecision(t *testing.T, ctx context.Context, tx repo.Tx, id model.DecisionID) *mock.Decision {
	t.Helper()
	decisions := mock.NewDecision(t)
	q := mock.NewDecisionTxQueryer(t)
	ref := checkoutv1.New().Ref()
	decisions.EXPECT().Tx(tx).Return(q).Once()
	q.EXPECT().GetByID(ctx, id).Return(model.Decision{ID: id, PolicyID: ref.ID, PolicyVersion: ref.Version}, nil).Once()
	return decisions
}
