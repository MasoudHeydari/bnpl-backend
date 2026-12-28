//go:build e2e

package e2e_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/cmd/bnpl/bootstrap"
	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/observer"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financialcorepaymentresultuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/installmentrepaymentuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// Policy assignments are published through real policy management and persisted
// by the production PostgreSQL repository, never a fixture Runtime store.
func publishGuardPolicy(t *testing.T, app *bootstrap.App, family, scope, subject, configuration string) model.ManagedPolicyAssignment {
	t.Helper()
	maker, reviewer := localFakeProviderActor(), localFakeProviderActor()
	assignment := makeFakeProviderPolicy(t, app, maker, reviewer, family, scope, subject, configuration)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := app.UseCases.PolicyManagement.Expire(ctx, assignment.ID, policymanagementuc.ExpireInput{
			CommandID: uuid.New(), ValidUntil: app.Infrastructure.Clock.Now(), Reason: "finish real checkout guard test",
		}, reviewer.SubjectID.UUID())
		require.NoError(t, err)
	})
	return assignment
}

// Subsequent sessions originate through production checkout and decision code;
// the initial fixture creates only the external identity and merchant prerequisites.
func newGuardCheckout(t *testing.T, h *confirmSagaHarness, seed confirmSagaSeed) checkoutsessionuc.SelectSelectionOutput {
	t.Helper()
	require.NotNil(t, seed.Session.MerchantTerminalID)
	created, err := h.CheckoutSession.CreatePartner(h.ctx, checkoutsessionuc.CreatePartnerInput{
		CheckoutSessionRequest: checkoutsessionuc.CheckoutSessionRequest{
			ExternalMerchantID: seed.ExternalMerchantID, ExternalOutletID: seed.ExternalOutletID,
			MerchantOrderID: uuid.NewString(), IdempotencyKey: uuid.NewString(), CustomerReference: "guard-test",
			ReturnDestination: confirmSagaReturnDest, RequestedAmountMinor: confirmSagaTestAmountMinor, Currency: model.IRRCurrency,
		},
		CustomerPhone: "+989121111111", PurchaseChannel: seed.Session.PurchaseChannel,
		MerchantTerminalID: *seed.Session.MerchantTerminalID,
	})
	require.NoError(t, err)
	out, err := h.CheckoutSession.SelectSelection(h.ctx, checkoutsessionuc.SelectSelectionInput{
		Token: created.Session.PublicToken, CreditKind: model.PayInInstallmentsCreditKind,
		ExpectedEvaluationGeneration: created.Session.EvaluationGeneration,
	})
	require.NoError(t, err)
	return out
}

func guardConfirmInput(seed confirmSagaSeed, session model.CheckoutSession) checkoutsessionuc.ConfirmInput {
	seed.Session = session
	input := confirmInputForSeed(seed)
	input.IdempotencyKey = uuid.NewString()
	return input
}

type guardFinancialSnapshot struct {
	contracts, attempts, activeClaims, successEvents, ledgerIncreases int
	exposure                                                          int64
	fcCalls, entitlements, payments                                   int
}

func captureGuardFinancialSnapshot(t *testing.T, h *confirmSagaHarness, customer model.CustomerID) guardFinancialSnapshot {
	t.Helper()
	var result guardFinancialSnapshot
	require.NoError(t, testDB.QueryRow(h.ctx, `SELECT
        (SELECT count(*) FROM bnpl.contracts WHERE customer_id=$1),
        (SELECT count(*) FROM bnpl.payment_attempts p JOIN bnpl.contracts c ON c.id=p.contract_id WHERE c.customer_id=$1),
        (SELECT count(*) FROM bnpl.credit_owner_checkout_claims cc JOIN bnpl.customer_profiles c ON c.credit_owner_id=cc.credit_owner_id WHERE c.id=$1 AND cc.released_at IS NULL),
        (SELECT count(*) FROM bnpl.integration_outbox WHERE event_type IN ('bnpl.checkout.completed.v1','bnpl.checkout.verify_pending.v1') OR payload->>'idempotency_key' LIKE 'bnpl.credit.debited:%'),
        (SELECT count(*) FROM bnpl.credit_transactions ct JOIN bnpl.credit_accounts ca ON ca.id=ct.credit_account_id WHERE ca.customer_id=$1 AND ct.type='exposure_increased')`, customer).
		Scan(&result.contracts, &result.attempts, &result.activeClaims, &result.successEvents, &result.ledgerIncreases))
	result.exposure = h.creditExposureMinor(customer)
	result.fcCalls, result.entitlements, result.payments = h.fc.totalCallCount(), h.fc.committedEntitlementCount(), h.fc.committedPaymentCount()
	return result
}

