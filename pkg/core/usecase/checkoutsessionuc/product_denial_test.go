package checkoutsessionuc

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/event/checkoutlifecycle"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

func TestSelectSelection_ProductDenialCanReplayAndSwitch(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		kind       model.CreditKind
		otherKind  model.CreditKind
		reason     string
		otherWorks bool
	}{
		{
			name: "only installments assigned", kind: model.PayNextMonthCreditKind,
			otherKind: model.PayInInstallmentsCreditKind, reason: model.CreditLimitMissingDecisionReason, otherWorks: true,
		},
		{
			name: "only monthly assigned", kind: model.PayInInstallmentsCreditKind,
			otherKind: model.PayNextMonthCreditKind, reason: model.CreditLimitMissingDecisionReason, otherWorks: true,
		},
		{
			name: "neither product assigned", kind: model.PayInInstallmentsCreditKind,
			otherKind: model.PayNextMonthCreditKind, reason: model.CreditLimitMissingDecisionReason,
		},
		{
			name: "one product expired", kind: model.PayInInstallmentsCreditKind,
			otherKind: model.PayNextMonthCreditKind, reason: model.CreditLimitExpiredDecisionReason, otherWorks: true,
		},
		{
			name: "previous monthly cycle unpaid", kind: model.PayNextMonthCreditKind,
			otherKind: model.PayInInstallmentsCreditKind, reason: model.MonthlyPreviousCycleUnpaidDecisionReason, otherWorks: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t)
			h.expectPool(0, 0)
			observer := newAllowAllCheckoutObserver(t)
			h.uc.observer = observer

			linked := h.session(func(s *model.CheckoutSession) { s.SelectedCreditKind = tt.kind })
			session := linked
			session.DecisionID = nil
			h.sessionTx.EXPECT().LockByPublicToken(h.ctx, h.publicToken).Return(session, nil).Once()
			h.expectExternalBind(session, session)
			expectProductDecisionLink(h, session, linked)

			decisionExpiresAt := h.approvedDecisionExpiresAt()
			decision := model.Decision{
				ID: h.decisionID, Outcome: model.DeniedDecisionOutcome, ReasonCodes: []string{tt.reason},
				ExpiresAt: &decisionExpiresAt,
			}
			h.decisions.output = decisionuc.CreateOutput{Decision: decision}
			input := SelectSelectionInput{
				Token: h.publicToken, CreditKind: tt.kind, ExpectedEvaluationGeneration: 1,
			}

			selected, err := h.uc.SelectSelection(h.ctx, input)
			require.NoError(t, err)
			require.Equal(t, model.OpenCheckoutSessionStatus, selected.Session.Status)
			require.Equal(t, DeniedOfferOutcome, selected.Offer.Outcome)
			require.False(t, selected.Offer.ExposeAvailableCredit)
			require.Nil(t, selected.Session.ContractID)

			h.sessionTx.EXPECT().LockByPublicToken(h.ctx, h.publicToken).Return(linked, nil).Once()
			h.decisionCQ.EXPECT().GetByID(h.ctx, h.decisionID).Return(decision, nil).Once()

			replay, err := h.uc.SelectSelection(h.ctx, input)
			require.NoError(t, err)
			require.Equal(t, selected, replay)
			require.Len(t, h.decisions.calls, 1)
			require.Equal(t, checkoutSessionDecisionKey(session.ID, 1), h.decisions.calls[0].CheckoutKey)
			require.Equal(t, tt.kind, h.decisions.calls[0].CreditKind)
			observer.AssertNumberOfCalls(t, "OfferPrepared", 0)

			assertSwitchSelectedProduct(h, linked, tt.otherKind, tt.otherWorks)
			require.Empty(t, h.notificationCalls)
		})
	}
}

func TestSelectSelection_BothAssignedProductsCanBeSelected(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(0, 0)

	linked := h.session()
	session := h.session(withoutDecision())
	h.sessionTx.EXPECT().LockByPublicToken(h.ctx, h.publicToken).Return(session, nil).Once()
	h.expectExternalBind(session, session)
	expectProductDecisionLink(h, session, linked)
	h.setApprovedDecisionCreateOutput()

	got, err := h.uc.SelectSelection(h.ctx, SelectSelectionInput{
		Token:                        h.publicToken,
		CreditKind:                   model.PayInInstallmentsCreditKind,
		ExpectedEvaluationGeneration: 1,
	})
	require.NoError(t, err)
	require.Equal(t, model.OpenCheckoutSessionStatus, got.Session.Status)
	require.Equal(t, ApprovedOfferOutcome, got.Offer.Outcome)
	require.Nil(t, got.Session.ContractID)
	require.Len(t, h.decisions.calls, 1)
	require.Equal(t, model.PayInInstallmentsCreditKind, h.decisions.calls[0].CreditKind)

	assertSwitchSelectedProduct(h, linked, model.PayNextMonthCreditKind, true)
	require.Empty(t, h.notificationCalls)
}

