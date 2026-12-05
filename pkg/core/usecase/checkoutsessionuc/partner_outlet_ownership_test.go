package checkoutsessionuc

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// Cross-outlet isolation: a credential for Outlet A must never observe or mutate
// a checkout owned by Outlet B under the same merchant (opaque not-found).

func TestGetPartnerStatus_CrossOutletNotFound(t *testing.T) {
	t.Parallel()
	h := newHarness(t)

	session := h.session()
	otherOutlet := model.MerchantOutletID(uuid.New())

	h.expectPool(1, 0)
	h.merchantCQ.EXPECT().GetByMerchantID(h.ctx, h.merchantID).Return(model.MerchantProfile{
		ID:                 session.MerchantProfileID,
		ExternalMerchantID: h.merchantID,
		Status:             model.ActiveMerchantStatus,
	}, nil).Once()
	h.sessionCQ.EXPECT().GetByPublicToken(h.ctx, h.publicToken).Return(session, nil).Once()

	_, err := h.uc.GetPartnerStatus(h.ctx, GetPartnerStatusInput{
		CheckoutSessionToken: h.publicToken,
		ExternalMerchantID:   h.merchantID,
		MerchantOutletID:     otherOutlet,
	})
	requireCerr(t, err, cerr.CodeResourceNotFound, "error.checkout_session_not_found")
}

func TestCancelByMerchant_CrossOutletNotFound(t *testing.T) {
	t.Parallel()
	h := newHarness(t)

	session := h.session()
	otherOutlet := model.MerchantOutletID(uuid.New())

	h.expectPool(1, 1)
	h.sessionCQ.EXPECT().GetByPublicToken(h.ctx, h.publicToken).Return(session, nil).Once()
	h.sessionTx.EXPECT().LockByID(h.ctx, h.sessionID).Return(session, nil).Once()
	h.merchantTx.EXPECT().GetByMerchantID(h.ctx, h.merchantID).Return(model.MerchantProfile{
		ID:                 h.merchantPID,
		ExternalMerchantID: h.merchantID,
		Status:             model.ActiveMerchantStatus,
	}, nil).Once()

	_, err := h.uc.CancelByMerchant(h.ctx, CancelByMerchantInput{
		CheckoutSessionToken: h.publicToken,
		ExternalMerchantID:   h.merchantID,
		MerchantOutletID:     otherOutlet,
	})
	requireCerr(t, err, cerr.CodeResourceNotFound, "error.checkout_session_not_found")
}

func TestSelectCreditKind_CrossOutletNotFound(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.expectPool(0, 0)

	// Ownership is enforced in preflight before CRS or the mutation Tx.
	confirming := h.confirmingSession()
	otherOutlet := model.MerchantOutletID(uuid.New())

	h.merchantCQ.EXPECT().
		GetByID(h.ctx, h.merchantPID).
		Return(model.MerchantProfile{
			ID:                 h.merchantPID,
			ExternalMerchantID: h.merchantID,
			Status:             model.ActiveMerchantStatus,
		}, nil).Once()
	h.sessionCQ.EXPECT().
		GetByPublicToken(h.ctx, h.publicToken).
		Return(confirming, nil).Once()

	_, err := h.uc.SelectCreditKind(h.ctx, SelectCreditKindInput{
		Token:                        h.publicToken,
		ExternalMerchantID:           h.merchantID,
		MerchantOutletID:             otherOutlet,
		CreditKind:                   model.PayInInstallmentsCreditKind,
		ExpectedEvaluationGeneration: 1,
	})
	requireCerr(t, err, cerr.CodeResourceNotFound, "error.checkout_session_not_found")
}

func TestVerifyByMerchant_CrossOutletNotFound(t *testing.T) {
	t.Parallel()
	h := newHarness(t)

	terminalID := model.MerchantTerminalID(uuid.New())
	pending := h.verifyPendingSession(withContract(h.contractID))
	otherOutlet := model.MerchantOutletID(uuid.New())

	h.expectPool(1, 1)
	h.sessionTx.EXPECT().LockByPublicToken(h.ctx, h.publicToken).Return(pending, nil).Once()
	h.merchantTx.EXPECT().GetByID(h.ctx, h.merchantPID).Return(model.MerchantProfile{
		ID:                 h.merchantPID,
		ExternalMerchantID: h.merchantID,
		Status:             model.ActiveMerchantStatus,
	}, nil).Once()

	_, err := h.uc.VerifyByMerchant(h.ctx, VerifyByMerchantInput{
		CheckoutSessionToken: h.publicToken,
		ExternalMerchantID:   h.merchantID,
		MerchantOutletID:     otherOutlet,
		MerchantOrderID:      pending.MerchantOrderID,
		TerminalID:           terminalID,
	})
	requireCerr(t, err, cerr.CodeResourceNotFound, "error.checkout_session_not_found")
}

func TestCheckoutSession_OwnedByOutlet(t *testing.T) {
	t.Parallel()

	outletA := model.MerchantOutletID(uuid.New())
	outletB := model.MerchantOutletID(uuid.New())
	session := model.CheckoutSession{MerchantOutletID: outletA}

	require.True(t, session.OwnedByOutlet(outletA))
	require.False(t, session.OwnedByOutlet(outletB))
	require.False(t, session.OwnedByOutlet(model.MerchantOutletID{}))
}
