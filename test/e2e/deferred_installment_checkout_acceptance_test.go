//go:build e2e

package e2e_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/calendar/jalali"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/test/support/financingplanfixture"
)

func TestE2E_DeferredInstallmentCheckout_RecognizesThreeUnpaidInstallmentsBeforeMerchantVerify(t *testing.T) {
	resetDatabase(t)

	externalCustomerID := newExternalCustomer(t)
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: externalCustomerID})
	seed := seedMerchantFundingCheckout(t, h, externalCustomerID)
	input := confirmInputForSeed(seed)

	// A failed recognition response must not be interpreted as a funded
	// contract or a successful customer payment.
	h.fc.setEntitlementTimeout()
	_, err := h.CheckoutSession.Confirm(h.ctx, input)
	require.Error(t, err)
	require.Zero(t, h.fc.committedEntitlementCount())
	require.Zero(t, h.fc.committedPaymentCount())
	pending := h.querySession(seed.Session.ID)
	require.Equal(t, model.ProcessingCheckoutSessionStatus, pending.Status)
	beforeRecognition := h.queryContractBySession(pending)
	require.NotEqual(t, model.ActiveContractStatus, beforeRecognition.Status)
	require.Nil(t, beforeRecognition.ActivatedAt)
	require.Nil(t, beforeRecognition.FinancialMerchantEntitlementID)
	require.Zero(t, h.countCheckoutPaymentAttempts(beforeRecognition.ID))

	h.fc.setEntitlementSuccess()
	h.resumeUntilSessionCompleted(seed.Session.ID)
	funded := h.querySession(seed.Session.ID)
	require.Equal(t, model.VerifyPendingCheckoutSessionStatus, funded.Status)
	require.Nil(t, funded.MerchantVerifiedAt)
	require.NotNil(t, funded.MerchantTerminalID)
	contract := h.queryContractBySession(funded)
	require.Equal(t, beforeRecognition.ID, contract.ID)
	require.Equal(t, model.ActiveContractStatus, contract.Status)
	require.Equal(t, model.PayInInstallmentsCreditKind, contract.CreditKind)
	require.Equal(t, merchantFundingPlanCode, contract.FinancingPlanCode)
	require.Equal(t, model.FinancingPlanVersionID(financingplanfixture.PayIn3VersionID), contract.FinancingPlanVersionID)
	require.Equal(t, confirmSagaTestAmountMinor, contract.RemainingPrincipalAmountMinor)
	require.Zero(t, contract.UpfrontAmountMinor)
	require.Zero(t, contract.PayableNowAmountMinor)
	require.NotNil(t, contract.FinancialMerchantEntitlementID)
	require.NotNil(t, contract.ActivatedAt)
	require.Equal(t, 1, h.fc.committedEntitlementCount())
	require.Zero(t, h.countCheckoutPaymentAttempts(contract.ID))

	var rows []model.Installment
	err = h.pool.Conn(h.ctx, func(ctx context.Context, conn repo.Conn) error {
		installmentQ := h.repos.Installment.Conn(conn)
		var err error
		rows, err = installmentQ.ListByContractID(ctx, contract.ID)

		return err
	})
	require.NoError(t, err)
	require.Len(t, rows, 3)
	wantPrincipal := [3]uint64{3_333_334, 3_333_333, 3_333_333}
	for i, row := range rows {
		require.Equal(t, i+1, row.InstallmentOrder)
		require.Equal(t, wantPrincipal[i], row.PrincipalAmountMinor)
		require.Equal(t, model.ScheduledInstallmentStatus, row.Status)
		require.Zero(t, row.PaidAmountMinor)
		require.Zero(t, row.UpfrontAmountMinor)
		wantDue := jalali.AddMonthsClamped(*contract.ActivatedAt, i+1)
		require.True(t, wantDue.Equal(row.DueAt), "installment %d due=%s want=%s", i+1, row.DueAt, wantDue)
	}

	status := checkoutsessionuc.GetExternalConfirmationStatusInput{Token: funded.PublicToken}
	before, err := h.CheckoutSession.GetExternalConfirmationStatus(h.ctx, status)
	require.NoError(t, err)
	require.Equal(t, checkoutsessionuc.ConfirmationStatusAwaitingMerchant, before.ConfirmationStatus)
	verify := checkoutsessionuc.VerifyByMerchantInput{
		CheckoutSessionToken: funded.PublicToken,
		ExternalMerchantID:   seed.ExternalMerchantID,
		MerchantOutletID:     funded.MerchantOutletID,
		MerchantOrderID:      funded.MerchantOrderID,
		TerminalID:           *funded.MerchantTerminalID,
	}
	verified, err := h.CheckoutSession.VerifyByMerchant(h.ctx, verify)
	require.NoError(t, err)
	require.Equal(t, model.CompletedCheckoutSessionStatus, verified.Status)
	replay, err := h.CheckoutSession.VerifyByMerchant(h.ctx, verify)
	require.NoError(t, err)
	require.Equal(t, verified.VerifiedAt, replay.VerifiedAt)
	after, err := h.CheckoutSession.GetExternalConfirmationStatus(h.ctx, status)
	require.NoError(t, err)
	require.Equal(t, checkoutsessionuc.ConfirmationStatusCompleted, after.ConfirmationStatus)
	require.Equal(t, 1, h.fc.committedEntitlementCount())
	require.Zero(t, h.fc.committedPaymentCount())

	var exposure uint64
	err = testDB.QueryRow(h.ctx, `
		SELECT exposure_amount_minor FROM bnpl.credit_accounts
		WHERE id = $1 AND customer_id = $2 AND credit_kind = 'pay_in_installments'
	`, contract.CreditAccountID, seed.CustomerID).Scan(&exposure)
	require.NoError(t, err)
	require.Equal(t, confirmSagaTestAmountMinor, exposure)
}
