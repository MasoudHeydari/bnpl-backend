//go:build development && e2e

package e2e_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	configuredcheckout "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financialcorepaymentresultuc"
)

// The historical A and B intent statuses remain PROCESSING. The single
// primary accounting receipt is delivered through B, applied to A, replayed
// through both wake-up paths, and recovered after rebuilding real use cases.
func TestE2E_PointSEPReceiptFirstAppliesActualHistoricalAttempt(t *testing.T) {
	t.Run("predecessor_accounts_first", func(t *testing.T) { exercisePointSEPAccountingReceipt(t, "predecessor") })
	t.Run("successor_accounts_while_predecessor_unresolved", func(t *testing.T) { exercisePointSEPAccountingReceipt(t, "successor") })
	t.Run("predecessor_accounts_before_admission", func(t *testing.T) { exercisePointSEPAccountingReceipt(t, "before_admission") })
}

func exercisePointSEPAccountingReceipt(t *testing.T, order string) {
	t.Helper()
	clk := adapterclock.NewFixed(time.Now().UTC(), time.UTC)
	fx := activatePublishedPointLinkFixtureWithClock(t, 0, &clk, func(cfg *config.Config) {
		cfg.External.FinancialCore.CheckoutPaymentProviderCode = "sep"
	}, "pay_in_4_upfront")
	ctx := fakeProviderCheckoutContext(t)
	customer := prepareFakeProviderCheckoutCreditWithPolicy(ctx, t, fx.app, fx.db, fx.profile, false)
	longPolicy := strings.Replace(fakeProviderCheckoutPolicyJSON, `"initial_payment_window_seconds":600`, `"initial_payment_window_seconds":3600`, 1)
	longPolicy = strings.Replace(longPolicy, `"decision_ttl_seconds":1800`, `"decision_ttl_seconds":3600`, 1)
	makeFakeProviderPolicy(t, fx.app, localFakeProviderActor(), localFakeProviderActor(), configuredcheckout.FamilyCode, "merchant_profile", fx.profile.String(), longPolicy)
	auth := authHeaders(customer.subjectID, permission.CheckoutSessionsReadSelf.Code, permission.CheckoutSessionsStartSelf.Code)
	auth[header.IdempotencyKey] = uuid.NewString()
	base := "/api/v1/payment-links/"
	created := callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{method: http.MethodPost, path: base + fx.publicToken + "/checkout-sessions", auth: auth, status: http.StatusCreated, body: `{"requested_amount_minor":10000000,"currency":"IRR"}`})
	path := base + "checkout-sessions/" + created.Token
	selected := callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{method: http.MethodPut, path: path + "/selection", auth: auth, status: http.StatusOK, body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, fx.planVersion.String(), created.EvaluationGeneration)})
	require.EqualValues(t, "approved", selected.Offer.Outcome)
	auth[header.IdempotencyKey] = uuid.NewString()
	first := callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{method: http.MethodPost, path: path + "/confirm", auth: auth, status: http.StatusOK, body: fmt.Sprintf(`{"expected_evaluation_generation":%d}`, selected.EvaluationGeneration)})
	require.True(t, first.PaymentRequired)
	var contract model.ContractID
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT contract_id FROM bnpl.checkout_sessions WHERE public_token=$1`, created.Token).Scan(&contract))
	prev := readSEPRetryPredecessor(t, ctx, fx.db, contract)
	started := clk.Now().UTC()
	evidence := financialcorefake.SEPVerifyEvidence{VerifyStartedAt: &started, RiskPolicyEnabled: true}
	require.NoError(t, fx.fc.SetCheckoutSEPVerifyEvidence(prev.intent, prev.remoteAttempt, evidence))
	clk.Time = started.Add(30 * time.Minute)
	if order == "before_admission" {
		evidence.PositiveRecorded = true
		require.NoError(t, fx.fc.SetCheckoutSEPVerifyEvidence(prev.intent, prev.remoteAttempt, evidence))
		receipt, err := fx.fc.RecordCheckoutSEPAccounting(prev.intent, prev.remoteAttempt)
		require.NoError(t, err)
		_, err = fx.app.UseCases.FinancialCorePaymentResult.RecoverByGetPaymentStatus(ctx,
			financialcorepaymentresultuc.RecoverByGetPaymentStatusInput{PaymentAttemptID: prev.previous})
		require.NoError(t, err)
		auth[header.IdempotencyKey] = uuid.NewString()
		callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{method: http.MethodPost, path: path + "/confirm", auth: auth, status: http.StatusConflict, body: sepCommandJSON(t, prev.commandBody(model.SepRetryUnresolvedAfterWindow))})
		var attempts, admissions, active int
		require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FROM bnpl.payment_attempts WHERE contract_id=$1`, contract).Scan(&attempts))
		require.Equal(t, 1, attempts)
		require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FROM bnpl.financial_command_executions WHERE operation='checkout.sep_retry.admit' AND immutable_input->>'PredecessorID'=$1`, prev.previous.String()).Scan(&admissions))
		require.Zero(t, admissions)
		require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FROM bnpl.contracts c JOIN bnpl.payment_attempts p ON p.id=c.payment_id WHERE c.id=$1 AND c.status='active' AND p.financial_accounting_receipt_id=$2`, contract, receipt.ReceiptID).Scan(&active))
		require.Equal(t, 1, active)
		return
	}
	auth[header.IdempotencyKey] = uuid.NewString()
	replace := callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{method: http.MethodPost, path: path + "/confirm", auth: auth, status: http.StatusOK, body: sepCommandJSON(t, prev.commandBody(model.SepRetryUnresolvedAfterWindow))})
	require.True(t, replace.PaymentRequired)
	require.NotEqual(t, first.RedirectURL, replace.RedirectURL)
	requireSEPLinkedReplacement(t, ctx, fx.db, prev)

	var successor model.PaymentAttemptID
	var bIntent, bAttempt string
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT id,financial_payment_intent_id,financial_payment_attempt_id FROM bnpl.payment_attempts WHERE retry_of_attempt_id=$1`, prev.previous).Scan(&successor, &bIntent, &bAttempt))
	bStarted := clk.Now().UTC()
	require.NoError(t, fx.fc.SetCheckoutSEPVerifyEvidence(bIntent, bAttempt, financialcorefake.SEPVerifyEvidence{VerifyStartedAt: &bStarted, RiskPolicyEnabled: true}))

	if order == "successor" {
		verifyPointSEPSuccessorAccountsFirst(t, fx, ctx, &clk, prev, successor, bIntent, bAttempt, bStarted, evidence)
		return
	}

	// A is bank-positive but not yet accounted. Neither this nor B's status
	// may activate the contract or recognize the merchant's cash leg.
	evidence.PositiveRecorded = true
	require.NoError(t, fx.fc.SetCheckoutSEPVerifyEvidence(prev.intent, prev.remoteAttempt, evidence))
	_, err := fx.app.UseCases.FinancialCorePaymentResult.RecoverByGetPaymentStatus(ctx, financialcorepaymentresultuc.RecoverByGetPaymentStatusInput{PaymentAttemptID: prev.previous})
	require.ErrorIs(t, err, financialcorepaymentresultuc.ErrPaymentStillInFlight)
	var contractStatus model.ContractStatus
	var entitlement *string
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT status,financial_merchant_entitlement_id FROM bnpl.contracts WHERE id=$1`, contract).Scan(&contractStatus, &entitlement))
	require.Equal(t, model.PaymentPendingContractStatus, contractStatus)
	require.Nil(t, entitlement)
	var observed *time.Time
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT financial_positive_observed_at FROM bnpl.payment_attempts WHERE id=$1`, prev.previous).Scan(&observed))
	require.NotNil(t, observed)
	require.True(t, observed.Truncate(time.Microsecond).Equal(clk.Now().Truncate(time.Microsecond)))
	blocked, err := fx.app.UseCases.Contract.CheckoutSepActionBlocked(ctx, nil, successor)
	require.NoError(t, err)
	require.True(t, blocked, "observed positive evidence must fence the successor's action")
	clk.Time = started.Add(31 * time.Minute)
	proof, err := fx.fc.RecordCheckoutSEPAccounting(prev.intent, prev.remoteAttempt)
	require.NoError(t, err)
	require.Equal(t, prev.intent, proof.AppliedPaymentIntentID)
	require.Equal(t, prev.remoteAttempt, proof.AppliedPaymentAttemptID)

	// A and B both remain independently observable with their own handles.
	version := int64(1)
	for _, pair := range [][2]string{{prev.intent, prev.remoteAttempt}, {bIntent, bAttempt}} {
		status, statusErr := fx.fc.GetPaymentStatus(ctx, extcheckoutpayment.GetPaymentStatusInput{SourceType: "bnpl_contract", SourceID: contract.String(), SourceVersion: &version, PaymentIntentID: pair[0], PaymentAttemptID: &pair[1]})
		require.NoError(t, statusErr)
		require.Equal(t, extcheckoutpayment.ProcessingPaymentStatus, status.Status)
		require.Equal(t, pair[0], status.PaymentIntentID)
		require.Equal(t, pair[1], *status.PaymentAttemptID)
		require.Equal(t, proof, *status.ReceiptFirstAccounting)
	}

	// The original bank-positive A is credited when the wake-up selects B.
	registry, err := fx.app.RegisterConsumers()
	require.NoError(t, err)
	topic := fx.app.Config.PaymentResultsTopic()
	publisher := fakeProviderPaymentPublisher(func(publishCtx context.Context, destination string, msg messaging.Message) error {
		require.Equal(t, topic, destination)
		return registry.Handle(publishCtx, msg)
	})
	require.NoError(t, fx.fc.PublishPaymentResult(ctx, publisher, topic, bIntent))
	var aState, bState model.PaymentAttemptState
	var aReceipt *uuid.UUID
	var aAccounted *time.Time
	var bResolved bool
	var bPaid *time.Time
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT a.state,a.financial_accounting_receipt_id,a.financial_accounted_at,b.state,b.financial_outcome_resolved,b.financial_paid_at
FROM bnpl.payment_attempts a JOIN bnpl.payment_attempts b ON b.retry_of_attempt_id=a.id WHERE a.id=$1`, prev.previous).Scan(&aState, &aReceipt, &aAccounted, &bState, &bResolved, &bPaid))
	require.Equal(t, model.SucceededPaymentAttemptState, aState)
	require.NotNil(t, aReceipt)
	require.Equal(t, proof.ReceiptID, aReceipt.String())
	require.True(t, aAccounted.Truncate(time.Microsecond).Equal(proof.AccountedAt.Truncate(time.Microsecond)))
	require.Equal(t, model.SubmittedPaymentAttemptState, bState)
	require.False(t, bResolved)
	require.Nil(t, bPaid)
	var financialIntent, successfulAttempt string
	var actualLocal model.PaymentAttemptID
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT status,financial_merchant_entitlement_id,financial_payment_intent_id,successful_financial_payment_attempt_id,payment_id FROM bnpl.contracts WHERE id=$1`, contract).Scan(&contractStatus, &entitlement, &financialIntent, &successfulAttempt, &actualLocal))
	require.Equal(t, model.ActiveContractStatus, contractStatus)
	require.NotNil(t, entitlement)
	require.Equal(t, prev.intent, financialIntent)
	require.Equal(t, prev.remoteAttempt, successfulAttempt)
	require.Equal(t, prev.previous, actualLocal)
	originalEntitlement := *entitlement

	// An additional positive bank observation on B leaves the committed receipt
	// and BNPL economics unchanged. Rebuild use cases before replay, then wake
	// through A, B, and Get recovery using their separate historical locators.
	require.NoError(t, fx.fc.SetCheckoutSEPVerifyEvidence(bIntent, bAttempt, financialcorefake.SEPVerifyEvidence{VerifyStartedAt: &bStarted, RiskPolicyEnabled: true, PositiveRecorded: true}))
	second, err := fx.fc.RecordCheckoutSEPAccounting(bIntent, bAttempt)
	require.NoError(t, err)
	require.Equal(t, proof, second)
	fx.app.External.CheckoutPaymentClient = &sepAdmissionBarrierFC{Client: fx.app.External.CheckoutPaymentClient, BusinessSettlementClient: fx.fc}
	rebuilt, err := fx.app.NewUseCases()
	require.NoError(t, err)
	fx.app.UseCases = rebuilt
	registry, err = fx.app.RegisterConsumers()
	require.NoError(t, err)
	require.NoError(t, fx.fc.PublishPaymentResult(ctx, publisher, topic, prev.intent))
	require.NoError(t, fx.fc.PublishPaymentResult(ctx, publisher, topic, bIntent))
	_, err = fx.app.UseCases.FinancialCorePaymentResult.RecoverByGetPaymentStatus(ctx, financialcorepaymentresultuc.RecoverByGetPaymentStatusInput{PaymentAttemptID: successor, Generation: 2})
	require.NoError(t, err)
	var receiptCount, successCount, paidCount int
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE financial_accounting_receipt_id IS NOT NULL),count(*) FILTER (WHERE state='succeeded'),count(*) FILTER (WHERE applied_at IS NOT NULL) FROM bnpl.payment_attempts WHERE contract_id=$1`, contract).Scan(&receiptCount, &successCount, &paidCount))
	require.Equal(t, 1, receiptCount)
	require.Equal(t, 1, successCount)
	require.Equal(t, 1, paidCount)
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT financial_merchant_entitlement_id FROM bnpl.contracts WHERE id=$1`, contract).Scan(&entitlement))
	require.Equal(t, originalEntitlement, *entitlement)
	// A conflicting primary receipt must be retained for reconciliation,
	// not replace the original receipt or create another economic effect.
	changed := uuid.NewString()
	fx.app.External.CheckoutPaymentClient = &conflictingCheckoutAccountingFC{
		sepAdmissionBarrierFC: &sepAdmissionBarrierFC{Client: fx.fc, BusinessSettlementClient: fx.fc},
		conflictingReceiptID:  changed,
	}
	rebuilt, err = fx.app.NewUseCases()
	require.NoError(t, err)
	fx.app.UseCases = rebuilt
	conflict, err := fx.app.UseCases.FinancialCorePaymentResult.RecoverByGetPaymentStatus(ctx,
		financialcorepaymentresultuc.RecoverByGetPaymentStatusInput{PaymentAttemptID: successor, Generation: 3})
	require.NoError(t, err)
	require.Equal(t, financialcorepaymentresultuc.ProcessResultReconciliationRequired, conflict.Result)
	var conflictCount, exposureCount int
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FROM bnpl.integration_inbox WHERE status='reconciliation_required' AND payload::text LIKE '%' || $1 || '%'`, changed).Scan(&conflictCount))
	require.Equal(t, 1, conflictCount)
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT count(*) FROM bnpl.credit_transactions WHERE reference_type='contract' AND reference_id=$1 AND reason_code='contract_activated'`, contract).Scan(&exposureCount))
	require.Equal(t, 1, exposureCount)
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT financial_accounting_receipt_id FROM bnpl.payment_attempts WHERE id=$1`, prev.previous).Scan(&aReceipt))
	require.Equal(t, proof.ReceiptID, aReceipt.String())
	finished := callPaymentLinkAcceptance(t, fx.engine, paymentLinkAcceptanceRequest{method: http.MethodGet, path: path, auth: auth, status: http.StatusOK})
	require.Equal(t, model.CompletedCheckoutSessionStatus, finished.Status)
}

