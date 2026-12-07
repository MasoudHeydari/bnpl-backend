package checkoutsessionuc

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestAssertPaymentLinkSession_ChannelFreeze(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	linkID := model.MerchantPaymentLinkID(uuid.New())
	session := h.session(func(s *model.CheckoutSession) {
		s.Origin = model.InternalCheckoutSessionOrigin
		s.PurchaseChannel = model.OnlinePurchaseChannel
		s.MerchantPaymentLinkID = &linkID
	})

	err := assertPaymentLinkSession(session, linkID, "test")
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound))
}

func TestAssertPaymentLinkSession_OwnershipMismatch(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	linkID := model.MerchantPaymentLinkID(uuid.New())
	otherLinkID := model.MerchantPaymentLinkID(uuid.New())
	session := h.session(func(s *model.CheckoutSession) {
		s.Origin = model.InternalCheckoutSessionOrigin
		s.PurchaseChannel = model.PaymentLinkPurchaseChannel
		s.MerchantPaymentLinkID = &linkID
	})

	err := assertPaymentLinkSession(session, otherLinkID, "test")
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden))
}

func TestAssertPaymentLinkReplay_CustomerMismatch(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	linkID := model.MerchantPaymentLinkID(uuid.New())
	customerID := model.CustomerID(uuid.New())
	otherCustomer := model.CustomerID(uuid.New())
	session := h.session(func(s *model.CheckoutSession) {
		s.Origin = model.InternalCheckoutSessionOrigin
		s.PurchaseChannel = model.PaymentLinkPurchaseChannel
		s.MerchantPaymentLinkID = &linkID
		s.CustomerID = &customerID
	})

	err := assertPaymentLinkReplay(
		session,
		CreateFromPaymentLinkInput{
			Link: model.MerchantPaymentLink{
				ID:              linkID,
				PurchaseChannel: model.PaymentLinkPurchaseChannel,
			},
			RequestedAmountMinor: session.RequestedAmountMinor,
			Currency:             session.Currency,
		},
		otherCustomer,
	)
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden))
}
