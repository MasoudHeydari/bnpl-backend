//go:build e2e

package e2e_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
)

func TestE2E_ConfirmationStatus_NotStartedBeforeConfirm(t *testing.T) {
	resetDatabase(t)

	externalCustomerID := newExternalCustomer(t)
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: externalCustomerID})
	seed := seedMerchantFundingCheckout(t, h, externalCustomerID)

	got, err := h.CheckoutSession.GetExternalConfirmationStatus(h.ctx, checkoutsessionuc.GetExternalConfirmationStatusInput{
		Token: seed.Session.PublicToken,
	})
	require.NoError(t, err)
	require.Equal(t, model.OpenCheckoutSessionStatus, got.Status)
	require.Equal(t, checkoutsessionuc.ConfirmationStatusNotStarted, got.ConfirmationStatus)
	require.Equal(t, checkoutsessionuc.ConfirmationNextActionStartConfirm, got.NextAction)
	require.Equal(t, seed.Session.PublicToken, got.Token)
}

func TestE2E_ConfirmationStatus_RejectsMalformedAndUnknownToken(t *testing.T) {
	resetDatabase(t)

	externalCustomerID := newExternalCustomer(t)
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: externalCustomerID})

	_, err := h.CheckoutSession.GetExternalConfirmationStatus(h.ctx, checkoutsessionuc.GetExternalConfirmationStatusInput{
		Token: "not-a-token",
	})
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument))

	unknown, parseErr := model.ParseCheckoutSessionToken(
		"cs_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	)
	require.NoError(t, parseErr)

	_, err = h.CheckoutSession.GetExternalConfirmationStatus(h.ctx, checkoutsessionuc.GetExternalConfirmationStatusInput{
		Token: unknown,
	})
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound))
}

func TestE2E_ConfirmationStatus_InternalCheckoutNotFound(t *testing.T) {
	resetDatabase(t)

	externalCustomerID := newExternalCustomer(t)
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: externalCustomerID})
	seed := seedMerchantFundingCheckout(t, h, externalCustomerID)

	_, err := testDB.Exec(h.ctx, `
		UPDATE bnpl.checkout_sessions
		SET origin = $2
		WHERE id = $1
	`, seed.Session.ID, model.InternalCheckoutSessionOrigin)
	require.NoError(t, err)

	_, err = h.CheckoutSession.GetExternalConfirmationStatus(h.ctx, checkoutsessionuc.GetExternalConfirmationStatusInput{
		Token: seed.Session.PublicToken,
	})
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound))
}