func assertGuardDecisionDenied(t *testing.T, h *confirmSagaHarness, result checkoutsessionuc.SelectSelectionOutput, snapshot guardFinancialSnapshot, customer model.CustomerID) {
	t.Helper()
	require.Equal(t, checkoutsessionuc.DeniedOfferOutcome, result.Offer.Outcome)
	session := h.querySession(result.Session.ID)
	require.Nil(t, session.ContractID)
	require.NotNil(t, session.DecisionID)
	decision := queryDecisionByID(t, *session.DecisionID)
	require.Equal(t, string(model.DeniedDecisionOutcome), decision.Outcome)
	require.Contains(t, decision.ReasonCodes, model.CollectionsDefaultBlocksNewCreditDecisionReason)
	require.Equal(t, snapshot, captureGuardFinancialSnapshot(t, h, customer))
}

func TestE2E_RealCreditGuardMerchantFundingPurchase(t *testing.T) {
	resetDatabase(t)
	customer := newExternalCustomer(t)
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: customer, realCreditGuards: true})
	seed := seedMerchantFundingCheckout(t, h, customer)
	h.advanceClock(2 * time.Minute)
	out, err := h.CheckoutSession.Confirm(h.ctx, guardConfirmInput(seed, seed.Session))
	require.NoError(t, err)
	require.False(t, out.PaymentRequired)
	first := h.queryContractBySession(out.Session)
	require.Equal(t, model.ActiveContractStatus, first.Status)
	require.NotNil(t, first.FinancialMerchantEntitlementID)
	require.Equal(t, int64(confirmSagaTestAmountMinor), h.creditExposureMinor(seed.CustomerID))
	require.Equal(t, 1, h.fc.committedEntitlementCount())
	require.Zero(t, h.fc.committedPaymentCount())
	require.NotNil(t, out.Session.MerchantTerminalID)
	_, err = h.CheckoutSession.VerifyByMerchant(h.ctx, checkoutsessionuc.VerifyByMerchantInput{
		CheckoutSessionToken: out.Session.PublicToken, ExternalMerchantID: seed.ExternalMerchantID,
		MerchantOutletID: out.Session.MerchantOutletID, MerchantOrderID: out.Session.MerchantOrderID, TerminalID: *out.Session.MerchantTerminalID,
	})
	require.NoError(t, err)
	require.Equal(t, model.CompletedCheckoutSessionStatus, h.querySession(out.Session.ID).Status)

}

