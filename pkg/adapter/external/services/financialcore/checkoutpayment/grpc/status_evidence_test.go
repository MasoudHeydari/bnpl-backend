package grpc

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	financialcommonv1 "github.com/parstis/bnpl-backend/gen/proto/financial/common/v1"
	paymentv1 "github.com/parstis/bnpl-backend/gen/proto/financial/payment/v1"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestGetPaymentStatusV10PreservesPresenceAndReceiptFirstEvidence(t *testing.T) {
	t.Parallel()

	intent, attempt := uuid.NewString(), uuid.NewString()
	oldIntent, oldAttempt, receiptID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	completed := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	response := &paymentv1.GetPaymentStatusResponse{
		PaymentIntentId: intent,
		Status:          paymentv1.CheckoutPaymentStatus_CHECKOUT_PAYMENT_STATUS_PROCESSING,
		PaymentAmount:   &financialcommonv1.Money{AmountMinor: 10000, Currency: "IRR"},
	}
	server := &capturingCheckoutPaymentServer{statusResp: response}
	client := startCheckoutPaymentBufconn(t, server)
	version := int64(1)
	input := extcheckoutpayment.GetPaymentStatusInput{
		SourceType: "bnpl_contract", SourceID: uuid.NewString(), SourceVersion: &version, PaymentIntentID: intent,
	}
	ctx := withTestCorrelation(context.Background())
	absent, err := client.GetPaymentStatus(ctx, input)
	require.NoError(t, err)
	require.Nil(t, absent.PaymentAttemptID)
	require.Nil(t, absent.AttemptFinality)
	require.Nil(t, absent.AttemptStatus)
	require.Nil(t, absent.RetryAllowed)
	require.Nil(t, absent.AttemptCompletedAt)
	require.Nil(t, absent.SuccessfulAttemptID)
	require.Nil(t, absent.SepRetryAdmission)
	require.Nil(t, absent.ReceiptFirstAccounting)
	require.Nil(t, server.lastStatusReq.PaymentAttemptId)

	// FC can account for a historical receipt against the stable debt while
	// the selected replacement remains processing. No statuses are rewritten.
	input.PaymentAttemptID = &attempt
	allowed := false
	response.PaymentAttemptId = &attempt
	response.AttemptFinality = paymentv1.CheckoutAttemptFinality_CHECKOUT_ATTEMPT_FINALITY_RECONCILIATION_REQUIRED.Enum()
	response.AttemptStatus = paymentv1.CheckoutAttemptStatus_CHECKOUT_ATTEMPT_STATUS_STARTED.Enum()
	response.RetryAllowed = &allowed
	response.AttemptCompletedAt = timestamppb.New(completed)
	response.SuccessfulAttemptId = &attempt
	response.SepRetryAdmission = &paymentv1.SepRetryAdmission{
		AdmissionId: uuid.NewString(), PreviousPaymentAttemptId: attempt,
		AcceptedAt: timestamppb.New(completed),
		RetryMode:  paymentv1.SepRetryMode_SEP_RETRY_MODE_UNRESOLVED_AFTER_WINDOW,
		Status:     paymentv1.SepRetryAdmissionStatus_SEP_RETRY_ADMISSION_STATUS_RECORDED_UNCONSUMED,
	}
	response.ReceiptFirstAccounting = &paymentv1.ReceiptFirstAccounting{
		ReceiptId: receiptID, AppliedPaymentIntentId: oldIntent, AppliedPaymentAttemptId: oldAttempt,
		AccountedAmount: &financialcommonv1.Money{AmountMinor: 10000, Currency: "IRR"},
		AccountedAt:     timestamppb.New(completed),
	}
	result, err := client.GetPaymentStatus(ctx, input)
	require.NoError(t, err)
	require.Equal(t, attempt, *server.lastStatusReq.PaymentAttemptId)
	require.Equal(t, input.SourceID, server.lastStatusReq.GetSource().GetId())
	require.Equal(t, intent, result.PaymentIntentID)
	require.Equal(t, extcheckoutpayment.ProcessingPaymentStatus, result.Status)
	require.Equal(t, attempt, *result.PaymentAttemptID)
	require.Equal(t, extcheckoutpayment.ReconciliationRequiredAttemptFinality, *result.AttemptFinality)
	require.Equal(t, extcheckoutpayment.StartedAttemptStatus, *result.AttemptStatus)
	require.NotNil(t, result.RetryAllowed)
	require.False(t, *result.RetryAllowed)
	require.True(t, completed.Equal(*result.AttemptCompletedAt))
	require.Equal(t, attempt, *result.SuccessfulAttemptID)
	require.Equal(t, model.SepRetryRecordedUnconsumed, result.SepRetryAdmission.Status)
	require.Equal(t, model.SepRetryUnresolvedAfterWindow, result.SepRetryAdmission.Mode)
	require.Equal(t, receiptID, result.ReceiptFirstAccounting.ReceiptID)
	require.Equal(t, oldIntent, result.ReceiptFirstAccounting.AppliedPaymentIntentID)
	require.Equal(t, oldAttempt, result.ReceiptFirstAccounting.AppliedPaymentAttemptID)
	require.EqualValues(t, 10000, result.ReceiptFirstAccounting.AmountMinor)
	require.Equal(t, model.IRRCurrency, result.ReceiptFirstAccounting.Currency)
	require.True(t, completed.Equal(result.ReceiptFirstAccounting.AccountedAt))

	// Receipt absence is independently represented; successful_attempt_id
	// does not get promoted to a primary accounting receipt.
	response.ReceiptFirstAccounting = nil
	noReceipt, err := client.GetPaymentStatus(ctx, input)
	require.NoError(t, err)
	require.NotNil(t, noReceipt.SuccessfulAttemptID)
	require.Nil(t, noReceipt.ReceiptFirstAccounting)
}

