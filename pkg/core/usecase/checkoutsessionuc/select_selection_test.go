package checkoutsessionuc

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestSelectSelection_SameKindReplaysPreparedOfferWithoutOTP(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(2, 1)

	prepared := h.session()
	h.sessionTx.EXPECT().LockByPublicToken(h.ctx, h.publicToken).Return(prepared, nil).Once()
	h.expectPreparedExternalOfferReload(prepared)

	got, err := h.uc.SelectSelection(h.ctx, SelectSelectionInput{
		Token:                        h.publicToken,
		CreditKind:                   model.PayInInstallmentsCreditKind,
		ExpectedEvaluationGeneration: 1,
	})
	require.NoError(t, err)
	require.Equal(t, 1, got.EvaluationGeneration)
	require.Equal(t, model.PayInInstallmentsCreditKind, got.Session.SelectedCreditKind)
	require.Equal(t, ApprovedOfferOutcome, got.Offer.Outcome)
	require.Empty(t, h.notificationCalls)
	require.Len(t, h.identityCalls, 1)
	require.Empty(t, h.decisions.calls)
}

func TestSelectSelection_LinkedContractCannotSelect(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(0, 1)

	linked := h.session(withContract(h.contractID), func(s *model.CheckoutSession) {
		s.SelectedCreditKind = ""
		s.DecisionID = nil
	})
	h.sessionTx.EXPECT().LockByPublicToken(h.ctx, h.publicToken).Return(linked, nil).Once()

	_, err := h.uc.SelectSelection(h.ctx, SelectSelectionInput{
		Token:                        h.publicToken,
		CreditKind:                   model.PayInInstallmentsCreditKind,
		ExpectedEvaluationGeneration: 1,
	})
	requireCerr(t, err, cerr.CodeConflict, "error.checkout_session_cannot_continue_in_its_current_state")
	require.Empty(t, h.notificationCalls)
	require.Empty(t, h.identityCalls)
	require.Empty(t, h.decisions.calls)
}

func TestSelectSelection_InternalOriginIsNotFound(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(0, 1)

	h.sessionTx.EXPECT().
		LockByPublicToken(h.ctx, h.publicToken).
		Return(h.session(withOrigin(model.InternalCheckoutSessionOrigin), func(s *model.CheckoutSession) {
			s.SelectedCreditKind = ""
			s.DecisionID = nil
		}), nil).
		Once()

	_, err := h.uc.SelectSelection(h.ctx, SelectSelectionInput{
		Token:                        h.publicToken,
		CreditKind:                   model.PayInInstallmentsCreditKind,
		ExpectedEvaluationGeneration: 1,
	})
	requireCerr(t, err, cerr.CodeResourceNotFound, "error.checkout_session_not_found")
	require.Empty(t, h.identityCalls)
	require.Empty(t, h.decisions.calls)
}

func TestSelectSelection_ElapsedSessionIsExpiredBeforeOffer(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(0, 1)

	elapsed := h.session(withExpiresAt(h.now.Add(-time.Second)), func(s *model.CheckoutSession) {
		s.SelectedCreditKind = ""
		s.DecisionID = nil
	})
	h.sessionTx.EXPECT().LockByPublicToken(h.ctx, h.publicToken).Return(elapsed, nil).Once()

	_, err := h.uc.SelectSelection(h.ctx, SelectSelectionInput{
		Token:                        h.publicToken,
		CreditKind:                   model.PayInInstallmentsCreditKind,
		ExpectedEvaluationGeneration: 1,
	})
	requireCerr(t, err, cerr.CodeConflict, "error.checkout_session_expired")
	require.Empty(t, h.identityCalls)
	require.Empty(t, h.notificationCalls)
	require.Empty(t, h.decisions.calls)
}

func TestSelectSelection_StaleGenerationIsRejected(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(0, 1)

	current := h.session(withGeneration(2), withoutDecision(), func(s *model.CheckoutSession) {
		s.SelectedCreditKind = ""
	})
	h.sessionTx.EXPECT().LockByPublicToken(h.ctx, h.publicToken).Return(current, nil).Once()

	_, err := h.uc.SelectSelection(h.ctx, SelectSelectionInput{
		Token:                        h.publicToken,
		CreditKind:                   model.PayNextMonthCreditKind,
		ExpectedEvaluationGeneration: 1,
	})
	requireCerr(t, err, cerr.CodeConflict, "error.checkout_credit_kind_selection_stale")
	require.Empty(t, h.decisions.calls)
	require.Empty(t, h.notificationCalls)
}

func TestSelectSelection_ReplaceDifferentKindBumpsGenerationOnce(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(2, 1)

	open := h.session()
	replaced := h.session(withGeneration(2), withoutDecision(), func(s *model.CheckoutSession) {
		s.SelectedCreditKind = model.PayNextMonthCreditKind
	})
	// After replace, prepareExternalOffer sees no Decision and must create one.
	// Drive through bind + evaluate with an approved Decision for the new kind.
	bound := replaced
	linked := replaced
	decisionID := h.decisionID
	linked.DecisionID = &decisionID
	linked.SelectedCreditKind = model.PayNextMonthCreditKind

	h.sessionTx.EXPECT().LockByPublicToken(h.ctx, h.publicToken).Return(open, nil).Once()
	h.sessionTx.EXPECT().
		ReplaceSelectedCreditKindAndInvalidateEvaluation(
			h.ctx,
			open.ID,
			model.PayNextMonthCreditKind,
			1,
			open.DecisionID,
			h.now,
		).
		Return(replaced, nil).
		Once()

	h.setApprovedDecisionCreateOutput()
	h.expectExternalBind(replaced, bound)
	h.sessionTx.EXPECT().LockByID(h.ctx, replaced.ID).Return(bound, nil).Once()
	h.sessionTx.EXPECT().
		LinkDecision(h.ctx, replaced.ID, h.decisionID, 2, h.now).
		Return(linked, nil).
		Once()

	got, err := h.uc.SelectSelection(h.ctx, SelectSelectionInput{
		Token:                        h.publicToken,
		CreditKind:                   model.PayNextMonthCreditKind,
		ExpectedEvaluationGeneration: 1,
	})
	require.NoError(t, err)
	require.Equal(t, 2, got.EvaluationGeneration)
	require.Equal(t, model.PayNextMonthCreditKind, got.Session.SelectedCreditKind)
	require.Equal(t, ApprovedOfferOutcome, got.Offer.Outcome)
	require.Empty(t, h.notificationCalls)
	require.Len(t, h.decisions.calls, 1)
}