// The second possible accounting order keeps the old attempt unresolved and
// applies the FC primary receipt to its exact successor, even when recovery
// was triggered by the historical predecessor's locator.
func verifyPointSEPSuccessorAccountsFirst(t *testing.T, fx publishedPointLinkFixture, ctx context.Context, clk *adapterclock.Fixed,
	prev sepLinkedCheckoutEvidence, successor model.PaymentAttemptID, bIntent, bAttempt string, bStarted time.Time, predecessorEvidence financialcorefake.SEPVerifyEvidence) {
	t.Helper()
	require.NoError(t, fx.fc.SetCheckoutSEPVerifyEvidence(bIntent, bAttempt, financialcorefake.SEPVerifyEvidence{
		VerifyStartedAt: &bStarted, RiskPolicyEnabled: true, PositiveRecorded: true,
	}))
	clk.Time = clk.Now().Add(time.Minute)
	receipt, err := fx.fc.RecordCheckoutSEPAccounting(bIntent, bAttempt)
	require.NoError(t, err)
	require.Equal(t, bIntent, receipt.AppliedPaymentIntentID)
	require.Equal(t, bAttempt, receipt.AppliedPaymentAttemptID)

	_, err = fx.app.UseCases.FinancialCorePaymentResult.RecoverByGetPaymentStatus(ctx,
		financialcorepaymentresultuc.RecoverByGetPaymentStatusInput{PaymentAttemptID: prev.previous})
	require.NoError(t, err)
	var aUnresolved, bApplied bool
	var receiptID, recognized, successfulIntent, successfulAttempt string
	var local model.PaymentAttemptID
	require.NoError(t, fx.db.QueryRow(ctx, `
SELECT NOT a.financial_outcome_resolved AND a.financial_accounting_receipt_id IS NULL AND a.applied_at IS NULL,
       b.state='succeeded' AND b.applied_at IS NOT NULL, b.financial_accounting_receipt_id::text,
       c.financial_merchant_entitlement_id::text,c.financial_payment_intent_id,c.successful_financial_payment_attempt_id,c.payment_id
FROM bnpl.payment_attempts a JOIN bnpl.payment_attempts b ON b.retry_of_attempt_id=a.id JOIN bnpl.contracts c ON c.id=a.contract_id
WHERE a.id=$1 AND c.status='active'`, prev.previous).Scan(&aUnresolved, &bApplied, &receiptID, &recognized, &successfulIntent, &successfulAttempt, &local))
	require.True(t, aUnresolved)
	require.True(t, bApplied)
	require.Equal(t, receipt.ReceiptID, receiptID)
	require.NotEmpty(t, recognized)
	require.Equal(t, bIntent, successfulIntent)
	require.Equal(t, bAttempt, successfulAttempt)
	require.Equal(t, successor, local)

	predecessorEvidence.PositiveRecorded = true
	require.NoError(t, fx.fc.SetCheckoutSEPVerifyEvidence(prev.intent, prev.remoteAttempt, predecessorEvidence))
	second, err := fx.fc.RecordCheckoutSEPAccounting(prev.intent, prev.remoteAttempt)
	require.NoError(t, err)
	require.Equal(t, receipt, second)
	_, err = fx.app.UseCases.FinancialCorePaymentResult.RecoverByGetPaymentStatus(ctx,
		financialcorepaymentresultuc.RecoverByGetPaymentStatusInput{PaymentAttemptID: prev.previous, Generation: 2})
	require.NoError(t, err)
	var applied, receipts, activations int
	require.NoError(t, fx.db.QueryRow(ctx, `
SELECT count(*) FILTER (WHERE applied_at IS NOT NULL),count(*) FILTER (WHERE financial_accounting_receipt_id IS NOT NULL)
FROM bnpl.payment_attempts WHERE contract_id=$1`, prev.contract).Scan(&applied, &receipts))
	require.Equal(t, 1, applied)
	require.Equal(t, 1, receipts)
	require.NoError(t, fx.db.QueryRow(ctx, `
SELECT count(*) FROM bnpl.credit_transactions WHERE reference_type='contract' AND reference_id=$1 AND reason_code='contract_activated'`, prev.contract).Scan(&activations))
	require.Equal(t, 1, activations)
	var after string
	require.NoError(t, fx.db.QueryRow(ctx, `SELECT financial_merchant_entitlement_id FROM bnpl.contracts WHERE id=$1`, prev.contract).Scan(&after))
	require.Equal(t, recognized, after)
}

// conflictingCheckoutAccountingFC changes only the returned receipt identity
// after FC has committed the primary allocation. The actual application and
// reconciliation persistence are still performed by the real BNPL runtime.
type conflictingCheckoutAccountingFC struct {
	*sepAdmissionBarrierFC
	conflictingReceiptID string
}

func (c *conflictingCheckoutAccountingFC) GetPaymentStatus(ctx context.Context, input extcheckoutpayment.GetPaymentStatusInput) (extcheckoutpayment.GetPaymentStatusResult, error) {
	result, err := c.Client.GetPaymentStatus(ctx, input)
	if err == nil && result.ReceiptFirstAccounting != nil {
		receipt := *result.ReceiptFirstAccounting
		receipt.ReceiptID = c.conflictingReceiptID
		result.ReceiptFirstAccounting = &receipt
	}
	return result, err
}
