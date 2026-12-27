//go:build e2e

package e2e_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	checkoutv2 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v2"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
)

// This is an actual financial lifecycle through the BNPL use cases, not a
// direct UPDATE of a Contract, Exposure, or Claim. Only provider calls are fake.
func TestE2E_SequentialMerchantFundingPurchasesPreserveExposure(t *testing.T) {
	for _, expireFirst := range []bool{false, true} {
		name := "cancel_after_second"
		if expireFirst {
			name = "cancel_before_second"
		}

		t.Run(name, func(t *testing.T) {
			resetDatabase(t)
			externalCustomerID := newExternalCustomer(t)
			h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: externalCustomerID})
			customerID := insertCustomerProfile(t, externalCustomerID, model.ActiveCustomerStatus)
			insertCreditAccount(t, customerID, 100_000_000)
			var account model.CreditAccountID
			require.NoError(t, testDB.QueryRow(h.ctx, `SELECT id FROM bnpl.credit_accounts WHERE customer_id=$1`, customerID).Scan(&account))

			setupMerchant := func(terminalCode int64) (model.ExternalMerchantID, model.ExternalOutletID, model.MerchantOutletID, model.MerchantTerminalID) {
				merchant, outlet := model.ExternalMerchantID(uuid.New()), model.ExternalOutletID(uuid.New())
				profile, outletID := insertMerchantOutletStack(t, merchant, outlet, confirmSagaReturnDest)
				at := seedCheckoutMerchantTerms(t, h.ctx, profile, merchantFundingPlanCode)
				if at.After(h.clock.Time) {
					h.clock.Time = at
				}

				seedManagedCheckoutPolicy(t, h, profile, merchantFundingPlanCode, checkoutv2.New().Terms())
				return merchant, outlet, outletID, insertOnlineCheckoutTerminal(t, merchant, outletID, terminalCode)
			}
			merchantA, outletA, localOutletA, terminalA := setupMerchant(100001)
			merchantB, outletB, localOutletB, terminalB := setupMerchant(100002)
			create := func(merchant model.ExternalMerchantID, outlet model.ExternalOutletID, terminal model.MerchantTerminalID, amount uint64) checkoutsessionuc.SelectSelectionOutput {
				created, err := h.CheckoutSession.CreatePartner(h.ctx, checkoutsessionuc.CreatePartnerInput{
					CheckoutSessionRequest: checkoutsessionuc.CheckoutSessionRequest{
						ExternalMerchantID: merchant, ExternalOutletID: outlet, MerchantOrderID: "order-" + uuid.NewString(),
						IdempotencyKey: uuid.NewString(), CustomerReference: "credit-owner", ReturnDestination: confirmSagaReturnDest,
						RequestedAmountMinor: amount, Currency: model.IRRCurrency,
					},
					CustomerPhone: "+989121111111", PurchaseChannel: model.OnlinePurchaseChannel, MerchantTerminalID: terminal,
				})
				require.NoError(t, err)
				selected, err := h.CheckoutSession.SelectSelection(h.ctx, checkoutsessionuc.SelectSelectionInput{
					Token: created.Session.PublicToken, CreditKind: model.PayInInstallmentsCreditKind,
					ExpectedEvaluationGeneration: created.Session.EvaluationGeneration,
				})
				require.NoError(t, err)
				return selected
			}
			assertExposure := func(exposure, available int64) {
				var actual, limit int64
				require.NoError(t, testDB.QueryRow(h.ctx, `SELECT exposure_amount_minor, limit_amount_minor FROM bnpl.credit_accounts WHERE id=$1`, account).Scan(&actual, &limit))
				require.Equal(t, exposure, actual)
				require.Equal(t, available, limit-actual)
			}
			assertOpenClaims := func(expected int) {
				var count int
				require.NoError(t, testDB.QueryRow(h.ctx, `SELECT count(*) FROM bnpl.credit_owner_checkout_claims cc JOIN bnpl.customer_profiles c ON c.credit_owner_id=cc.credit_owner_id WHERE c.id=$1 AND cc.released_at IS NULL`, customerID).Scan(&count))
				require.Equal(t, expected, count)
			}
			confirm := func(selected checkoutsessionuc.SelectSelectionOutput, key string, expected uint64) (model.CheckoutSession, model.Contract, checkoutsessionuc.ConfirmInput) {
				require.Equal(t, checkoutsessionuc.ApprovedOfferOutcome, selected.Offer.Outcome)
				input := checkoutsessionuc.ConfirmInput{CheckoutSessionID: selected.Session.ID, ExternalCustomerID: externalCustomerID, EvaluationGeneration: selected.Session.EvaluationGeneration, IdempotencyKey: key}
				out, err := h.CheckoutSession.Confirm(h.ctx, input)
				require.NoError(t, err)
				require.False(t, out.PaymentRequired)
				session := h.querySession(selected.Session.ID)
				contract := h.queryContractBySession(session)
				require.Equal(t, model.ActiveContractStatus, contract.Status)
				require.Equal(t, model.VerifyPendingCheckoutSessionStatus, session.Status)
				require.Equal(t, expected, contract.ApprovedFinancedAmountMinor)
				require.NotNil(t, contract.FinancialMerchantEntitlementID)
				count, ledgerAmount := h.countExposureIncreases(contract.ID)
				require.Equal(t, 1, count)
				require.EqualValues(t, expected, ledgerAmount)
				return session, contract, input
			}

			selectedA := create(merchantA, outletA, terminalA, 20_000_000)
			assertExposure(0, 100_000_000)
			assertOpenClaims(0)
			a, contractA, inputA := confirm(selectedA, "purchase-A", 20_000_000)
			assertExposure(20_000_000, 80_000_000)
			assertOpenClaims(0)
			require.NotNil(t, a.VerificationDeadlineAt)
			expireA := func() {
				h.clock.Time = a.VerificationDeadlineAt.UTC().Add(time.Nanosecond)
				out, err := h.CheckoutSession.ExpirePendingMerchantVerifications(h.ctx)
				require.NoError(t, err)
				require.Positive(t, out.Expired)
				require.Equal(t, model.CancellationPendingCheckoutSessionStatus, h.querySession(a.ID).Status)
				require.Equal(t, model.ActiveContractStatus, h.queryContractBySession(h.querySession(a.ID)).Status)
			}
			if expireFirst {
				expireA()
				assertExposure(20_000_000, 80_000_000)
			}

			selectedB := create(merchantB, outletB, terminalB, 30_000_000)
			assertExposure(20_000_000, 80_000_000)
			assertOpenClaims(0)
			b, contractB, inputB := confirm(selectedB, "purchase-B", 30_000_000)
			require.NotEqual(t, contractA.ID, contractB.ID)
			require.Equal(t, contractA.CreditOwnerID, contractB.CreditOwnerID)
			assertExposure(50_000_000, 50_000_000)
			assertOpenClaims(0)
			_, err := h.CheckoutSession.VerifyByMerchant(h.ctx, checkoutsessionuc.VerifyByMerchantInput{
				CheckoutSessionToken: b.PublicToken, ExternalMerchantID: merchantB, MerchantOutletID: localOutletB, MerchantOrderID: b.MerchantOrderID, TerminalID: terminalB,
			})
			require.NoError(t, err)
			if !expireFirst {
				expireA()
			}
			assertExposure(50_000_000, 50_000_000)
			assertOpenClaims(0)
			before := h.fc.totalCallCount()
			for _, command := range []checkoutsessionuc.ConfirmInput{inputA, inputB, inputA, inputB} {
				replay, err := h.CheckoutSession.Confirm(h.ctx, command)
				require.NoError(t, err)
				require.False(t, replay.PaymentRequired)
			}
			require.Equal(t, before, h.fc.totalCallCount())
			require.Equal(t, 2, h.fc.committedEntitlementCount())
			require.Zero(t, h.fc.committedPaymentCount())
			require.Equal(t, model.CompletedCheckoutSessionStatus, h.querySession(b.ID).Status)
			_, err = h.CheckoutSession.VerifyByMerchant(h.ctx, checkoutsessionuc.VerifyByMerchantInput{
				CheckoutSessionToken: a.PublicToken, ExternalMerchantID: merchantA, MerchantOutletID: localOutletA, MerchantOrderID: a.MerchantOrderID, TerminalID: terminalA,
			})
			require.Error(t, err)
			assertExposure(50_000_000, 50_000_000)
			assertOpenClaims(0)
			insufficient := create(merchantB, outletB, terminalB, 60_000_000)
			require.NotEqual(t, checkoutsessionuc.ApprovedOfferOutcome, insufficient.Offer.Outcome)
			require.Nil(t, h.querySession(insufficient.Session.ID).ContractID)
			assertExposure(50_000_000, 50_000_000)
			assertOpenClaims(0)
		})
	}
}

