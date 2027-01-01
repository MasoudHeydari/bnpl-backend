package checkoutsessionuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// SelectPaymentLinkSelectionInput records credit-kind selection for a
// payment-link checkout owned by the authenticated customer.
type SelectPaymentLinkSelectionInput struct {
	Token                        model.CheckoutSessionToken
	ExternalCustomerID           model.ExternalCustomerID
	PaymentLinkID                model.MerchantPaymentLinkID
	CreditKind                   model.CreditKind
	ExpectedEvaluationGeneration int
}

// SelectPaymentLinkSelection records SelectedCreditKind and prepares the Offer
// without OTP.
func (uc *UseCase) SelectPaymentLinkSelection(
	ctx context.Context,
	input SelectPaymentLinkSelectionInput,
) (SelectSelectionOutput, error) {
	const op = "checkoutsessionuc.UseCase.SelectPaymentLinkSelection"

	if err := validateCheckoutSessionToken(input.Token); err != nil {
		return SelectSelectionOutput{}, err
	}

	if input.ExternalCustomerID.IsZero() {
		return SelectSelectionOutput{}, externalCustomerIDRequiredError()
	}

	if !input.CreditKind.IsValid() {
		return SelectSelectionOutput{}, validationError("INVALID", "credit_kind", "error.credit_kind_invalid")
	}

	if input.ExpectedEvaluationGeneration < 1 {
		return SelectSelectionOutput{}, validationError(
			"REQUIRED",
			"expected_evaluation_generation",
			"error.expected_evaluation_generation_required",
		)
	}

	session, err := uc.selectPaymentLinkCreditKind(ctx, input)
	if err != nil {
		return SelectSelectionOutput{}, err
	}

	prepared, offer, prepErr := uc.prepareOfferForBoundSession(ctx, session, input.ExternalCustomerID)
	if prepErr != nil {
		return SelectSelectionOutput{}, prepErr
	}

	if prepared.DecisionID == nil || prepared.DecisionID.IsZero() {
		if offer.Outcome == DeniedOfferOutcome {
			return SelectSelectionOutput{
				Session:              prepared,
				EvaluationGeneration: prepared.EvaluationGeneration,
				Offer:                offer,
			}, nil
		}

		return SelectSelectionOutput{}, checkoutOfferNotReadyError(
			fmt.Errorf("%s: selection did not produce a financing decision", op),
		)
	}

	if offer.Outcome == ApprovedOfferOutcome {
		uc.observer.OfferPrepared(ctx, prepared.ID, *prepared.DecisionID)
	}

	return SelectSelectionOutput{
		Session:              prepared,
		EvaluationGeneration: prepared.EvaluationGeneration,
		Offer:                offer,
	}, nil
}
