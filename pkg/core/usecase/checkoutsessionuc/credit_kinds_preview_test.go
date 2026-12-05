package checkoutsessionuc

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	checkoutcatalog "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/catalog"
	checkoutv2 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v2"
	"github.com/parstis/bnpl-backend/test/support/managedpolicyfixture"
)

func TestCreatePartner_ThreeInstallmentAssignment_SurfacesPayIn3Preview(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(0, 3)
	h.expectActiveMerchant()
	h.expectKeyNotFound()

	previous := h.session(
		withStatus(model.ExpiredCheckoutSessionStatus),
		func(s *model.CheckoutSession) { s.IdempotencyKey = "attempt-0" },
	)
	h.sessionTx.EXPECT().
		LockByMerchantOrderID(h.ctx, h.merchantPID, testMerchantOrderID).
		Return(previous, nil).Once()

	created := h.expectNewAttemptCreated()
	unbound := created
	bound := created
	bound.CustomerID = &h.customerID
	h.expectPartnerCreateCustomerBind(unbound, bound)

	// Replace the harness default (compiled v1 terms) with checkout v2 (three-installment) terms
	// as the explicitly seeded current policy.
	v2 := checkoutv2.New()
	registry, err := checkoutcatalog.NewRegistry()
	require.NoError(t, err)

	monthly, err := registry.ForCreditKind(model.PayNextMonthCreditKind)
	require.NoError(t, err)

	require.NoError(t, h.uc.WithManagedPolicies(managedpolicyfixture.NewRuntime(
		t,
		h.uc.clock,
		managedpolicyfixture.WithCheckoutPolicy(v2),
		managedpolicyfixture.WithCheckoutPolicy(monthly),
	)))

	output, err := h.uc.CreatePartner(h.ctx, h.partnerRequest())
	require.NoError(t, err)
	require.Len(t, output.CreditKinds, 2)

	byKind := map[model.CreditKind]CreditKindPreview{}
	for _, preview := range output.CreditKinds {
		byKind[preview.Kind] = preview
	}

	installments := byKind[model.PayInInstallmentsCreditKind]
	require.Equal(t, model.PayIn3RepaymentPlan, installments.RepaymentPlan)
	require.Equal(t, 3, installments.InstallmentCount)
	// No credit account is provisioned in the harness, so availability stays false.
	require.False(t, installments.Available)
	require.NotNil(t, installments.Reason)
	require.Equal(t, "CREDIT_NOT_ASSIGNED", installments.Reason.Code)
}
