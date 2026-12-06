package checkoutsessionuc

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestSelectCreditKind_StoresPreferredOnly(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(1, 1)

	open := h.session(func(s *model.CheckoutSession) {
		s.SelectedCreditKind = ""
		s.PreferredCreditKind = ""
		s.DecisionID = nil
	})
	preferred := open
	preferred.PreferredCreditKind = model.PayInInstallmentsCreditKind

	h.sessionTx.EXPECT().LockByPublicToken(h.ctx, h.publicToken).Return(open, nil).Once()
	h.merchantTx.EXPECT().GetByID(h.ctx, h.merchantPID).Return(model.MerchantProfile{
		ID: h.merchantPID, ExternalMerchantID: h.merchantID, Status: model.ActiveMerchantStatus,
	}, nil).Once()
	h.sessionCQ.EXPECT().GetByPublicToken(h.ctx, h.publicToken).Return(open, nil).Once()
	h.merchantCQ.EXPECT().GetByID(h.ctx, h.merchantPID).Return(model.MerchantProfile{
		ID: h.merchantPID, ExternalMerchantID: h.merchantID, Status: model.ActiveMerchantStatus,
	}, nil).Once()
	h.sessionTx.EXPECT().
		SetPreferredCreditKind(h.ctx, open.ID, model.PayInInstallmentsCreditKind, h.now).
		Return(preferred, nil).Once()

	output, err := h.uc.SelectCreditKind(h.ctx, SelectCreditKindInput{
		Token:              h.publicToken,
		ExternalMerchantID: h.merchantID,
		MerchantOutletID:   h.branchID,
		CreditKind:         model.PayInInstallmentsCreditKind,
	})
	require.NoError(t, err)
	require.Equal(t, model.PayInInstallmentsCreditKind, output.Session.PreferredCreditKind)
	require.Empty(t, output.Session.SelectedCreditKind)
}

func TestSelectCreditKind_SamePreferenceIsIdempotent(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(1, 1)

	open := h.session(func(s *model.CheckoutSession) {
		s.PreferredCreditKind = model.PayInInstallmentsCreditKind
		s.SelectedCreditKind = ""
		s.DecisionID = nil
	})

	h.sessionTx.EXPECT().LockByPublicToken(h.ctx, h.publicToken).Return(open, nil).Once()
	h.merchantTx.EXPECT().GetByID(h.ctx, h.merchantPID).Return(model.MerchantProfile{
		ID: h.merchantPID, ExternalMerchantID: h.merchantID, Status: model.ActiveMerchantStatus,
	}, nil).Once()
	h.sessionCQ.EXPECT().GetByPublicToken(h.ctx, h.publicToken).Return(open, nil).Once()
	h.merchantCQ.EXPECT().GetByID(h.ctx, h.merchantPID).Return(model.MerchantProfile{
		ID: h.merchantPID, ExternalMerchantID: h.merchantID, Status: model.ActiveMerchantStatus,
	}, nil).Once()

	output, err := h.uc.SelectCreditKind(h.ctx, SelectCreditKindInput{
		Token:              h.publicToken,
		ExternalMerchantID: h.merchantID,
		MerchantOutletID:   h.branchID,
		CreditKind:         model.PayInInstallmentsCreditKind,
	})
	require.NoError(t, err)
	require.Equal(t, open.PreferredCreditKind, output.Session.PreferredCreditKind)
}

func TestSelectCreditKind_RejectsConfirmingSession(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(1, 1)

	open := h.session(withStatus(model.ConfirmingCheckoutSessionStatus))
	h.sessionCQ.EXPECT().GetByPublicToken(h.ctx, h.publicToken).Return(open, nil).Once()
	h.merchantCQ.EXPECT().GetByID(h.ctx, h.merchantPID).Return(model.MerchantProfile{
		ID: h.merchantPID, ExternalMerchantID: h.merchantID, Status: model.ActiveMerchantStatus,
	}, nil).Once()
	h.sessionTx.EXPECT().LockByPublicToken(h.ctx, h.publicToken).Return(open, nil).Once()
	h.merchantTx.EXPECT().GetByID(h.ctx, h.merchantPID).Return(model.MerchantProfile{
		ID: h.merchantPID, ExternalMerchantID: h.merchantID, Status: model.ActiveMerchantStatus,
	}, nil).Once()

	_, err := h.uc.SelectCreditKind(h.ctx, SelectCreditKindInput{
		Token:              h.publicToken,
		ExternalMerchantID: h.merchantID,
		MerchantOutletID:   h.branchID,
		CreditKind:         model.PayInInstallmentsCreditKind,
	})
	requireCerr(t, err, cerr.CodeConflict, "error.checkout_session_cannot_continue_in_its_current_state")
}

func TestSelectCreditKind_RejectsForeignMerchant(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(1, 0)

	foreign := model.ExternalMerchantID(h.merchantID)
	copy(foreign[:], []byte("foreign-merchant!!!!"))

	open := h.session(func(s *model.CheckoutSession) {
		s.SelectedCreditKind = ""
		s.DecisionID = nil
	})
	h.sessionCQ.EXPECT().GetByPublicToken(h.ctx, h.publicToken).Return(open, nil).Once()
	h.merchantCQ.EXPECT().GetByID(h.ctx, h.merchantPID).Return(model.MerchantProfile{
		ID: h.merchantPID, ExternalMerchantID: h.merchantID, Status: model.ActiveMerchantStatus,
	}, nil).Once()

	_, err := h.uc.SelectCreditKind(h.ctx, SelectCreditKindInput{
		Token:              h.publicToken,
		ExternalMerchantID: foreign,
		MerchantOutletID:   h.branchID,
		CreditKind:         model.PayInInstallmentsCreditKind,
	})
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound))
}
