package checkoutsessionuc

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	merchantfake "github.com/parstis/bnpl-backend/pkg/adapter/external/merchant/fake"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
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

func expectPaymentLinkFence(t *testing.T, h *harness, linkID model.MerchantPaymentLinkID, calls int) {
	t.Helper()

	presenceID := model.ExternalMerchantPresenceID(uuid.New())
	presence := model.MerchantPresence{
		ID: model.MerchantPresenceID(uuid.New()), MerchantProfileID: h.merchantPID, MerchantOutletID: h.branchID,
		ExternalMerchantID: h.merchantID, ExternalOutletID: h.storeID, ExternalPresenceID: presenceID,
		Kind: model.OutletPresenceVirtual, Status: model.ActiveMerchantPresenceStatus, AggregateVersion: 1,
	}
	link := model.MerchantPaymentLink{
		ID: linkID, RootLinkID: linkID, MerchantProfileID: h.merchantPID, MerchantOutletID: h.branchID,
		ExternalMerchantID: h.merchantID, ExternalOutletID: h.storeID, ExternalPresenceID: presenceID,
		MerchantPresenceID: presence.ID, PurchaseChannel: model.PaymentLinkPurchaseChannel,
		Status: model.ActiveMerchantPaymentLinkStatus, ValidFrom: h.now.Add(-time.Minute),
	}
	links := mock.NewMerchantPaymentLink(t)
	linksQ := mock.NewMerchantPaymentLinkTxQueryer(t)
	presences := mock.NewMerchantPresence(t)
	presencesQ := mock.NewMerchantPresenceTxQueryer(t)

	links.EXPECT().Tx(h.tx).Return(linksQ).Times(calls)
	linksQ.EXPECT().GetByID(h.ctx, linkID).Return(link, nil).Times(2 * calls)
	linksQ.EXPECT().LockByID(h.ctx, linkID).Return(link, nil).Times(calls)
	presences.EXPECT().Tx(h.tx).Return(presencesQ).Times(calls)
	presencesQ.EXPECT().LockByExternalPresenceID(h.ctx, presenceID).Return(presence, nil).Times(calls)

	guard, err := merchantadmission.NewPaymentLinkGuard(
		links,
		h.uc.merchantOutlet,
		presences,
		merchantfake.NewPresenceClient(),
		adapterclock.NewFixed(h.now, time.UTC),
	)
	require.NoError(t, err)
	h.uc.paymentLinkAdmission = guard
}

func TestPaymentLinkHistoricalCheckoutKeepsExactOwnershipWithoutPublicToken(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(2, 0)
	linkID := model.MerchantPaymentLinkID(uuid.New())
	session := h.session(func(s *model.CheckoutSession) {
		s.Origin = model.InternalCheckoutSessionOrigin
		s.PurchaseChannel = model.PaymentLinkPurchaseChannel
		s.MerchantPaymentLinkID = &linkID
		s.Status = model.CompletedCheckoutSessionStatus
		s.DecisionID = nil
	})
	h.sessionCQ.EXPECT().GetByPublicToken(h.ctx, h.publicToken).Return(session, nil).Twice()
	h.customerCQ.EXPECT().GetByExternalCustomerID(h.ctx, h.profileID).Return(h.customerProfile(), nil).Once()

	other := model.ExternalCustomerID(uuid.New())
	otherProfile := h.customerProfile()
	otherProfile.ID = model.CustomerID(uuid.New())
	h.customerCQ.EXPECT().GetByExternalCustomerID(h.ctx, other).Return(otherProfile, nil).Once()

	got, err := h.uc.GetPaymentLinkSession(h.ctx, GetPaymentLinkSessionInput{
		Token: h.publicToken, ExternalCustomerID: h.profileID,
	})
	require.NoError(t, err)
	require.Equal(t, model.CompletedCheckoutSessionStatus, got.Session.Status)
	require.False(t, got.NewCommitmentAllowed)

	_, err = h.uc.GetPaymentLinkSession(h.ctx, GetPaymentLinkSessionInput{
		Token: h.publicToken, ExternalCustomerID: other,
	})
	require.Error(t, err)
}
