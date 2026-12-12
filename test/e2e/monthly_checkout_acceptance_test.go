//go:build e2e

package e2e_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/calendar/jalali"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	checkoutv3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v3"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/test/support/financingplanfixture"
)

func TestE2E_MonthlyCheckout_RecognizesOneDeferredInstallmentAndRequiresMerchantVerify(t *testing.T) {
	resetDatabase(t)

	const planCode = "pay_next_month"

	externalCustomerID := newExternalCustomer(t)
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: externalCustomerID})
	customerID := insertCustomerProfile(t, externalCustomerID, model.ActiveCustomerStatus)

	merchantID := model.ExternalMerchantID(uuid.New())
	outletID := model.ExternalOutletID(uuid.New())
	merchantProfileID, outletProfileID := insertMerchantOutletStack(t, merchantID, outletID, confirmSagaReturnDest)
	terminalID := insertOnlineCheckoutTerminal(t, merchantID, outletProfileID)
	h.clock.Time = seedCheckoutMerchantTerms(t, h.ctx, merchantProfileID, planCode)
	policyID := seedManagedCheckoutPolicy(
		t,
		h,
		merchantProfileID,
		planCode,
		checkoutv3.New().Terms(),
	)

	// A monthly-only buyer must consume this account, not installment credit.
	var monthlyAccount model.CreditAccountID
	err := testDB.QueryRow(h.ctx, `
		INSERT INTO bnpl.credit_accounts (customer_id, credit_kind, currency, status, effective_from, limit_amount_minor)
		VALUES ($1, 'pay_next_month', 'IRR', 'active', $2, 90000000)
		RETURNING id
	`, customerID, h.clock.Now().Add(-time.Hour)).Scan(&monthlyAccount)
	require.NoError(t, err)

	created, err := h.CheckoutSession.CreatePartner(h.ctx, checkoutsessionuc.CreatePartnerInput{
		CheckoutSessionRequest: checkoutsessionuc.CheckoutSessionRequest{
			ExternalMerchantID:   merchantID,
			ExternalOutletID:     outletID,
			MerchantOrderID:      "monthly-order-" + uuid.NewString(),
			IdempotencyKey:       "monthly-idem-" + uuid.NewString(),
			CustomerReference:    "monthly-customer",
			ReturnDestination:    confirmSagaReturnDest,
			MerchantState:        "monthly",
			RequestedAmountMinor: confirmSagaTestAmountMinor,
			Currency:             model.IRRCurrency,
		},
		CustomerPhone:      "+989121111111",
		PurchaseChannel:    model.OnlinePurchaseChannel,
		MerchantTerminalID: terminalID,
	})
	require.NoError(t, err)
	require.Nil(t, created.Session.DecisionID)
	require.Empty(t, created.Session.SelectedCreditKind)

	selected, err := h.CheckoutSession.SelectSelection(h.ctx, checkoutsessionuc.SelectSelectionInput{
		Token:                        created.Session.PublicToken,
		CreditKind:                   model.PayNextMonthCreditKind,
		ExpectedEvaluationGeneration: created.Session.EvaluationGeneration,
	})
	require.NoError(t, err)
	require.Equal(t, checkoutsessionuc.ApprovedOfferOutcome, selected.Offer.Outcome)
	require.Equal(t, model.PayNextMonthCreditKind, selected.Offer.CreditKind)
	require.Equal(t, planCode, selected.Offer.FinancingPlan.Code)
	require.Equal(t, 1, selected.Offer.FinancingPlan.Version)
	require.Equal(t, 1, selected.Offer.FinancingPlan.InstallmentCount)
	require.False(t, selected.Offer.FinancingPlan.InitialPaymentRequired)
	require.Equal(t, confirmSagaTestAmountMinor, selected.Offer.ApprovedFinancedAmountMinor)
	require.Zero(t, selected.Offer.RequiredDownPaymentAmountMinor)
	require.Zero(t, selected.Offer.PayableNowAmountMinor)
	require.Len(t, selected.Offer.Installments, 1)
	require.Equal(t, confirmSagaTestAmountMinor, selected.Offer.Installments[0].PrincipalAmountMinor)
	offerDue, err := jalali.StartOfFollowingTehranMonth(h.clock.Now())
	require.NoError(t, err)
	require.True(t, offerDue.Equal(selected.Offer.Installments[0].DueAt))

	session := h.querySession(created.Session.ID)
	require.NotNil(t, session.DecisionID)
	decision := queryDecisionByID(t, *session.DecisionID)
	require.Equal(t, policyID, decision.PolicyID)
	require.Equal(t, "1", decision.PolicyVersion)

	funded, err := h.CheckoutSession.Confirm(h.ctx, confirmInputForSeed(confirmSagaSeed{
		ExternalCustomerID: externalCustomerID,
		Session:            session,
	}))
	require.NoError(t, err)
	require.False(t, funded.PaymentRequired)
	require.Equal(t, model.VerifyPendingCheckoutSessionStatus, funded.Session.Status)
	require.Nil(t, funded.Session.MerchantVerifiedAt)
	contract := h.queryContractBySession(funded.Session)
	require.Equal(t, model.ActiveContractStatus, contract.Status)
	require.Equal(t, model.PayNextMonthCreditKind, contract.CreditKind)
	require.Equal(t, planCode, contract.FinancingPlanCode)
	require.Equal(t, model.FinancingPlanVersionID(financingplanfixture.PayNextMonthVersionID), contract.FinancingPlanVersionID)
	require.Equal(t, monthlyAccount, contract.CreditAccountID)
	require.Equal(t, confirmSagaTestAmountMinor, contract.RemainingPrincipalAmountMinor)
	require.Zero(t, contract.UpfrontAmountMinor)
	require.Zero(t, contract.PayableNowAmountMinor)
	require.NotNil(t, contract.FinancialMerchantEntitlementID)
	require.NotNil(t, contract.ActivatedAt)
	require.Equal(t, 1, h.fc.committedEntitlementCount())
	require.Zero(t, h.fc.committedPaymentCount())
	require.Zero(t, h.countCheckoutPaymentAttempts(contract.ID))

	var installments []model.Installment
	err = h.pool.Conn(h.ctx, func(ctx context.Context, conn repo.Conn) error {
		installmentQ := h.repos.Installment.Conn(conn)
		rows, err := installmentQ.ListByContractID(ctx, contract.ID)
		if err != nil {
			return err
		}

		installments = rows
		return nil
	})
	require.NoError(t, err)
	require.Len(t, installments, 1)
	require.Equal(t, 1, installments[0].InstallmentOrder)
	require.Equal(t, confirmSagaTestAmountMinor, installments[0].PrincipalAmountMinor)
	require.Zero(t, installments[0].PaidAmountMinor)
	require.Zero(t, installments[0].UpfrontAmountMinor)
	due, err := jalali.StartOfFollowingTehranMonth(*contract.ActivatedAt)
	require.NoError(t, err)
	require.True(t, due.Equal(installments[0].DueAt), "due=%s want=%s", installments[0].DueAt, due)

	var accounts int
	var exposure uint64
	err = testDB.QueryRow(h.ctx, `
		SELECT count(*), coalesce(sum(exposure_amount_minor), 0)::bigint FROM bnpl.credit_accounts
		WHERE customer_id=$1
	`, customerID).Scan(&accounts, &exposure)
	require.NoError(t, err)
	require.Equal(t, 1, accounts)
	require.Equal(t, confirmSagaTestAmountMinor, exposure)

	statusInput := checkoutsessionuc.GetExternalConfirmationStatusInput{Token: session.PublicToken}
	before, err := h.CheckoutSession.GetExternalConfirmationStatus(h.ctx, statusInput)
	require.NoError(t, err)
	require.Equal(t, checkoutsessionuc.ConfirmationStatusAwaitingMerchant, before.ConfirmationStatus)

	receipt, err := h.CheckoutSession.VerifyByMerchant(h.ctx, checkoutsessionuc.VerifyByMerchantInput{
		CheckoutSessionToken: session.PublicToken,
		ExternalMerchantID:   merchantID,
		MerchantOutletID:     outletProfileID,
		MerchantOrderID:      session.MerchantOrderID,
		TerminalID:           terminalID,
	})
	require.NoError(t, err)
	require.Equal(t, model.CompletedCheckoutSessionStatus, receipt.Status)
	after, err := h.CheckoutSession.GetExternalConfirmationStatus(h.ctx, statusInput)
	require.NoError(t, err)
	require.Equal(t, checkoutsessionuc.ConfirmationStatusCompleted, after.ConfirmationStatus)
	require.Equal(t, 1, h.fc.committedEntitlementCount())
	require.Zero(t, h.fc.committedPaymentCount())
}
