package checkoutsessionuc

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/event/checkoutlifecycle"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestCancelPaymentLinkSessionLockedOwnership(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                                                  string
		wrongLink, wrongOwner, noOutlet, continuation, replay bool
	}{
		{name: "original link"}, {name: "session only", continuation: true},
		{name: "wrong link", wrongLink: true}, {name: "wrong owner", wrongOwner: true},
		{name: "point cannot fall back to outlet", noOutlet: true},
		{name: "idempotent replay", replay: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.expectPool(1, 1)
			linkID := model.MerchantPaymentLinkID(uuid.New())
			open := h.session(func(s *model.CheckoutSession) {
				s.Origin = model.InternalCheckoutSessionOrigin
				s.PurchaseChannel = model.PaymentLinkPurchaseChannel
				s.MerchantPaymentLinkID = &linkID
				if tc.noOutlet {
					s.MerchantOutletID = model.MerchantOutletID{}
				}
				if tc.replay {
					s.Status = model.CanceledCheckoutSessionStatus
				}
			})
			h.sessionCQ.EXPECT().GetByPublicToken(h.ctx, h.publicToken).Return(open, nil).Once()
			h.sessionTx.EXPECT().LockByID(h.ctx, h.sessionID).Return(open, nil).Once()
			in := GetPaymentLinkSessionInput{Token: h.publicToken, ExternalCustomerID: h.profileID, PaymentLinkID: linkID}
			if tc.wrongLink {
				in.PaymentLinkID = model.MerchantPaymentLinkID(uuid.New())
			}
			if tc.continuation {
				in.PaymentLinkID = model.MerchantPaymentLinkID{}
			}
			if !tc.wrongLink && !tc.noOutlet {
				profile := h.customerProfile()
				if tc.wrongOwner {
					profile.ID = model.CustomerID(uuid.New())
				}
				h.customerTx.EXPECT().LockByExternalCustomerID(h.ctx, h.profileID).Return(profile, nil).Once()
			}
			if !tc.wrongLink && !tc.wrongOwner && !tc.noOutlet && !tc.replay {
				canceled := open
				canceled.Status = model.CanceledCheckoutSessionStatus
				h.sessionTx.EXPECT().MarkCanceled(h.ctx, h.sessionID, model.CustomerCanceledCheckoutReason, h.now).Return(canceled, nil).Once()
				h.expectLifecycleEvent(canceled, checkoutlifecycle.EventTypeCanceled)
			}
			out, err := h.uc.CancelPaymentLinkSession(h.ctx, in)
			switch {
			case tc.noOutlet:
				require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
			case tc.wrongLink || tc.wrongOwner:
				require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)
			default:
				require.NoError(t, err)
				require.Equal(t, model.CanceledCheckoutSessionStatus, out.Session.Status)
			}
		})
	}
}
