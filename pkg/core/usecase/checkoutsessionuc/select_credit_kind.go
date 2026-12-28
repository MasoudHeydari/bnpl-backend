package checkoutsessionuc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// SelectCreditKindInput is the Partner continuation that records an advisory
// PreferredCreditKind after the merchant-site selection UI. It never selects,
// evaluates, or prices a credit kind for the customer.
type SelectCreditKindInput struct {
	// Token is the public checkout session token returned by CreatePartner.
	Token model.CheckoutSessionToken
	// ExternalMerchantID must match the terminal-authenticated merchant.
	ExternalMerchantID model.ExternalMerchantID
	// MerchantOutletID is the authenticated terminal's outlet. Required so a
	// credential for Outlet A cannot set preference for Outlet B checkouts.
	MerchantOutletID model.MerchantOutletID
	// CreditKind is the merchant-communicated preference
	// (pay_in_installments or pay_next_month).
	CreditKind model.CreditKind
}

// SelectCreditKindOutput returns the session after the preference was stored.
// Preferrence never creates a Decision or Offer.
type SelectCreditKindOutput struct {
	Session model.CheckoutSession
}

// SelectCreditKind stores PreferredCreditKind via SetPreferredCreditKind.
//
// The API path remains PUT .../credit-kind for Partner stability. It never
// bumps evaluation_generation, clears a Decision, or prepares an Offer.
// After the customer has selected a kind, a later preference PUT is still
// stored but has no effect on evaluation.
func (uc *UseCase) SelectCreditKind(
	ctx context.Context,
	input SelectCreditKindInput,
) (SelectCreditKindOutput, error) {
	if err := input.validate(); err != nil {
		return SelectCreditKindOutput{}, err
	}

	if err := uc.assertPartnerOwnsOpenSession(
		ctx,
		input.Token,
		input.ExternalMerchantID,
		input.MerchantOutletID,
	); err != nil {
		return SelectCreditKindOutput{}, err
	}

	session, err := uc.setPartnerPreferredCreditKind(
		ctx,
		input.Token,
		input.ExternalMerchantID,
		input.MerchantOutletID,
		input.CreditKind,
	)
	if err != nil {
		return SelectCreditKindOutput{}, err
	}

	return SelectCreditKindOutput{Session: session}, nil
}
