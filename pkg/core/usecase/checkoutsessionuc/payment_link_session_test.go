package checkoutsessionuc

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	merchantnoop "github.com/parstis/bnpl-backend/pkg/adapter/external/services/merchant/noop"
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

	link := model.MerchantPaymentLink{
		ID: linkID, RootLinkID: linkID, MerchantProfileID: h.merchantPID, MerchantOutletID: h.branchID,
		ExternalMerchantID: h.merchantID, ExternalOutletID: h.storeID,
		PurchaseChannel: model.PaymentLinkPurchaseChannel,
		Status:          model.ActiveMerchantPaymentLinkStatus, ValidFrom: h.now.Add(-time.Minute),
	}
	links := mock.NewMerchantPaymentLink(t)
	linksQ := mock.NewMerchantPaymentLinkTxQueryer(t)

	links.EXPECT().Tx(h.tx).Return(linksQ).Times(calls)
	linksQ.EXPECT().GetByID(h.ctx, linkID).Return(link, nil).Times(2 * calls)
	linksQ.EXPECT().LockByID(h.ctx, linkID).Return(link, nil).Times(calls)

	guard, err := merchantadmission.NewPaymentLinkGuard(
		links,
		h.uc.merchantOutlet,
		mock.NewMerchantReferenceVersions(t),
		merchantnoop.NewReferenceClient(),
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

func TestPaymentLinkLinkedRetryProjection_SurvivesSessionTTLAndRespectsSource(t *testing.T) {
	for _, status := range []model.MerchantPaymentLinkStatus{model.ActiveMerchantPaymentLinkStatus, model.RevokedMerchantPaymentLinkStatus} {
		t.Run(string(status), func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			h.expectPool(4, 1)
			linkID := model.MerchantPaymentLinkID(uuid.New())
			session := h.session(withContract(h.contractID), withExpiresAt(h.now.Add(-time.Second)), func(s *model.CheckoutSession) {
				s.Origin = model.InternalCheckoutSessionOrigin
				s.PurchaseChannel = model.PaymentLinkPurchaseChannel
				s.MerchantPaymentLinkID = &linkID
				s.SelectedCreditKind = ""
			})
			h.sessionCQ.EXPECT().GetByPublicToken(h.ctx, h.publicToken).Return(session, nil).Once()
			h.customerCQ.EXPECT().GetByExternalCustomerID(h.ctx, h.profileID).Return(h.customerProfile(), nil).Once()
			created := h.createdContract(true)
			created.Contract.DecisionID = h.decisionID
			h.contractCQ.EXPECT().GetByID(h.ctx, h.contractID).Return(created.Contract, nil).Once()
			h.decisionCQ.EXPECT().GetByID(h.ctx, h.decisionID).Return(model.Decision{PolicyID: "checkout_contract_approval", PolicyVersion: "v1"}, nil).Once()
			attempt := created.PaymentAttempt
			attempt.State = model.FailedPaymentAttemptState
			attempt.FinancialOutcomeResolved = true
			h.attemptCQ.EXPECT().GetByContractIDAndPurposeWithItems(h.ctx, h.contractID, model.CheckoutFirstInstallmentFinancialCorePaymentPurpose).Return(attempt, nil).Once()
			merchant := model.MerchantProfile{ID: h.merchantPID, ExternalMerchantID: h.merchantID, Status: model.ActiveMerchantStatus}
			outlet := model.MerchantOutlet{ID: h.branchID, MerchantProfileID: h.merchantPID, ExternalMerchantID: h.merchantID, ExternalOutletID: h.storeID, Status: model.ActiveOutletStatus, Presences: []model.OutletPresence{model.OutletPresenceVirtual}}
			h.merchantCQ.EXPECT().GetByID(h.ctx, h.merchantPID).Return(merchant, nil).Once()
			// Replace the harness default, which deliberately has no presence.
			h.branchCQ.ExpectedCalls = nil
			h.branchCQ.EXPECT().GetByID(h.ctx, h.branchID).Return(outlet, nil).Once()
			links := mock.NewMerchantPaymentLink(t)
			linksQ := mock.NewMerchantPaymentLinkConnQueryer(t)
			links.EXPECT().Conn(h.conn).Return(linksQ).Once()
			linksQ.EXPECT().GetByID(h.ctx, linkID).Return(model.MerchantPaymentLink{ID: linkID, RootLinkID: linkID, MerchantProfileID: h.merchantPID, MerchantOutletID: h.branchID, ExternalMerchantID: h.merchantID, ExternalOutletID: h.storeID, PurchaseChannel: model.PaymentLinkPurchaseChannel, Status: status}, nil).Once()
			if status == model.ActiveMerchantPaymentLinkStatus {
				linksQ.EXPECT().OutletProjectionCurrent(h.ctx, merchant, outlet).Return(true, nil).Once()
			}

			guard, err := merchantadmission.NewPaymentLinkGuard(links, h.uc.merchantOutlet, mock.NewMerchantReferenceVersions(t), merchantnoop.NewReferenceClient(), adapterclock.NewFixed(h.now, time.UTC))
			require.NoError(t, err)
			h.uc.paymentLinkAdmission = guard
			got, err := h.uc.GetPaymentLinkSession(h.ctx, GetPaymentLinkSessionInput{Token: h.publicToken, ExternalCustomerID: h.profileID, PaymentLinkID: linkID})
			require.NoError(t, err)
			require.Equal(t, model.OpenCheckoutSessionStatus, got.Session.Status)
			require.False(t, got.NewCommitmentAllowed)
			require.Equal(t, status == model.ActiveMerchantPaymentLinkStatus, got.RetryPaymentAvailable)
		})
	}
}
