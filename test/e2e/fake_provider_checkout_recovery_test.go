//go:build e2e && development

package e2e_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/event/audit"
	"github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financialcorepaymentresultuc"
)

func TestE2E_FakeProviderCheckoutGetOnlyRecovery(t *testing.T) {
	fixture := confirmOnboardedFakeProviderCheckout(t)
	before := readFakeCheckoutRecoveryState(t, fixture)
	require.Equal(t, model.PaymentPendingContractStatus, before.contractStatus)
	require.NotEqual(t, model.PaidInstallmentStatus, before.installmentStatus)
	require.Zero(t, before.exposure)
	require.Zero(t, before.increaseCount)
	require.Zero(t, before.activationCount)
	require.Zero(t, before.recoveryInboxCount)

	recoverByGet := fixture.app.UseCases.FinancialCorePaymentResult.RecoverByGetPaymentStatus
	input := financialcorepaymentresultuc.RecoverByGetPaymentStatusInput{PaymentAttemptID: fixture.attemptID, Generation: 1}
	inFlight, err := recoverByGet(fixture.ctx, input)
	require.ErrorIs(t, err, financialcorepaymentresultuc.ErrPaymentStillInFlight)
	require.True(t, inFlight.StillInFlight)
	require.Empty(t, inFlight.PaymentStatus)
	require.Equal(t, before, readFakeCheckoutRecoveryState(t, fixture))

	// Change only the Financial Core fixture state. No broker or event helper
	// is involved; BNPL must recover success from its own authoritative Get.
	require.NoError(t, fixture.fc.SetCheckoutOutcome(fixture.paymentIntentID, checkoutpayment.SucceededPaymentStatus))
	first, err := recoverByGet(fixture.ctx, input)
	require.NoError(t, err)
	require.Equal(t, financialcorepaymentresultuc.ProcessResultPaymentApplied, first.Result)
	require.Equal(t, model.SucceededFinancialPaymentResultStatus, first.PaymentStatus)

	applied := readFakeCheckoutRecoveryState(t, fixture)
	require.Equal(t, model.ActiveContractStatus, applied.contractStatus)
	require.Equal(t, model.SucceededPaymentAttemptState, applied.attemptState)
	require.Equal(t, model.PaidInstallmentStatus, applied.installmentStatus)
	require.Positive(t, applied.paidAmount)
	require.False(t, applied.paidAt.IsZero())
	require.Positive(t, applied.exposure)
	require.Equal(t, applied.exposure, applied.amountIncreased)
	require.Equal(t, 1, applied.increaseCount)
	require.Equal(t, 1, applied.activationCount)
	require.Equal(t, 1, applied.recoveryInboxCount)

	replay, err := recoverByGet(fixture.ctx, input)
	require.NoError(t, err)
	require.Equal(t, financialcorepaymentresultuc.ProcessResultEventAlreadyProcessed, replay.Result)
	require.Equal(t, model.SucceededFinancialPaymentResultStatus, replay.PaymentStatus)
	require.Equal(t, applied, readFakeCheckoutRecoveryState(t, fixture))

	input.Generation++
	later, err := recoverByGet(fixture.ctx, input)
	require.NoError(t, err)
	require.Equal(t, financialcorepaymentresultuc.ProcessResultAlreadyApplied, later.Result)
	require.Equal(t, model.SucceededFinancialPaymentResultStatus, later.PaymentStatus)
	applied.recoveryInboxCount++
	require.Equal(t, applied, readFakeCheckoutRecoveryState(t, fixture))

	finished := callPaymentLinkAcceptance(t, fixture.engine, paymentLinkAcceptanceRequest{
		method: http.MethodGet, path: fixture.path, auth: fixture.auth, status: http.StatusOK,
	})
	require.Equal(t, model.CompletedCheckoutSessionStatus, finished.Status)
}

type checkoutRecoveryState struct {
	contractStatus     model.ContractStatus
	attemptState       model.PaymentAttemptState
	installmentStatus  model.InstallmentStatus
	paidAmount         uint64
	paidAt             time.Time
	exposure           uint64
	increaseCount      int
	amountIncreased    uint64
	activationCount    int
	recoveryInboxCount int
}

func readFakeCheckoutRecoveryState(t *testing.T, fixture fakeProviderCheckoutFixture) checkoutRecoveryState {
	t.Helper()

	var state checkoutRecoveryState
	var paidAt *time.Time
	err := fixture.db.QueryRow(
		fixture.ctx,
		`
		SELECT c.status, p.state, i.status, i.paid_amount_minor, i.paid_at,
			a.exposure_amount_minor, tx.count, tx.amount,
			(SELECT count(*) FROM bnpl.integration_outbox
			  WHERE event_type = $3
			    AND payload #>> '{data,action}' = 'contract.activate_from_checkout_payment'
			    AND payload #>> '{data,resource,id}' = c.id::text),
			(SELECT count(*) FROM bnpl.integration_inbox
			  WHERE event_type = $4 AND external_reference = p.financial_payment_intent_id
			    AND source_service = $5 AND status = 'processed')
		FROM bnpl.contracts c
		JOIN bnpl.payment_attempts p ON p.contract_id = c.id
		JOIN bnpl.installments i ON i.contract_id = c.id AND i.installment_order = 1
		JOIN bnpl.credit_accounts a ON a.id = c.credit_account_id
		CROSS JOIN LATERAL (
			SELECT count(*), coalesce(sum(amount_minor), 0)::bigint AS amount
			FROM bnpl.credit_transactions
			WHERE credit_account_id = a.id AND reference_id = c.id
			  AND reference_type = 'contract' AND type = 'exposure_increased'
		) tx
		WHERE c.id = $1 AND p.id = $2
		`,
		fixture.contractID,
		fixture.attemptID,
		audit.EventType,
		financialcorepaymentresultuc.PaymentStatusRecoveryEventType,
		financialcorepaymentresultuc.PaymentStatusRecoverySourceService,
	).Scan(
		&state.contractStatus,
		&state.attemptState,
		&state.installmentStatus,
		&state.paidAmount,
		&paidAt,
		&state.exposure,
		&state.increaseCount,
		&state.amountIncreased,
		&state.activationCount,
		&state.recoveryInboxCount,
	)
	require.NoError(t, err)
	if paidAt != nil {
		state.paidAt = paidAt.UTC()
	}

	return state
}
