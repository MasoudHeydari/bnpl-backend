package checkoutsessionuc

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// Hosted GET owns credit_options after customer bind. Partner Create must not
// return customer credit facts; those stay on the Hosted boundary.
func TestCreatePartner_DoesNotReturnCreditKindsPreview(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(0, 3)
	h.expectActiveMerchant()
	h.expectKeyNotFound()

	previous := h.session(
		withStatus(model.ExpiredCheckoutSessionStatus),
		func(s *model.CheckoutSession) { s.IdempotencyKey = "attempt-0" },
	)
	h.expectPartnerOrderLookup(previous)

	created := h.expectNewAttemptCreated()
	created.SelectedCreditKind = ""
	created.PreferredCreditKind = ""
	unbound := created
	bound := created
	bound.CustomerID = &h.customerID
	h.expectPartnerCreateCustomerBind(unbound, bound)

	output, err := h.uc.CreatePartner(h.ctx, h.partnerRequest())
	require.NoError(t, err)
	require.Equal(t, CreateResultCreated, output.Result)
	require.Equal(t, model.OpenCheckoutSessionStatus, output.Session.Status)
	// Partner Create response has no credit_kinds / Offer surface.
	require.Empty(t, h.decisions.calls)
}
