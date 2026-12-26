package checkoutsessionuc

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// When the pre-Tx peek classifies the request as replay (active attempt) but the
// write Tx discovers it must originate, CreatePartner must admit before insert.
func TestCreatePartner_StalePeekRequiresAdmissionBeforeNewCreate(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(0, 2)

	profile := model.MerchantProfile{
		ID:                 h.merchantPID,
		ExternalMerchantID: h.merchantID,
		Status:             model.ActiveMerchantStatus,
		Jurisdiction:       model.IRJurisdiction,
	}
	// Peek + two create Tx attempts (admission miss then admitted retry).
	h.merchantCQ.EXPECT().GetByMerchantID(h.ctx, h.merchantID).Return(profile, nil).Once()
	h.merchantTx.EXPECT().GetByMerchantID(h.ctx, h.merchantID).Return(profile, nil).Twice()

	// Peek sees an active attempt → skip up-front admission.
	staleActive := h.session(func(s *model.CheckoutSession) {
		s.IdempotencyKey = testAttemptKey
	})
	h.peekSessionByKey = &staleActive

	previous := h.session(
		withStatus(model.CanceledCheckoutSessionStatus),
		func(s *model.CheckoutSession) { s.IdempotencyKey = "attempt-0" },
	)

	// First Tx: key gone, prior order terminal → would originate without admission.
	h.sessionTx.EXPECT().
		LockByMerchantIdempotencyKey(h.ctx, h.merchantPID, testAttemptKey).
		Return(model.CheckoutSession{}, cerr.ResourceNotFound(errors.New("no attempt for key"))).Once()
	h.sessionTx.EXPECT().
		LockByMerchantOrderID(h.ctx, h.merchantPID, testMerchantOrderID).
		Return(previous, nil).Once()

	// Retry after admission.
	h.sessionTx.EXPECT().
		LockByMerchantIdempotencyKey(h.ctx, h.merchantPID, testAttemptKey).
		Return(model.CheckoutSession{}, cerr.ResourceNotFound(errors.New("no attempt for key"))).Once()
	h.sessionTx.EXPECT().
		LockByMerchantOrderID(h.ctx, h.merchantPID, testMerchantOrderID).
		Return(previous, nil).Once()

	created := h.expectNewAttemptCreated()
	unbound := created
	bound := created
	bound.CustomerID = &h.customerID
	h.expectPartnerCreateCustomerBind(unbound, bound)

	output, err := h.uc.CreatePartner(h.ctx, h.partnerRequest())
	require.NoError(t, err)
	require.Equal(t, CreateResultCreated, output.Result)
	require.Equal(t, created.ID, output.Session.ID)
}
