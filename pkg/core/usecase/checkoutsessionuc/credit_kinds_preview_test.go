package checkoutsessionuc

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	checkoutcatalog "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/catalog"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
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

// differingCheckoutPreviewPolicy spies on the terms actually rendered by the
// preview; its terms deliberately differ from the compiled catalog.
type differingCheckoutPreviewPolicy struct {
	checkout.Policy
	terms checkout.Terms
}

func (p differingCheckoutPreviewPolicy) Terms() checkout.Terms { return p.terms }

func TestCreditKindsPreview_UsesResolvedFinancingPlanAndDoesNotFallback(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(1, 1)

	session := h.session(func(s *model.CheckoutSession) {
		s.PurchaseChannel = model.PaymentLinkPurchaseChannel
	})
	profile := h.customerProfile()
	profile.CreditOwnerID = model.CreditOwnerID(uuid.New())

	customerRepo := mock.NewCustomerProfile(t)
	customerQ := mock.NewCustomerProfileConnQueryer(t)
	customerRepo.EXPECT().Conn(h.conn).Return(customerQ).Once()
	customerQ.EXPECT().GetByID(h.ctx, profile.ID).Return(profile, nil).Once()
	h.uc.customerProfile = customerRepo

	installmentRepo := mock.NewInstallment(t)
	installmentQ := mock.NewInstallmentTxQueryer(t)
	installmentRepo.EXPECT().Tx(h.tx).Return(installmentQ).Once()
	h.uc.installment = installmentRepo
	installmentQ.EXPECT().ListDueUnpaidByCustomerID(h.ctx, profile.ID, h.now).
		Return(nil, nil).Once()
	installmentQ.EXPECT().HasDueUnpaidForCreditOwner(h.ctx, profile.ID, h.now).
		Return(false, nil).Once()

	accountRepo := mock.NewCreditAccount(t)
	accountQ := mock.NewCreditAccountProductTxQueryer(t)
	accountRepo.EXPECT().Tx(h.tx).Return(accountQ).Once()
	accountQ.EXPECT().GetByCustomerIDCurrencyAndKind(
		h.ctx,
		profile.ID,
		session.Currency,
		model.PayInInstallmentsCreditKind,
	).Return(model.CreditAccount{
		LimitAmountMinor: session.RequestedAmountMinor,
		Status:           model.ActiveCreditAccountStatus,
	}, nil).Once()
	h.uc.creditAccount = accountRepo

	compiled, err := h.uc.checkoutPolicies.Resolve(checkoutcatalog.DefaultRef())
	require.NoError(t, err)
	currentTerms := compiled.Terms()
	currentTerms.InstallmentCount = 3
	if compiled.Terms().InstallmentCount == 3 {
		currentTerms.InstallmentCount = 5
	}

	currentTerms.FinancingMode = checkout.FullFinancingOnly
	var kinds []model.CreditKind
	h.decisions.preview = func(input decisionuc.CheckoutFinancingPreviewInput) (checkout.Policy, error) {
		kinds = append(kinds, input.Kind)
		require.Equal(t, profile.CreditOwnerID, input.OwnerID)
		require.Equal(t, session.MerchantProfileID, input.MerchantID)
		require.Equal(t, session.Currency, input.Currency)
		require.Equal(t, session.RequestedAmountMinor, input.Amount)
		require.Equal(t, model.PaymentLinkPurchaseChannel, input.Channel)

		if input.Kind == model.PayNextMonthCreditKind {
			return nil, policymanagementuc.ErrNoEligibleCheckoutFinancingPlan
		}

		return differingCheckoutPreviewPolicy{Policy: compiled, terms: currentTerms}, nil
	}

	got, err := h.uc.buildCreditKindsPreview(h.ctx, session)
	require.NoError(t, err)
	require.Equal(t, previewCreditKinds, kinds)
	require.Len(t, got, 2)
	require.True(t, got[0].Available)
	require.Equal(t, currentTerms.InstallmentCount, got[0].InstallmentCount)
	require.False(t, got[1].Available)
	require.Zero(t, got[1].InstallmentCount)
	require.Equal(t, "POLICY_NOT_CONFIGURED", got[1].Reason.Code)
}
