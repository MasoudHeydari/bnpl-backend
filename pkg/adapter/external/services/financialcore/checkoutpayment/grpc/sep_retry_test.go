package grpc

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	financialcommonv1 "github.com/parstis/bnpl-backend/gen/proto/financial/common/v1"
	paymentv1 "github.com/parstis/bnpl-backend/gen/proto/financial/payment/v1"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestSepRetryDistinctV10RPCWireContract(t *testing.T) {
	t.Parallel()

	intent, attempt, admissionID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	operationID := uuid.New()
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	version := int64(1)
	command := extcheckoutpayment.AdmitSepRetryInput{
		SourceType: "bnpl_contract", SourceID: uuid.NewString(), SourceVersion: &version,
		PreviousPaymentIntentID: intent, PreviousPaymentAttemptID: attempt,
		Consent: model.SepRetryConsent{
			OperationID: operationID, Mode: model.SepRetryUnresolvedAfterWindow,
			DisclosureVersion: "sep-unknown-after-window-v1", Confirmed: true,
			EvidenceSHA256: strings.Repeat("a", 64),
		},
	}
	server := &capturingCheckoutPaymentServer{
		admissionResp: &paymentv1.SepRetryAdmission{
			AdmissionId: admissionID, PreviousPaymentAttemptId: attempt, AcceptedAt: timestamppb.New(now),
			Status:    paymentv1.SepRetryAdmissionStatus_SEP_RETRY_ADMISSION_STATUS_RECORDED_UNCONSUMED,
			RetryMode: paymentv1.SepRetryMode_SEP_RETRY_MODE_UNRESOLVED_AFTER_WINDOW,
		},
	}
	client := startCheckoutPaymentBufconn(t, server)
	ctx := withTestCorrelation(context.Background())
	grant, err := client.AdmitSepRetry(ctx, command)
	require.NoError(t, err)
	require.Equal(t, admissionID, grant.ID)
	require.Equal(t, model.SepRetryRecordedUnconsumed, grant.Status)
	require.Equal(t, operationID.String(), server.lastAdmissionReq.GetOperationId())
	require.Equal(t, command.SourceID, server.lastAdmissionReq.GetSource().GetId())
	require.Equal(t, intent, server.lastAdmissionReq.GetPreviousPaymentIntentId())
	require.Equal(t, attempt, server.lastAdmissionReq.GetPreviousPaymentAttemptId())
	require.True(t, server.lastAdmissionReq.GetCustomerConfirmedRetry())
	require.Equal(t, command.Consent.EvidenceSHA256, server.lastAdmissionReq.GetConsentEvidenceSha256())
	require.Equal(t, command.Consent.DisclosureVersion, server.lastAdmissionReq.GetDisclosureVersion())

	checkout := validCreateCheckoutPaymentInput()
	checkout.SourceType, checkout.SourceID, checkout.SourceVersion = command.SourceType, command.SourceID, command.SourceVersion
	checkout.ProviderCode = "sep"
	replacement := extcheckoutpayment.CreateSepReplacementCheckoutInput{
		Checkout: checkout, PreviousPaymentIntentID: intent, AdmissionID: grant.ID, Mode: command.Consent.Mode,
	}
	newIntent, newAttempt, newSession := uuid.NewString(), uuid.NewString(), uuid.NewString()
	server.replacementResp = &paymentv1.CreateCheckoutPaymentResponse{
		InvoiceId: uuid.NewString(), PaymentIntentId: newIntent, PaymentAttemptId: newAttempt, PaymentSessionId: newSession,
		Status:        paymentv1.CheckoutPaymentStatus_CHECKOUT_PAYMENT_STATUS_REQUIRES_CUSTOMER_ACTION,
		PaymentAmount: &financialcommonv1.Money{AmountMinor: checkout.AmountMinor, Currency: checkout.Currency},
		ExpiresAt:     timestamppb.New(now.Add(time.Minute)), PaymentLink: "https://fc.example/sep",
	}
	out, err := client.CreateSepReplacementCheckout(ctx, replacement)
	require.NoError(t, err)
	require.Equal(t, newIntent, out.PaymentIntentID)
	require.Equal(t, newAttempt, out.PaymentAttemptID)
	require.Equal(t, newSession, out.PaymentSessionID)
	require.Equal(t, admissionID, server.lastReplacementReq.GetAdmissionId())
	require.Equal(t, intent, server.lastReplacementReq.GetPreviousPaymentIntentId())
	require.Equal(t, checkout.IdempotencyKey, server.lastReplacementReq.GetCheckout().GetIdempotencyKey())
	require.Equal(t, checkout.CollectionObligationID, server.lastReplacementReq.GetCheckout().GetTarget().GetCollectionObligation().GetCollectionObligationId())
	require.Equal(t, "sep", server.lastReplacementReq.GetCheckout().GetProviderCode())
	require.Zero(t, server.createCalls, "replacement cannot use ordinary CreateCheckoutPayment")

	// The same grant can later be observed as consumed with historical exact
	// handles; observing this evidence does not call Create again.
	server.admissionResp.Status = paymentv1.SepRetryAdmissionStatus_SEP_RETRY_ADMISSION_STATUS_CONSUMED
	server.admissionResp.ReplacementPaymentIntentId, server.admissionResp.ReplacementPaymentAttemptId = &newIntent, &newAttempt
	consumed, err := client.AdmitSepRetry(ctx, command)
	require.NoError(t, err)
	require.Equal(t, model.SepRetryConsumed, consumed.Status)
	require.Equal(t, newIntent, *consumed.ReplacementPaymentIntentID)
	require.Equal(t, newAttempt, *consumed.ReplacementPaymentAttemptID)
}