func TestGetPaymentStatusV10RejectsContradictoryOrMalformedEvidence(t *testing.T) {
	t.Parallel()

	intent, attempt, otherAttempt := uuid.NewString(), uuid.NewString(), uuid.NewString()
	response := &paymentv1.GetPaymentStatusResponse{
		PaymentIntentId:  intent,
		Status:           paymentv1.CheckoutPaymentStatus_CHECKOUT_PAYMENT_STATUS_PROCESSING,
		PaymentAmount:    &financialcommonv1.Money{AmountMinor: 10000, Currency: "IRR"},
		PaymentAttemptId: &otherAttempt,
	}
	server := &capturingCheckoutPaymentServer{statusResp: response}
	client := startCheckoutPaymentBufconn(t, server)
	input := extcheckoutpayment.GetPaymentStatusInput{
		SourceType: "bnpl_contract", SourceID: uuid.NewString(), PaymentIntentID: intent, PaymentAttemptID: &attempt,
	}
	ctx := withTestCorrelation(context.Background())
	_, err := client.GetPaymentStatus(ctx, input)
	require.Error(t, err)

	response.PaymentAttemptId = &attempt
	response.AttemptFinality = paymentv1.CheckoutAttemptFinality(999).Enum()
	_, err = client.GetPaymentStatus(ctx, input)
	require.Error(t, err)

	response.AttemptFinality = nil
	response.ReceiptFirstAccounting = &paymentv1.ReceiptFirstAccounting{
		ReceiptId: uuid.NewString(), AppliedPaymentIntentId: intent, AppliedPaymentAttemptId: attempt,
		AccountedAmount: &financialcommonv1.Money{AmountMinor: 10000, Currency: "IRR"},
	}
	_, err = client.GetPaymentStatus(ctx, input)
	require.Error(t, err)

	response.ReceiptFirstAccounting.AccountedAt = timestamppb.New(time.Now().UTC())
	response.ReceiptFirstAccounting.AccountedAmount.AmountMinor = 0
	_, err = client.GetPaymentStatus(ctx, input)
	require.Error(t, err)
}
