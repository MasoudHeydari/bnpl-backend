package checkoutsessionuc

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/paymentview"
)

func TestGetExternalConfirmationStatus_NotStartedBeforeConfirm(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(1, 0)

	session := h.session(withoutDecision())
	h.sessionCQ.EXPECT().GetByPublicToken(h.ctx, h.publicToken).Return(session, nil).Once()

	got, err := h.uc.GetExternalConfirmationStatus(h.ctx, GetExternalConfirmationStatusInput{Token: h.publicToken})
	require.NoError(t, err)
	require.Equal(t, model.OpenCheckoutSessionStatus, got.Status)
	require.Equal(t, ConfirmationStatusNotStarted, got.ConfirmationStatus)
	require.Equal(t, ConfirmationNextActionStartConfirm, got.NextAction)
	require.Nil(t, got.RetryAfterSeconds)
}

func TestGetExternalConfirmationStatus_Completed(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(4, 0)

	session := h.session(withStatus(model.CompletedCheckoutSessionStatus), withContract(h.contractID))
	h.sessionCQ.EXPECT().GetByPublicToken(h.ctx, h.publicToken).Return(session, nil).Once()

	h.contractCQ.EXPECT().GetByID(h.ctx, h.contractID).Return(model.Contract{ID: h.contractID, DecisionID: h.decisionID, Status: model.ActiveContractStatus}, nil).Once()
	h.decisionCQ.EXPECT().GetByID(h.ctx, h.decisionID).Return(model.Decision{ID: h.decisionID, PolicyID: "checkout_contract_approval", PolicyVersion: "v1"}, nil).Once()
	h.attemptCQ.EXPECT().GetByContractIDAndPurposeWithItems(h.ctx, h.contractID, model.CheckoutFirstInstallmentFinancialCorePaymentPurpose).Return(model.PaymentAttempt{ID: h.attemptID, ContractID: h.contractID, Purpose: model.CheckoutFirstInstallmentFinancialCorePaymentPurpose, AmountMinor: 100, Currency: model.IRRCurrency, State: model.SucceededPaymentAttemptState, FinancialOutcomeResolved: true}, nil).Once()

	got, err := h.uc.GetExternalConfirmationStatus(h.ctx, GetExternalConfirmationStatusInput{Token: h.publicToken})
	require.NoError(t, err)
	require.NotNil(t, got.Payment)
	require.Equal(t, paymentview.Succeeded, got.Payment.Status)
	require.Equal(t, paymentview.CheckoutID(h.contractID), got.Payment.ID)
	require.Empty(t, got.Payment.RedirectURL)
	require.Equal(t, ConfirmationStatusCompleted, got.ConfirmationStatus)
	require.Equal(t, ConfirmationNextActionShowSuccess, got.NextAction)
}

func TestGetExternalConfirmationStatus_VerifyPendingCompletesHostedReturn(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(4, 0)

	session := h.verifyPendingSession(withContract(h.contractID))
	h.sessionCQ.EXPECT().GetByPublicToken(h.ctx, h.publicToken).Return(session, nil).Once()

	h.contractCQ.EXPECT().GetByID(h.ctx, h.contractID).Return(model.Contract{ID: h.contractID, DecisionID: h.decisionID, Status: model.ActiveContractStatus}, nil).Once()
	h.decisionCQ.EXPECT().GetByID(h.ctx, h.decisionID).Return(model.Decision{ID: h.decisionID, PolicyID: "checkout_contract_approval", PolicyVersion: "v1"}, nil).Once()
	h.attemptCQ.EXPECT().GetByContractIDAndPurposeWithItems(h.ctx, h.contractID, model.CheckoutFirstInstallmentFinancialCorePaymentPurpose).Return(model.PaymentAttempt{ID: h.attemptID, ContractID: h.contractID, Purpose: model.CheckoutFirstInstallmentFinancialCorePaymentPurpose, AmountMinor: 100, Currency: model.IRRCurrency, State: model.SucceededPaymentAttemptState, FinancialOutcomeResolved: true}, nil).Once()

	got, err := h.uc.GetExternalConfirmationStatus(h.ctx, GetExternalConfirmationStatusInput{Token: h.publicToken})
	require.NoError(t, err)
	require.NotNil(t, got.Payment)
	require.Equal(t, paymentview.Succeeded, got.Payment.Status)
	require.Equal(t, paymentview.CheckoutID(h.contractID), got.Payment.ID)
	require.Empty(t, got.Payment.RedirectURL)
	require.Equal(t, model.VerifyPendingCheckoutSessionStatus, got.Status)
	require.Equal(t, ConfirmationStatusAwaitingMerchant, got.ConfirmationStatus)
	require.Equal(t, ConfirmationNextActionCompleteHostedReturn, got.NextAction)
	require.NotEqual(t, ConfirmationNextActionShowSuccess, got.NextAction)
}

func TestGetExternalConfirmationStatus_ConfirmingIsProcessing(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	// Session lookup + optional saga lookup when ConfirmationAttemptID is set.
	h.expectPool(2, 0)

	session := h.session(withStatus(model.ConfirmingCheckoutSessionStatus))
	h.sessionCQ.EXPECT().GetByPublicToken(h.ctx, h.publicToken).Return(session, nil).Once()

	got, err := h.uc.GetExternalConfirmationStatus(h.ctx, GetExternalConfirmationStatusInput{Token: h.publicToken})
	require.NoError(t, err)
	require.Equal(t, ConfirmationStatusProcessing, got.ConfirmationStatus)
	require.Equal(t, ConfirmationNextActionWait, got.NextAction)
	require.NotNil(t, got.RetryAfterSeconds)
}

func TestGetExternalConfirmationStatus_RejectsMalformedToken(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	_, err := h.uc.GetExternalConfirmationStatus(h.ctx, GetExternalConfirmationStatusInput{Token: "bad"})
	requireCerr(t, err, cerr.CodeInvalidArgument, "error.checkout_session_id_invalid")
}

func TestGetExternalConfirmationStatus_InternalOriginNotFound(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(1, 0)

	h.sessionCQ.EXPECT().
		GetByPublicToken(h.ctx, h.publicToken).
		Return(h.session(withOrigin(model.InternalCheckoutSessionOrigin)), nil).Once()

	_, err := h.uc.GetExternalConfirmationStatus(h.ctx, GetExternalConfirmationStatusInput{Token: h.publicToken})
	requireCerr(t, err, cerr.CodeResourceNotFound, "error.checkout_session_not_found")
}

func TestGetExternalConfirmationStatus_ProjectsElapsedOpenAsExpired(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(1, 0)

	session := h.session(withoutDecision(), withExpiresAt(h.now.Add(-time.Second)))
	h.sessionCQ.EXPECT().GetByPublicToken(h.ctx, h.publicToken).Return(session, nil).Once()

	got, err := h.uc.GetExternalConfirmationStatus(h.ctx, GetExternalConfirmationStatusInput{Token: h.publicToken})
	require.NoError(t, err)
	require.Equal(t, model.ExpiredCheckoutSessionStatus, got.Status)
	require.Equal(t, ConfirmationStatusExpired, got.ConfirmationStatus)
}