func expectProductDecisionLink(h *harness, unlinked, linked model.CheckoutSession) {
	h.t.Helper()

	h.sessionTx.EXPECT().LockByID(h.ctx, unlinked.ID).Return(unlinked, nil).Once()
	h.sessionTx.EXPECT().LinkDecision(
		h.ctx,
		unlinked.ID,
		*linked.DecisionID,
		unlinked.EvaluationGeneration,
		h.now,
	).Return(linked, nil).Once()
}

func assertSwitchSelectedProduct(h *harness, prior model.CheckoutSession, kind model.CreditKind, approved bool) {
	h.t.Helper()

	switched := prior
	switched.SelectedCreditKind = kind
	switched.EvaluationGeneration++
	switched.DecisionID = nil
	linked := switched
	nextID := model.DecisionID(uuid.New())
	linked.DecisionID = &nextID

	h.sessionTx.EXPECT().LockByPublicToken(h.ctx, h.publicToken).Return(prior, nil).Once()
	h.sessionTx.EXPECT().ReplaceSelectedCreditKindAndInvalidateEvaluation(
		h.ctx,
		prior.ID,
		kind,
		prior.EvaluationGeneration,
		prior.DecisionID,
		h.now,
	).Return(switched, nil).Once()
	h.expectExternalBind(switched, switched)
	expectProductDecisionLink(h, switched, linked)

	want := DeniedOfferOutcome
	if approved {
		h.setApprovedDecisionCreateOutput()
		want = ApprovedOfferOutcome
	} else {
		h.decisions.output = decisionuc.CreateOutput{
			Decision: model.Decision{
				Outcome: model.DeniedDecisionOutcome, ReasonCodes: []string{model.CreditLimitMissingDecisionReason},
			},
		}
	}

	h.decisions.output.Decision.ID = nextID
	got, err := h.uc.SelectSelection(h.ctx, SelectSelectionInput{
		Token: h.publicToken, CreditKind: kind, ExpectedEvaluationGeneration: prior.EvaluationGeneration,
	})
	require.NoError(h.t, err)
	require.Equal(h.t, model.OpenCheckoutSessionStatus, got.Session.Status)
	require.Equal(h.t, want, got.Offer.Outcome)
	require.Equal(h.t, switched.EvaluationGeneration, got.EvaluationGeneration)
	require.Equal(h.t, nextID, *got.Session.DecisionID)
	require.Nil(h.t, got.Session.ContractID)
	require.Len(h.t, h.decisions.calls, 2)
	require.Equal(h.t, checkoutSessionDecisionKey(switched.ID, 2), h.decisions.calls[1].CheckoutKey)
	require.Equal(h.t, kind, h.decisions.calls[1].CreditKind)
}

func TestEvaluateSession_GlobalDenialTerminatesCheckout(t *testing.T) {
	t.Parallel()

	for _, reason := range []string{
		model.CollectionsDefaultBlocksNewCreditDecisionReason,
		model.CreditScopePurchaseBlockedDecisionReason,
		model.CustomerProfileNotActiveDecisionReason,
		model.MerchantProfileNotActiveDecisionReason,
	} {
		t.Run(reason, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t)
			h.expectPool(0, 0)

			linked := h.session()
			session := h.session(withoutDecision())
			terminal := h.session(withStatus(model.UnavailableCheckoutSessionStatus))

			h.decisions.output = decisionuc.CreateOutput{
				Decision: model.Decision{
					ID: h.decisionID, Outcome: model.DeniedDecisionOutcome, ReasonCodes: []string{reason},
				},
			}
			expectProductDecisionLink(h, session, linked)
			h.sessionTx.EXPECT().UpdateStatus(h.ctx, session.ID, terminal.Status, h.now).Return(terminal, nil).Once()
			h.expectLifecycleEvent(terminal, checkoutlifecycle.EventTypeUnavailable)

			got, offer, err := h.uc.evaluateSession(h.ctx, session)
			require.NoError(t, err)
			require.Equal(t, model.UnavailableCheckoutSessionStatus, got.Status)
			require.Equal(t, DeniedOfferOutcome, offer.Outcome)
			require.Nil(t, got.ContractID)
			require.Len(t, h.decisions.calls, 1)
		})
	}
}