func TestE2E_RealCreditGuardCollectionsLifecycle(t *testing.T) {
	resetDatabase(t)
	customer := newExternalCustomer(t)
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: customer, realCreditGuards: true})
	seed := seedInitialPaymentCheckout(t, h, customer)
	h.advanceClock(2 * time.Minute)
	out, err := h.CheckoutSession.Confirm(h.ctx, guardConfirmInput(seed, seed.Session))
	require.NoError(t, err)
	require.True(t, out.PaymentRequired)
	pending := h.queryContractBySession(out.Session)
	require.Equal(t, model.PaymentPendingContractStatus, pending.Status)
	attempt := h.queryCheckoutPaymentAttempt(pending.ID)
	applied := h.processPaymentResult(h.buildCheckoutPaymentProcessInput(attempt, pending, "guard-upfront-success"))
	require.Equal(t, financialcorepaymentresultuc.ProcessResultPaymentApplied, applied.Result)
	out.Session = h.querySession(seed.Session.ID)
	first := h.queryContractBySession(out.Session)
	require.Equal(t, model.ActiveContractStatus, first.Status)
	require.NotNil(t, first.FinancialMerchantEntitlementID)
	require.EqualValues(t, first.RemainingPrincipalAmountMinor, h.creditExposureMinor(seed.CustomerID))
	require.Equal(t, 1, h.fc.committedEntitlementCount())
	require.Equal(t, 1, h.fc.committedPaymentCount())
	require.NotNil(t, out.Session.MerchantTerminalID)
	_, err = h.CheckoutSession.VerifyByMerchant(h.ctx, checkoutsessionuc.VerifyByMerchantInput{
		CheckoutSessionToken: out.Session.PublicToken, ExternalMerchantID: seed.ExternalMerchantID,
		MerchantOutletID: out.Session.MerchantOutletID, MerchantOrderID: out.Session.MerchantOrderID, TerminalID: *out.Session.MerchantTerminalID,
	})
	require.NoError(t, err)
	require.Equal(t, model.CompletedCheckoutSessionStatus, h.querySession(out.Session.ID).Status)

	var due time.Time
	var grace, defaultDays int
	require.NoError(t, testDB.QueryRow(h.ctx, `SELECT due_at, grace_period_days, collections_default_after_days FROM bnpl.installments WHERE contract_id=$1 AND status IN ('scheduled','due','overdue') ORDER BY installment_order LIMIT 1`, first.ID).Scan(&due, &grace, &defaultDays))
	h.clock.Time = due.Add(-time.Minute)
	approved := newGuardCheckout(t, h, seed)
	require.Equal(t, checkoutsessionuc.ApprovedOfferOutcome, approved.Offer.Outcome)
	before := captureGuardFinancialSnapshot(t, h, seed.CustomerID)
	h.clock.Time = due
	_, err = h.CheckoutSession.Confirm(h.ctx, guardConfirmInput(seed, approved.Session))
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	require.ErrorContains(t, err, "refreshed evaluation is not approved")
	require.Nil(t, h.querySession(approved.Session.ID).ContractID)
	require.Equal(t, before, captureGuardFinancialSnapshot(t, h, seed.CustomerID))

	assertGuardDecisionDenied(t, h, newGuardCheckout(t, h, seed), before, seed.CustomerID)
	localDue := due.In(h.clock.BusinessLocation())
	midnight := time.Date(localDue.Year(), localDue.Month(), localDue.Day(), 0, 0, 0, 0, h.clock.BusinessLocation())
	h.clock.Time = midnight.AddDate(0, 0, grace+1).UTC()
	assertGuardDecisionDenied(t, h, newGuardCheckout(t, h, seed), before, seed.CustomerID)
	var restricted int
	require.NoError(t, testDB.QueryRow(h.ctx, `SELECT count(*) FROM bnpl.customer_restrictions WHERE customer_id=$1 AND status='active'`, seed.CustomerID).Scan(&restricted))
	require.Zero(t, restricted, "live due/overdue guard must be read only")

	h.clock.Time = midnight.AddDate(0, 0, grace+1+defaultDays).UTC()
	_, err = h.collections.AssessCustomer(h.ctx, seed.CustomerID)
	require.NoError(t, err)
	require.NoError(t, testDB.QueryRow(h.ctx, `SELECT count(*) FROM bnpl.customer_restrictions WHERE customer_id=$1 AND status='active'`, seed.CustomerID).Scan(&restricted))
	require.Equal(t, 1, restricted)
	before = captureGuardFinancialSnapshot(t, h, seed.CustomerID)
	assertGuardDecisionDenied(t, h, newGuardCheckout(t, h, seed), before, seed.CustomerID)

	// Recover through the production repayment command and authoritative result
	// entry. No SQL changes to debt, exposure or restriction state.
	root, err := repositoryRoot()
	require.NoError(t, err)
	cfg, err := config.Load(filepath.Join(root, "configs/runtime.yaml"))
	require.NoError(t, err)
	repayObserver, err := observer.NewInstallmentRepayment(h.logger)
	require.NoError(t, err)
	repayment, err := cfg.NewInstallmentRepaymentUseCase(
		h.pool, h.repos.CustomerProfile, h.repos.MerchantProfile, h.repos.Contract, h.repos.Installment, h.repos.InstallmentCharge,
		h.repos.PaymentAttempt, h.repos.Outbox, h.repos.BusinessPartnerObligation, h.repos.PaymentAttemptPayer, h.fc, h.clock, h.logger, e2eUUIDIdentifierGenerator{}, repayObserver,
	)
	require.NoError(t, err)
	rows, err := testDB.Query(h.ctx, `SELECT id FROM bnpl.installments WHERE contract_id=$1 AND due_at <= $2 AND status IN ('scheduled','due','overdue') ORDER BY installment_order`, first.ID, h.clock.Now())
	require.NoError(t, err)
	ids := []model.InstallmentID{}
	for rows.Next() {
		var id model.InstallmentID
		require.NoError(t, rows.Scan(&id))
		ids = append(ids, id)
	}
	require.NoError(t, rows.Err())
	rows.Close()
	require.NotEmpty(t, ids)
	for _, id := range ids {
		current, _ := queryNextUnpaidInstallment(t, first.ID)
		require.Equal(t, current, id, "must repay in actual schedule order")
		payment, err := repayment.CreatePaymentAttempt(h.ctx, installmentrepaymentuc.CreatePaymentAttemptInput{
			TenantID: model.TenantID(uuid.New()), ContextID: model.ContextID(uuid.New()), ContractID: first.ID, InstallmentID: id,
			ExternalSubjectID: externalSubjectIDForExternalCustomer(t, customer), IdempotencyKey: uuid.NewString(), Channel: model.GatewayPaymentChannel,
		})
		require.NoError(t, err)
		attempt := payment.PaymentAttempt
		require.NotNil(t, attempt.FinancialPaymentIntentID)
		h.fc.setPaymentAuthoritativeSucceeded(*attempt.FinancialPaymentIntentID, attempt.AmountMinor, string(attempt.Currency), h.clock.Now().UTC())
		recovered, err := h.PaymentResult.RecoverByGetPaymentStatus(h.ctx, financialcorepaymentresultuc.RecoverByGetPaymentStatusInput{PaymentAttemptID: attempt.ID})
		require.NoError(t, err)
		var reconciliationReason *string
		var installmentOrder int
		require.NoError(t, testDB.QueryRow(h.ctx, `SELECT p.reconciliation_reason, i.installment_order FROM bnpl.payment_attempts p JOIN bnpl.installments i ON i.id=p.installment_id WHERE p.id=$1`, attempt.ID).Scan(&reconciliationReason, &installmentOrder))
		t.Logf("authoritative repayment: order=%d result=%s reconciliation_reason=%v", installmentOrder, recovered.Result, reconciliationReason)
		if reconciliationReason != nil {
			t.Logf("reconciliation_reason=%s", *reconciliationReason)
		}
		require.Equal(t, financialcorepaymentresultuc.ProcessResultPaymentApplied, recovered.Result)
		var state model.InstallmentStatus
		require.NoError(t, testDB.QueryRow(h.ctx, `SELECT status FROM bnpl.installments WHERE id=$1`, id).Scan(&state))
		require.Equal(t, model.PaidInstallmentStatus, state)
	}
	require.NoError(t, testDB.QueryRow(h.ctx, `SELECT count(*) FROM bnpl.customer_restrictions WHERE customer_id=$1 AND status='active'`, seed.CustomerID).Scan(&restricted))
	require.Zero(t, restricted)
	next := newGuardCheckout(t, h, seed)
	require.Equal(t, checkoutsessionuc.ApprovedOfferOutcome, next.Offer.Outcome)
	nextOut, err := h.CheckoutSession.Confirm(h.ctx, guardConfirmInput(seed, next.Session))
	require.NoError(t, err)
	require.True(t, nextOut.PaymentRequired)
	require.NotNil(t, nextOut.Session.ContractID)
	nextContract := h.queryContractBySession(nextOut.Session)
	nextAttempt := h.queryCheckoutPaymentAttempt(nextContract.ID)
	nextApplied := h.processPaymentResult(h.buildCheckoutPaymentProcessInput(nextAttempt, nextContract, "guard-next-upfront-success"))
	require.Equal(t, financialcorepaymentresultuc.ProcessResultPaymentApplied, nextApplied.Result)
	require.Equal(t, 2, h.fc.committedEntitlementCount())
}

