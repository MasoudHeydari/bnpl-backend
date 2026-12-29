package checkoutsessionuc

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// CreateFromPaymentLinkInput creates an internal checkout from a usable payment
// link for an authenticated BNPL customer (verified JWT subject).
type CreateFromPaymentLinkInput struct {
	// Link is the already-resolved usable payment-link version. PurchaseChannel
	// must be payment_link; the use case freezes it onto the session.
	Link model.MerchantPaymentLink

	// RequestedAmountMinor is the customer-entered checkout amount.
	RequestedAmountMinor uint64

	// Currency is the checkout currency.
	Currency    model.Currency
	Description string

	// IdempotencyKey scopes create/replay to this customer and logical link root.
	// Retrying through a different source version conflicts; it never rebinds.
	IdempotencyKey string

	// ExternalSubjectID is the Identity subject from x-auth-subject-id.
	ExternalSubjectID model.ExternalSubjectID
}

// CreateFromPaymentLinkOutput returns the bound internal checkout session.
type CreateFromPaymentLinkOutput struct {
	Session model.CheckoutSession
	Result  CreateResult
}

// CreateFromPaymentLink creates or replays an internal checkout session for a
// payment-link purchase. The trusted purchase_channel is frozen as payment_link
// from the resolved link. No OTP, merchant phone, or terminal is involved.
func (uc *UseCase) CreateFromPaymentLink(
	ctx context.Context,
	input CreateFromPaymentLinkInput,
) (CreateFromPaymentLinkOutput, error) {
	const op = "checkoutsessionuc.UseCase.CreateFromPaymentLink"
	if input.Description != "" {
		return CreateFromPaymentLinkOutput{}, cerr.InvalidArgument(model.ErrInvalidPointPurchaseDescription)
	}

	input.IdempotencyKey = strings.TrimSpace(input.IdempotencyKey)
	err := input.validate()
	if err != nil {
		return CreateFromPaymentLinkOutput{}, err
	}

	if !input.Link.IsAcceptableAt(uc.clock.Now().UTC()) {
		return CreateFromPaymentLinkOutput{}, cerr.ResourceNotFound(
			fmt.Errorf("%s: payment link is not usable", op),
		)
	}

	resolved, err := uc.resolvePaymentLinkCustomer(ctx, input.ExternalSubjectID)
	if err != nil {
		return CreateFromPaymentLinkOutput{}, err
	}

	// First check for an exact replay without calling Merchant Reference.
	// A new checkout needs evidence from outside the write transaction.
	output, err := uc.createOrReplayPaymentLink(ctx, input, resolved, nil)
	if !errors.Is(err, errPaymentLinkCreateAdmissionRequired) {
		return output, err
	}

	evidence, admissionErr := uc.paymentLinkAdmission.Preflight(ctx, input.Link)
	if admissionErr != nil {
		// A concurrent admitted caller may have committed during preflight.
		// Recheck only for a winner; this path still cannot originate.
		output, err = uc.createOrReplayPaymentLink(ctx, input, resolved, nil)
		if errors.Is(err, errPaymentLinkCreateAdmissionRequired) {
			return CreateFromPaymentLinkOutput{}, admissionErr
		}

		return output, err
	}

	return uc.createOrReplayPaymentLink(ctx, input, resolved, &evidence)
}