func TestSelectPaymentLinkSelection_MissingProductKeepsCheckoutOpen(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(0, 0)

	linkID := model.MerchantPaymentLinkID(uuid.New())
	linked := h.session(func(s *model.CheckoutSession) {
		s.Origin = model.InternalCheckoutSessionOrigin
		s.PurchaseChannel = model.PaymentLinkPurchaseChannel
		s.MerchantPaymentLinkID = &linkID
		s.SelectedCreditKind = model.PayNextMonthCreditKind
	})
	session := linked
	session.DecisionID = nil
	h.sessionTx.EXPECT().LockByPublicToken(h.ctx, h.publicToken).Return(session, nil).Once()
	h.customerTx.EXPECT().LockByExternalCustomerID(h.ctx, h.profileID).Return(h.customerProfile(), nil).Once()
	expectPaymentLinkFence(t, h, linkID, 2)
	expectProductDecisionLink(h, session, linked)

	h.decisions.output = decisionuc.CreateOutput{
		Decision: model.Decision{
			ID:      h.decisionID,
			Outcome: model.DeniedDecisionOutcome,
			ReasonCodes: []string{
				model.CreditLimitMissingDecisionReason,
			},
		},
	}

	got, err := h.uc.SelectPaymentLinkSelection(h.ctx, SelectPaymentLinkSelectionInput{
		Token:                        h.publicToken,
		ExternalCustomerID:           h.profileID,
		PaymentLinkID:                linkID,
		CreditKind:                   model.PayNextMonthCreditKind,
		ExpectedEvaluationGeneration: 1,
	})
	require.NoError(t, err)
	require.Equal(t, model.OpenCheckoutSessionStatus, got.Session.Status)
	require.Equal(t, DeniedOfferOutcome, got.Offer.Outcome)
	require.Nil(t, got.Session.ContractID)
	require.Len(t, h.decisions.calls, 1)
	require.Equal(t, model.PaymentLinkPurchaseChannel, h.decisions.calls[0].PurchaseContext.Channel)
	require.Empty(t, h.identityCalls)
	require.Empty(t, h.notificationCalls)
}

func TestRecordEvaluation_StaleProductGenerationCannotLinkDecision(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(0, 1)

	winner := h.session(withGeneration(2), withoutDecision(), func(s *model.CheckoutSession) {
		s.SelectedCreditKind = model.PayNextMonthCreditKind
	})
	h.sessionTx.EXPECT().LockByID(h.ctx, h.sessionID).Return(winner, nil).Once()

	_, err := h.uc.recordEvaluation(
		h.ctx,
		h.sessionID,
		1,
		h.decisionID,
		model.OpenCheckoutSessionStatus,
		"",
	)
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
}

func TestSelectSelection_UnavailablePlanDeniesOnlySelectedKind(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(0, 0)
	session := h.session(withoutDecision())
	h.sessionTx.EXPECT().LockByPublicToken(h.ctx, h.publicToken).Return(session, nil).Once()
	h.expectExternalBind(session, session)
	h.decisions.err = policymanagementuc.ErrNoEligibleCheckoutFinancingPlan

	input := SelectSelectionInput{
		Token: h.publicToken, CreditKind: session.SelectedCreditKind,
		ExpectedEvaluationGeneration: session.EvaluationGeneration,
	}
	got, err := h.uc.SelectSelection(h.ctx, input)
	require.NoError(t, err)
	require.Equal(t, model.OpenCheckoutSessionStatus, got.Session.Status)
	require.Equal(t, session.EvaluationGeneration, got.EvaluationGeneration)
	require.Nil(t, got.Session.DecisionID)
	require.Nil(t, got.Session.ContractID)
	require.Equal(t, DeniedOfferOutcome, got.Offer.Outcome)
	require.NotNil(t, got.Offer.Reason)
	require.Equal(t, "CREDIT_KIND_DISABLED", got.Offer.Reason.Code)
	require.False(t, got.Offer.ExposeAvailableCredit)
	require.Empty(t, h.notificationCalls)

	h.decisions.err = nil
	assertSwitchSelectedProduct(h, session, model.PayNextMonthCreditKind, true)
}

func TestEvaluateSession_TechnicalFailureDoesNotProduceDeniedOffer(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(1, 0)

	technical := cerr.ExternalServiceUnavailable(nil)
	h.decisions.err = technical

	session := h.session(withoutDecision())
	got, offer, err := h.uc.evaluateSession(h.ctx, session)
	require.ErrorIs(t, err, technical)
	require.Equal(t, model.CheckoutSession{}, got)
	require.Equal(t, Offer{}, offer)
	require.Len(t, h.decisions.calls, 1)
}