func TestE2E_RealCreditGuardFinalCommitmentAndConcurrentClaims(t *testing.T) {
	t.Run("insufficient_after_decision", func(t *testing.T) {
		resetDatabase(t)
		customer := newExternalCustomer(t)
		h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: customer, realCreditGuards: true})
		seed := seedInitialPaymentCheckout(t, h, customer)
		updateCreditAccountLimit(t, seed.CustomerID, 1)
		before := captureGuardFinancialSnapshot(t, h, seed.CustomerID)
		_, err := h.CheckoutSession.Confirm(h.ctx, guardConfirmInput(seed, seed.Session))
		require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
		require.ErrorContains(t, err, "refreshed evaluation is not approved")
		require.Nil(t, h.querySession(seed.Session.ID).ContractID)
		require.Equal(t, before, captureGuardFinancialSnapshot(t, h, seed.CustomerID))
	})
	t.Run("distinct_sessions_same_owner", func(t *testing.T) {
		resetDatabase(t)
		customer := newExternalCustomer(t)
		entered, release := make(chan struct{}), make(chan struct{})
		h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: customer, realCreditGuards: true, hooks: checkoutsessionuc.ConfirmationSagaHooks{
			BeforeFCSubmit: func(ctx context.Context) error {
				close(entered)
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			},
		}})
		seed := seedInitialPaymentCheckoutForChannel(t, h, customer, model.POSPurchaseChannel)
		second := newGuardCheckout(t, h, seed)
		require.Equal(t, checkoutsessionuc.ApprovedOfferOutcome, second.Offer.Outcome)
		ctx, cancel := context.WithTimeout(h.ctx, 20*time.Second)
		defer cancel()
		type result struct {
			out checkoutsessionuc.ConfirmOutput
			err error
		}
		done := make(chan result, 1)
		go func() {
			out, err := h.CheckoutSession.Confirm(ctx, guardConfirmInput(seed, seed.Session))
			done <- result{out, err}
		}()
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("first checkout did not reach provider barrier")
		}
		before := captureGuardFinancialSnapshot(t, h, seed.CustomerID)
		require.Equal(t, 1, before.activeClaims)
		_, err := h.CheckoutSession.Confirm(ctx, guardConfirmInput(seed, second.Session))
		close(release)
		require.Error(t, err)
		t.Logf("same owner overlap: %v", err)
		require.Nil(t, h.querySession(second.Session.ID).ContractID)
		select {
		case first := <-done:
			require.NoError(t, first.err)
			require.True(t, first.out.PaymentRequired)
		case <-ctx.Done():
			t.Fatal("first checkout did not finish")
		}
		actual := captureGuardFinancialSnapshot(t, h, seed.CustomerID)
		require.Equal(t, 1, actual.contracts)
		require.Equal(t, 1, actual.attempts)
		require.Equal(t, 1, actual.activeClaims)
		require.Equal(t, 1, actual.payments)
		require.Zero(t, actual.entitlements)
		require.Zero(t, actual.exposure)
		require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	})
}
