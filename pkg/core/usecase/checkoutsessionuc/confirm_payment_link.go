package checkoutsessionuc

import (
	"context"
	"errors"

	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ConfirmPaymentLinkInput confirms a payment-link checkout without OTP.
type ConfirmPaymentLinkInput struct {
	Token                model.CheckoutSessionToken
	ExternalCustomerID   model.ExternalCustomerID
	PaymentLinkID        model.MerchantPaymentLinkID
	EvaluationGeneration int
	TenantID             model.TenantID
	ContextID            model.ContextID
	IdempotencyKey       string
	SepRetry             *commandreceipt.CheckoutSepRetrySelection
}

// ConfirmPaymentLink confirms financing for a payment-link session using the
// internal Confirm path (no checkout OTP).
func (uc *UseCase) ConfirmPaymentLink(
	ctx context.Context,
	input ConfirmPaymentLinkInput,
) (ConfirmOutput, error) {
	const op = "checkoutsessionuc.UseCase.ConfirmPaymentLink"

	session, _, err := uc.loadOwnedPaymentLinkSession(
		ctx,
		input.Token,
		input.ExternalCustomerID,
		input.PaymentLinkID,
		op,
	)
	if err != nil {
		return ConfirmOutput{}, err
	}

	if session.Status == model.OpenCheckoutSessionStatus && session.ContractID == nil {
		if err := uc.checkPaymentLinkSnapshot(ctx, session); err != nil {
			if errors.Is(err, merchantadmission.ErrDenied) {
				return ConfirmOutput{}, newCheckoutNotAllowedError(err)
			}

			return ConfirmOutput{}, err
		}
	}

	return uc.Confirm(ctx, ConfirmInput{
		CheckoutSessionID:    session.ID,
		ExternalCustomerID:   input.ExternalCustomerID,
		TenantID:             input.TenantID,
		ContextID:            input.ContextID,
		EvaluationGeneration: input.EvaluationGeneration,
		IdempotencyKey:       input.IdempotencyKey,
		SepRetry:             input.SepRetry,
		initialOnly:          session.ContractID == nil,
	})
}
