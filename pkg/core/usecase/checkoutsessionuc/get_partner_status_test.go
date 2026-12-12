package checkoutsessionuc

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestGetPartnerStatus_VerifiedIncludesCommercialFields(t *testing.T) {
	t.Parallel()
	h := newHarness(t)

	verifiedAt := h.now.Add(-time.Minute)
	method := model.MerchantVerifiedCheckoutCompletionMethod
	session := h.session(
		withStatus(model.CompletedCheckoutSessionStatus),
		func(s *model.CheckoutSession) {
			s.RequestedAmountMinor = 120_000_000
			s.Currency = model.Currency("IRR")
			s.CompletionMethod = &method
			s.MerchantVerifiedAt = &verifiedAt
			s.CompletedAt = &verifiedAt
			s.MerchantOrderID = "DAMZ-ORDER-1001"
		},
	)

	h.expectPool(1, 0)
	h.merchantCQ.EXPECT().GetByMerchantID(h.ctx, h.merchantID).Return(model.MerchantProfile{
		ID:                 session.MerchantProfileID,
		ExternalMerchantID: h.merchantID,
		Status:             model.ActiveMerchantStatus,
	}, nil).Once()
	h.sessionCQ.EXPECT().GetByPublicToken(h.ctx, h.publicToken).Return(session, nil).Once()

	output, err := h.uc.GetPartnerStatus(h.ctx, GetPartnerStatusInput{
		CheckoutSessionToken: h.publicToken,
		ExternalMerchantID:   h.merchantID,
		MerchantOutletID:     h.branchID,
	})
	require.NoError(t, err)
	require.Equal(t, h.publicToken, output.CheckoutSessionToken)
	require.Equal(t, "DAMZ-ORDER-1001", output.MerchantOrderID)
	require.Equal(t, model.CompletedCheckoutSessionStatus, output.Status)
	require.EqualValues(t, 120_000_000, output.AmountMinor)
	require.Equal(t, model.Currency("IRR"), output.Currency)
	require.NotNil(t, output.VerifiedAt)
	require.True(t, output.VerifiedAt.Equal(verifiedAt))
	require.Nil(t, output.VerificationDeadlineAt)
}

func TestGetPartnerStatus_OpenPastExpiryProjectsExpiredWithoutWrite(t *testing.T) {
	t.Parallel()
	h := newHarness(t)

	session := h.session(
		withStatus(model.OpenCheckoutSessionStatus),
		func(s *model.CheckoutSession) {
			s.ExpiresAt = h.now.Add(-time.Second)
			s.RequestedAmountMinor = 50_000
			s.Currency = model.Currency("IRR")
		},
	)

	h.expectPool(1, 0)
	h.merchantCQ.EXPECT().GetByMerchantID(h.ctx, h.merchantID).Return(model.MerchantProfile{
		ID:                 session.MerchantProfileID,
		ExternalMerchantID: h.merchantID,
		Status:             model.ActiveMerchantStatus,
	}, nil).Once()
	h.sessionCQ.EXPECT().GetByPublicToken(h.ctx, h.publicToken).Return(session, nil).Once()
	// No UpdateStatus / Enqueue expectations: GET must stay read-only.

	output, err := h.uc.GetPartnerStatus(h.ctx, GetPartnerStatusInput{
		CheckoutSessionToken: h.publicToken,
		ExternalMerchantID:   h.merchantID,
		MerchantOutletID:     h.branchID,
	})
	require.NoError(t, err)
	require.Equal(t, model.ExpiredCheckoutSessionStatus, output.Status)
	require.Nil(t, output.VerifiedAt)
	require.Nil(t, output.VerificationDeadlineAt)
	require.EqualValues(t, 50_000, output.AmountMinor)
}

func TestGetPartnerStatus_ForeignMerchantNotFound(t *testing.T) {
	t.Parallel()
	h := newHarness(t)

	session := h.session()
	session.MerchantProfileID = model.MerchantProfileID(uuid.New())

	h.expectPool(1, 0)
	h.merchantCQ.EXPECT().GetByMerchantID(h.ctx, h.merchantID).Return(model.MerchantProfile{
		ID:                 h.merchantPID,
		ExternalMerchantID: h.merchantID,
		Status:             model.ActiveMerchantStatus,
	}, nil).Once()
	h.sessionCQ.EXPECT().GetByPublicToken(h.ctx, h.publicToken).Return(session, nil).Once()

	_, err := h.uc.GetPartnerStatus(h.ctx, GetPartnerStatusInput{
		CheckoutSessionToken: h.publicToken,
		ExternalMerchantID:   h.merchantID,
		MerchantOutletID:     h.branchID,
	})
	requireCerr(t, err, cerr.CodeResourceNotFound, "error.checkout_session_not_found")
}