// A replay of A's authoritative successful payment while B owns its claim
// must not release B's claim or debit the same credit account twice.
func TestE2E_SequentialUpfrontPurchaseLateSuccessDoesNotReleaseNextClaim(t *testing.T) {
	resetDatabase(t)
	external := newExternalCustomer(t)
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: external})
	seed := seedInitialPaymentCheckout(t, h, external)
	first := confirmInputForSeed(seed)
	first.IdempotencyKey = "upfront-purchase-A"
	outA, err := h.CheckoutSession.Confirm(h.ctx, first)
	require.NoError(t, err)
	require.True(t, outA.PaymentRequired)
	contractA := h.queryContractBySession(outA.Session)
	attemptA := h.queryCheckoutPaymentAttempt(contractA.ID)
	firstSuccess := h.buildCheckoutPaymentProcessInput(attemptA, contractA, "A-authoritative-success")
	h.processPaymentResult(firstSuccess)
	firstSession := h.querySession(seed.Session.ID)
	require.Equal(t, model.VerifyPendingCheckoutSessionStatus, firstSession.Status)
	countA, principalA := h.countExposureIncreases(contractA.ID)
	require.Equal(t, 1, countA)
	require.Positive(t, principalA)
	require.Equal(t, principalA, h.creditExposureMinor(seed.CustomerID))
	require.NotNil(t, firstSession.MerchantTerminalID)
	createdB, err := h.CheckoutSession.CreatePartner(h.ctx, checkoutsessionuc.CreatePartnerInput{
		CheckoutSessionRequest: checkoutsessionuc.CheckoutSessionRequest{
			ExternalMerchantID: seed.ExternalMerchantID, ExternalOutletID: seed.ExternalOutletID, MerchantOrderID: "purchase-B-" + uuid.NewString(),
			IdempotencyKey: uuid.NewString(), CustomerReference: "credit-owner", ReturnDestination: confirmSagaReturnDest,
			RequestedAmountMinor: 20_000_000, Currency: model.IRRCurrency,
		},
		CustomerPhone: "+989121111111", PurchaseChannel: model.OnlinePurchaseChannel, MerchantTerminalID: *firstSession.MerchantTerminalID,
	})
	require.NoError(t, err)
	selectedB, err := h.CheckoutSession.SelectSelection(h.ctx, checkoutsessionuc.SelectSelectionInput{
		Token: createdB.Session.PublicToken, CreditKind: model.PayInInstallmentsCreditKind, ExpectedEvaluationGeneration: createdB.Session.EvaluationGeneration,
	})
	require.NoError(t, err)
	require.Equal(t, checkoutsessionuc.ApprovedOfferOutcome, selectedB.Offer.Outcome)
	outB, err := h.CheckoutSession.Confirm(h.ctx, checkoutsessionuc.ConfirmInput{
		CheckoutSessionID: selectedB.Session.ID, ExternalCustomerID: external, EvaluationGeneration: selectedB.Session.EvaluationGeneration, IdempotencyKey: "upfront-purchase-B",
	})
	require.NoError(t, err)
	require.True(t, outB.PaymentRequired)
	contractB := h.queryContractBySession(outB.Session)
	require.NotEqual(t, contractA.ID, contractB.ID)
	require.Equal(t, contractA.CreditOwnerID, contractB.CreditOwnerID)
	assertBClaim := func(expected int) {
		var actual int
		require.NoError(t, testDB.QueryRow(h.ctx, `SELECT count(*) FROM bnpl.credit_owner_checkout_claims WHERE checkout_session_id=$1 AND released_at IS NULL`, outB.Session.ID).Scan(&actual))
		require.Equal(t, expected, actual)
	}
	assertBClaim(1)
	require.Equal(t, principalA, h.creditExposureMinor(seed.CustomerID))
	// Same authoritative success delivered with a fresh event identifier.
	h.processPaymentResult(h.buildCheckoutPaymentProcessInput(attemptA, contractA, "A-duplicate-during-B"))
	assertBClaim(1)
	require.Equal(t, principalA, h.creditExposureMinor(seed.CustomerID))
	require.Equal(t, model.ProcessingCheckoutSessionStatus, h.querySession(outB.Session.ID).Status)
	attemptB := h.queryCheckoutPaymentAttempt(contractB.ID)
	h.processPaymentResult(h.buildCheckoutPaymentProcessInput(attemptB, contractB, "B-authoritative-success"))
	countB, principalB := h.countExposureIncreases(contractB.ID)
	require.Equal(t, 1, countB)
	require.Positive(t, principalB)
	require.Equal(t, principalA+principalB, h.creditExposureMinor(seed.CustomerID))
	assertBClaim(0)
	h.processPaymentResult(h.buildCheckoutPaymentProcessInput(attemptA, contractA, "A-duplicate-after-B"))
	assertBClaim(0)
	require.Equal(t, principalA+principalB, h.creditExposureMinor(seed.CustomerID))
	countAAfter, principalAAfter := h.countExposureIncreases(contractA.ID)
	require.Equal(t, countA, countAAfter)
	require.Equal(t, principalA, principalAAfter)
	require.Equal(t, model.ActiveContractStatus, h.queryContractBySession(h.querySession(outB.Session.ID)).Status)
	require.Equal(t, 2, h.fc.committedEntitlementCount())
	require.Equal(t, 2, h.fc.committedPaymentCount())
}
