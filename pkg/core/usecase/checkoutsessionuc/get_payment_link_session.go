package checkoutsessionuc

import (
	"context"
	"errors"

	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/paymentview"
)

// GetPaymentLinkSessionInput reads a payment-link checkout for the JWT customer.
type GetPaymentLinkSessionInput struct {
	Token              model.CheckoutSessionToken
	ExternalCustomerID model.ExternalCustomerID
	PaymentLinkID      model.MerchantPaymentLinkID
}

// GetPaymentLinkSessionOutput is the customer projection for a payment-link checkout.
type GetPaymentLinkSessionOutput struct {
	Receipt       *model.PointPurchaseReceipt
	PointPlan     model.PointActivationPlanSelection
	Session       model.CheckoutSession
	CreditOptions []CreditOption
	Offer         *Offer
	// NewCommitmentAllowed is provisional local source availability, not financial approval.
	NewCommitmentAllowed bool
	// RetryPaymentAvailable refers only to the same linked contract and a resolved terminal payment.
	RetryPaymentAvailable bool
	SepRetryPredecessor   *model.PaymentAttemptID
	ReplacementCreated    bool
	Payment               *paymentview.View
	// PaymentActionAttemptID is internal; it fences a Point Confirm response against current state.
	PaymentActionAttemptID *model.PaymentAttemptID
	// PointConfirmationObservation carries the first server observation during
	// Point confirmation classification. It is not a public DTO field.
	PointConfirmationObservation *PointConfirmationObservation
}

// GetPaymentLinkSession returns session state, credit options, and any prepared
// offer for an authenticated customer. No OTP is involved.
func (uc *UseCase) GetPaymentLinkSession(
	ctx context.Context,
	input GetPaymentLinkSessionInput,
) (GetPaymentLinkSessionOutput, error) {
	const op = "checkoutsessionuc.UseCase.GetPaymentLinkSession"

	if err := validateCheckoutSessionToken(input.Token); err != nil {
		return GetPaymentLinkSessionOutput{}, err
	}

	if input.ExternalCustomerID.IsZero() {
		return GetPaymentLinkSessionOutput{}, externalCustomerIDRequiredError()
	}

	session, _, err := uc.loadOwnedPaymentLinkSession(
		ctx,
		input.Token,
		input.ExternalCustomerID,
		input.PaymentLinkID,
		op,
	)
	if err != nil {
		return GetPaymentLinkSessionOutput{}, err
	}

	output := GetPaymentLinkSessionOutput{Session: session}
	now := uc.clock.Now().UTC()
	output.Session.Status = projectedCheckoutStatus(session, now)

	if output.Session.Status == model.OpenCheckoutSessionStatus && session.ContractID == nil {
		sourceErr := uc.checkPaymentLinkSnapshot(ctx, session)
		if sourceErr != nil && !errors.Is(sourceErr, merchantadmission.ErrDenied) {
			return GetPaymentLinkSessionOutput{}, sourceErr
		}

		if sourceErr == nil {
			output.NewCommitmentAllowed = true
			output, err = uc.withPaymentLinkCreditOptions(ctx, output, input.ExternalCustomerID)
			if err != nil {
				return GetPaymentLinkSessionOutput{}, err
			}
		}
	}

	paymentActionAllowed := output.Session.Status == model.OpenCheckoutSessionStatus || output.Session.Status == model.ProcessingCheckoutSessionStatus
	if (paymentActionAllowed || output.Session.Status == model.CompletedCheckoutSessionStatus) && session.ContractID != nil {
		contract, attempt, paymentRequired, loadErr := uc.loadCheckoutPaymentContext(ctx, session)
		if loadErr != nil {
			return GetPaymentLinkSessionOutput{}, loadErr
		}

		if paymentRequired && attempt != nil {
			output.ReplacementCreated = checkoutSepReplacementCreated(*attempt)
			output.Payment = paymentview.Checkout(contract.ID, *attempt)
			if paymentActionAllowed && model.CheckoutSEPPredecessorHasUnresolvedEvidence(*attempt) {
				sourceErr := uc.checkPaymentLinkSnapshot(ctx, session)
				if sourceErr != nil && !errors.Is(sourceErr, merchantadmission.ErrDenied) {
					return GetPaymentLinkSessionOutput{}, sourceErr
				}
				if sourceErr == nil {
					output.SepRetryPredecessor, err = uc.checkoutSepDisclosureCandidate(ctx, contract, *attempt, now)
					if err != nil {
						return GetPaymentLinkSessionOutput{}, err
					}
				}
			}
		}

		if output.Session.Status == model.OpenCheckoutSessionStatus && paymentRequired && attempt != nil && resolvedCheckoutPaymentFailure(*attempt) && contract.AllowsCheckoutPaymentInitiationAt(now) {
			sourceErr := uc.checkPaymentLinkSnapshot(ctx, session)
			if sourceErr != nil && !errors.Is(sourceErr, merchantadmission.ErrDenied) {
				return GetPaymentLinkSessionOutput{}, sourceErr
			}

			output.RetryPaymentAvailable = sourceErr == nil
		}
	}

	if session.SelectedCreditKind == "" ||
		session.DecisionID == nil ||
		session.DecisionID.IsZero() {
		return output, nil
	}

	offer, projectErr := uc.projectPersistedOffer(ctx, session)
	if projectErr != nil {
		return GetPaymentLinkSessionOutput{}, projectErr
	}

	offer.AvailableCreditMinor = 0
	offer.ExposeAvailableCredit = false
	output.Offer = &offer

	return output, nil
}
