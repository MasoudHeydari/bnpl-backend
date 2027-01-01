package grpc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/status"

	financialcommonv1 "github.com/parstis/bnpl-backend/gen/proto/financial/common/v1"
	paymentv1 "github.com/parstis/bnpl-backend/gen/proto/financial/payment/v1"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// AdmitSepRetry calls the official FC admission RPC with the exact persisted
// operation and consent. It never equates the grant to financial resolution.
func (c *Client) AdmitSepRetry(ctx context.Context, input extcheckoutpayment.AdmitSepRetryInput) (model.SepRetryAdmission, error) {
	const op = "grpc.Client.AdmitSepRetry"

	if err := input.Validate(); err != nil {
		return model.SepRetryAdmission{}, cerr.InvalidArgument(err)
	}

	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	callCtx, err := withOutboundCorrelationMetadata(callCtx)
	if err != nil {
		return model.SepRetryAdmission{}, fmt.Errorf("%s: %w", op, err)
	}

	request := SepRetryAdmissionRequest(input)
	var response *paymentv1.SepRetryAdmission
	err = c.breaker.Execute(callCtx, "external.financial_core.checkout_payment.admit_sep_retry", func(ctx context.Context) error {
		var callErr error
		response, callErr = c.client.AdmitSepRetry(ctx, request)
		return callErr
	})
	if err != nil {
		return model.SepRetryAdmission{}, MapSepRetryDependencyError(c.logger, op, err)
	}

	admission, err := mapSepRetryAdmission(response)
	if err != nil {
		return model.SepRetryAdmission{}, extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassAmbiguous, err)
	}

	if err := admission.Validate(input.PreviousPaymentIntentID, input.PreviousPaymentAttemptID, input.Consent.Mode); err != nil {
		return model.SepRetryAdmission{}, extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassAmbiguous,
			fmt.Errorf("%s: admission does not match command: %w", op, err))
	}

	return admission, nil
}

// CreateSepReplacementCheckout calls the distinct V10 replacement RPC, not the
// ordinary CreateCheckoutPayment endpoint.
func (c *Client) CreateSepReplacementCheckout(
	ctx context.Context,
	input extcheckoutpayment.CreateSepReplacementCheckoutInput,
) (extcheckoutpayment.CreateCheckoutPaymentResult, error) {
	const op = "grpc.Client.CreateSepReplacementCheckout"

	if err := input.Validate(); err != nil {
		return extcheckoutpayment.CreateCheckoutPaymentResult{}, cerr.InvalidArgument(err)
	}

	normalized, err := normalizeCreateCheckoutPaymentInput(input.Checkout)
	if err != nil {
		return extcheckoutpayment.CreateCheckoutPaymentResult{}, err
	}

	input.Checkout = normalized
	callCtx, cancel := context.WithTimeout(ctx, 100*time.Second)
	defer cancel()
	callCtx, err = withOutboundCorrelationMetadata(callCtx)
	if err != nil {
		return extcheckoutpayment.CreateCheckoutPaymentResult{}, fmt.Errorf("%s: %w", op, err)
	}

	var response *paymentv1.CreateCheckoutPaymentResponse
	err = c.breaker.Execute(callCtx, "external.financial_core.checkout_payment.create_sep_replacement", func(ctx context.Context) error {
		var callErr error
		response, callErr = c.client.CreateSepReplacementCheckout(ctx, SepReplacementCheckoutRequest(input))
		return callErr
	})
	if err != nil {
		return extcheckoutpayment.CreateCheckoutPaymentResult{}, MapSepRetryDependencyError(c.logger, op, err)
	}

	result, err := mapCreateCheckoutPaymentResponse(response)
	if err != nil {
		return extcheckoutpayment.CreateCheckoutPaymentResult{}, extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassAmbiguous, err)
	}

	if result.PaymentIntentID == "" || result.PaymentIntentID == input.PreviousPaymentIntentID ||
		result.PaymentAttemptID == "" || result.PaymentSessionID == "" ||
		result.AmountMinor != input.Checkout.AmountMinor || result.Currency != input.Checkout.Currency {
		return extcheckoutpayment.CreateCheckoutPaymentResult{}, extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassAmbiguous,
			fmt.Errorf("%s: replacement identity or economics are invalid", op))
	}

	return result, nil
}

// SepRetryAdmissionRequest encodes the exact command for gRPC and development
// fixture matching. Callers validate the input before invoking the RPC.
func SepRetryAdmissionRequest(input extcheckoutpayment.AdmitSepRetryInput) *paymentv1.AdmitSepRetryRequest {
	return &paymentv1.AdmitSepRetryRequest{
		Source: &financialcommonv1.BusinessSourceReference{
			Type: input.SourceType, Id: input.SourceID, Version: input.SourceVersion,
		},
		PreviousPaymentIntentId:  input.PreviousPaymentIntentID,
		PreviousPaymentAttemptId: input.PreviousPaymentAttemptID,
		OperationId:              input.Consent.OperationID.String(),
		ConsentEvidenceSha256:    input.Consent.EvidenceSHA256,
		CustomerConfirmedRetry:   input.Consent.Confirmed,
		RetryMode:                wireSepRetryMode(input.Consent.Mode), DisclosureVersion: input.Consent.DisclosureVersion,
	}
}

// SepReplacementCheckoutRequest encodes the exact original economic checkout
// plus the separate admission identity; no fallback provider is used.
func SepReplacementCheckoutRequest(input extcheckoutpayment.CreateSepReplacementCheckoutInput) *paymentv1.CreateSepReplacementCheckoutRequest {
	return &paymentv1.CreateSepReplacementCheckoutRequest{
		Checkout:                CheckoutPaymentRequest(input.Checkout, ""),
		PreviousPaymentIntentId: input.PreviousPaymentIntentID, AdmissionId: input.AdmissionID,
		RetryMode: wireSepRetryMode(input.Mode),
	}
}

func wireSepRetryMode(mode model.SepRetryMode) paymentv1.SepRetryMode {
	switch mode {
	case model.SepRetryNeverDispatched:
		return paymentv1.SepRetryMode_SEP_RETRY_MODE_NEVER_DISPATCHED

	case model.SepRetryUnresolvedAfterWindow:
		return paymentv1.SepRetryMode_SEP_RETRY_MODE_UNRESOLVED_AFTER_WINDOW

	default:
		return paymentv1.SepRetryMode_SEP_RETRY_MODE_UNSPECIFIED
	}
}

// MapSepRetryDependencyError preserves the existing failure class plus a
// documented structured FC reason, for both real and fixture adapters.
func MapSepRetryDependencyError(logger log.Logger, op string, err error) error {
	mapped := MapFinancialCoreDependencyError(logger, op, err)
	var classified *extcheckoutpayment.ClassifiedFailure
	if !errors.As(mapped, &classified) {
		return mapped
	}

	st, ok := status.FromError(err)
	if !ok {
		return mapped
	}

	for _, detail := range st.Details() {
		info, ok := detail.(*errdetails.ErrorInfo)
		if !ok || info.GetDomain() != "financial" {
			continue
		}

		reason := extcheckoutpayment.SepRetryFailureReason(info.GetReason())
		if reason.IsValid() {
			if classified.SepRetryReason != "" && classified.SepRetryReason != reason {
				// Contradictory structured details are not a reliable reason.
				classified.SepRetryReason = ""
				return mapped
			}

			classified.SepRetryReason = reason
		}
	}

	return mapped
}