func TestE2E_ConfirmationStatus_CompletedAfterMerchantFundingAndMerchantVerification(t *testing.T) {
	resetDatabase(t)

	externalCustomerID := newExternalCustomer(t)
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: externalCustomerID})
	seed := seedMerchantFundingCheckout(t, h, externalCustomerID)

	out, err := h.CheckoutSession.Confirm(h.ctx, confirmInputForSeed(seed))
	require.NoError(t, err)
	require.Equal(t, model.VerifyPendingCheckoutSessionStatus, out.Session.Status)
	require.NotNil(t, out.Session.MerchantTerminalID)
	require.Nil(t, out.Session.MerchantVerifiedAt)

	beforeFCCalls := len(h.fc.callRecords())
	beforeOutbox := h.countIntegrationOutboxRows()
	statusInput := checkoutsessionuc.GetExternalConfirmationStatusInput{Token: seed.Session.PublicToken}

	awaiting, err := h.CheckoutSession.GetExternalConfirmationStatus(h.ctx, statusInput)
	require.NoError(t, err)
	require.Equal(t, model.VerifyPendingCheckoutSessionStatus, awaiting.Status)
	require.Equal(t, checkoutsessionuc.ConfirmationStatusAwaitingMerchant, awaiting.ConfirmationStatus)
	require.Equal(t, checkoutsessionuc.ConfirmationNextActionCompleteHostedReturn, awaiting.NextAction)
	require.Equal(t, beforeOutbox, h.countIntegrationOutboxRows())
	require.Equal(t, beforeFCCalls, len(h.fc.callRecords()))

	// Online recognition activates the contract, but the original authenticated
	// terminal must acknowledge the merchant order to complete the checkout.
	verified, err := h.CheckoutSession.VerifyByMerchant(h.ctx, checkoutsessionuc.VerifyByMerchantInput{
		CheckoutSessionToken: seed.Session.PublicToken,
		ExternalMerchantID:   seed.ExternalMerchantID,
		MerchantOutletID:     out.Session.MerchantOutletID,
		MerchantOrderID:      out.Session.MerchantOrderID,
		TerminalID:           *out.Session.MerchantTerminalID,
	})
	require.NoError(t, err)
	require.Equal(t, model.CompletedCheckoutSessionStatus, verified.Status)
	require.Equal(t, out.Session.MerchantOrderID, verified.MerchantOrderID)
	require.False(t, verified.VerifiedAt.IsZero())

	stored := h.querySession(seed.Session.ID)
	require.NotNil(t, stored.MerchantVerifiedTerminalID)
	require.Equal(t, *out.Session.MerchantTerminalID, *stored.MerchantVerifiedTerminalID)
	require.NotNil(t, stored.MerchantVerifiedAt)
	require.Equal(t, verified.VerifiedAt, stored.MerchantVerifiedAt.UTC())

	afterVerifyOutbox := h.countIntegrationOutboxRows()
	require.Equal(t, beforeOutbox+1, afterVerifyOutbox)
	got, err := h.CheckoutSession.GetExternalConfirmationStatus(h.ctx, statusInput)
	require.NoError(t, err)
	require.Equal(t, model.CompletedCheckoutSessionStatus, got.Status)
	require.Equal(t, checkoutsessionuc.ConfirmationStatusCompleted, got.ConfirmationStatus)
	require.Equal(t, checkoutsessionuc.ConfirmationNextActionShowSuccess, got.NextAction)

	// Repeated polling must not mutate durable state or call Financial Core.
	got2, err := h.CheckoutSession.GetExternalConfirmationStatus(h.ctx, statusInput)
	require.NoError(t, err)
	require.Equal(t, got, got2)
	require.Equal(t, afterVerifyOutbox, h.countIntegrationOutboxRows())
	require.Equal(t, beforeFCCalls, len(h.fc.callRecords()))
}

func TestE2E_ConfirmationStatus_PaymentActionRequiredWithoutURL(t *testing.T) {
	resetDatabase(t)

	externalCustomerID := newExternalCustomer(t)
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: externalCustomerID})
	seed := seedInitialPaymentCheckout(t, h, externalCustomerID)

	out, err := h.CheckoutSession.Confirm(h.ctx, confirmInputForSeed(seed))
	require.NoError(t, err)
	require.True(t, out.PaymentRequired)
	require.NotNil(t, out.Session.ContractID)

	got, err := h.CheckoutSession.GetExternalConfirmationStatus(h.ctx, checkoutsessionuc.GetExternalConfirmationStatusInput{
		Token: seed.Session.PublicToken,
	})
	require.NoError(t, err)
	require.Equal(t, checkoutsessionuc.ConfirmationStatusPaymentActionRequired, got.ConfirmationStatus)
	require.Equal(t, checkoutsessionuc.ConfirmationNextActionResumePayment, got.NextAction)
	require.Equal(t, seed.Session.PublicToken, got.Token)
}

func TestE2E_ConfirmationStatus_RetryAvailableAfterTerminalFailure(t *testing.T) {
	resetDatabase(t)

	externalCustomerID := newExternalCustomer(t)
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: externalCustomerID})
	seed := seedInitialPaymentCheckout(t, h, externalCustomerID)

	out, err := h.CheckoutSession.Confirm(h.ctx, confirmInputForSeed(seed))
	require.NoError(t, err)

	attempt := h.queryCheckoutPaymentAttempt(*out.Session.ContractID)
	contractRow := h.queryContractBySession(out.Session)
	failure := h.buildCheckoutPaymentFailureProcessInput(attempt, contractRow, "fc-event-status-retry")
	h.processPaymentResult(failure)

	got, err := h.CheckoutSession.GetExternalConfirmationStatus(h.ctx, checkoutsessionuc.GetExternalConfirmationStatusInput{
		Token: seed.Session.PublicToken,
	})
	require.NoError(t, err)
	require.Equal(t, model.OpenCheckoutSessionStatus, got.Status)
	require.Equal(t, checkoutsessionuc.ConfirmationStatusRetryAvailable, got.ConfirmationStatus)
	require.Equal(t, checkoutsessionuc.ConfirmationNextActionRetryPayment, got.NextAction)
}