func TestSepRetryAdmitStructuredErrorAndInvalidLocalConsent(t *testing.T) {
	t.Parallel()

	previousIntent, previousAttempt := uuid.NewString(), uuid.NewString()
	command := extcheckoutpayment.AdmitSepRetryInput{
		SourceType: "bnpl_contract", SourceID: uuid.NewString(),
		PreviousPaymentIntentID: previousIntent, PreviousPaymentAttemptID: previousAttempt,
		Consent: model.SepRetryConsent{
			OperationID: uuid.New(), Mode: model.SepRetryNeverDispatched,
			DisclosureVersion: "sep-never-dispatched-v1", EvidenceSHA256: strings.Repeat("a", 64),
		},
	}
	server := &capturingCheckoutPaymentServer{}
	client := startCheckoutPaymentBufconn(t, server)
	ctx := withTestCorrelation(context.Background())
	_, err := client.AdmitSepRetry(ctx, command)
	require.Error(t, err)
	require.Nil(t, server.lastAdmissionReq)

	command.Consent.Confirmed = true
	st, err := status.New(codes.FailedPrecondition, "generic rejection").WithDetails(&errdetails.ErrorInfo{
		Domain: "financial", Reason: string(extcheckoutpayment.SepRetryNotEligible),
	})
	require.NoError(t, err)
	server.admissionErr = st.Err()
	_, err = client.AdmitSepRetry(ctx, command)
	var classified *extcheckoutpayment.ClassifiedFailure
	require.ErrorAs(t, err, &classified)
	require.Equal(t, extcheckoutpayment.FailureClassPermanentFailedPrecondition, classified.Class)
	require.Equal(t, extcheckoutpayment.SepRetryNotEligible, classified.SepRetryReason)

	// Free text mentioning the reason is not structured reason evidence.
	server.admissionErr = status.Error(codes.FailedPrecondition, string(extcheckoutpayment.SepRetryNotEligible))
	_, err = client.AdmitSepRetry(ctx, command)
	require.ErrorAs(t, err, &classified)
	require.Empty(t, classified.SepRetryReason)
}
