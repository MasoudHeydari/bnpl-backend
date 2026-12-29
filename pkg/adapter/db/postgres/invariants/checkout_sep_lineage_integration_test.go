//go:build development && integration

package invariants

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financialcommandexecutionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/paymentattemptrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestCheckoutSepLineageDoesNotResolveHistoricalPayment(t *testing.T) {
	f := newFixture(t, true)
	attemptID := model.PaymentAttemptID(uuid.New())
	obligation, intentID, providerAttempt, sessionID := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	const link = "https://financial.example/payment"
	tx, err := f.pool.Pool.Begin(f.ctx)
	require.NoError(t, err)
	defer tx.Rollback(f.ctx)
	_, err = tx.Exec(f.ctx, `INSERT INTO payment_attempts (
	id, contract_id, installment_id, amount_minor, currency, purpose, state, channel, idempotency_key, request_fingerprint,
	success_return_url, failure_return_url, cancel_return_url, submitted_at,
	financial_collection_obligation_id, financial_payment_intent_id, financial_payment_attempt_id, financial_payment_session_id, payment_url
) VALUES ($1,$2,$3,100,'IRR','checkout_first_installment','submitted','gateway',$4,$5,
 'https://bnpl.example/success','https://bnpl.example/failure','https://bnpl.example/cancel',now(),$6,$7,$8,$9,$10)`,
		attemptID, f.contract, f.installment, uuid.NewString(), "sha256:"+strings.Repeat("0", 64),
		obligation, intentID, providerAttempt, sessionID, link)
	require.NoError(t, err)
	_, err = tx.Exec(f.ctx, `INSERT INTO payment_attempt_items(payment_attempt_id,item_type,source_id,amount_minor,effect)
VALUES($1,'principal',$2,100,'debit')`, attemptID, f.installment)
	require.NoError(t, err)
	require.NoError(t, tx.Commit(f.ctx))

	operationID := commandreceipt.CheckoutSepRetryAdmissionCommandID(attemptID)
	command := commandreceipt.CheckoutSepRetryIntent{
		CustomerID: model.CustomerID(f.customer), ContractID: model.ContractID(f.contract),
		InstallmentID: model.InstallmentID(f.installment), PredecessorID: attemptID,
		CollectionObligationID: obligation, PreviousIntentID: intentID, PreviousAttemptID: providerAttempt,
		AmountMinor: 100, Currency: model.IRRCurrency,
		Consent: model.SepRetryConsent{
			OperationID: operationID, Mode: model.SepRetryNeverDispatched, DisclosureVersion: "sep-never-dispatched-v1",
			EvidenceSHA256: strings.Repeat("a", 64), Confirmed: true,
		},
	}
	store := financialcommandexecutionrp.New()
	now := time.Now().UTC()
	receipt := model.SepRetryAdmission{
		ID: uuid.NewString(), PreviousPaymentAttemptID: providerAttempt, AcceptedAt: now,
		Mode: command.Consent.Mode, Status: model.SepRetryRecordedUnconsumed,
	}
	closeCustomerAction := func(id uuid.UUID) error {
		_, err := f.pool.Pool.Exec(f.ctx, "UPDATE payment_attempts SET closed_by_sep_admission_command_id=$2 WHERE id=$1", attemptID, id)
		return err
	}

	// A real journal row is not sufficient until it contains authoritative
	// admission evidence for this exact debt and predecessor.
	wrong := command
	wrong.Consent.OperationID = uuid.New()
	wrong.AmountMinor = 101
	_, err = commandreceipt.RunExclusive(f.ctx, f.pool, store, commandreceipt.ExecutionRequest{
		CommandID: wrong.Consent.OperationID, Operation: commandreceipt.CheckoutSepRetryAdmissionOperation,
		Intent: wrong, Clock: adapterclock.NewSystem(time.UTC, time.UTC),
	}, func(context.Context) (model.SepRetryAdmission, error) { return receipt, nil })
	require.NoError(t, err)
	assertViolation(t, closeCustomerAction(wrong.Consent.OperationID), "BN004")

	_, err = commandreceipt.RunExclusive(f.ctx, f.pool, store, commandreceipt.ExecutionRequest{
		CommandID: operationID, Operation: commandreceipt.CheckoutSepRetryAdmissionOperation,
		Intent: command, Clock: adapterclock.NewSystem(time.UTC, time.UTC),
	}, func(context.Context) (model.SepRetryAdmission, error) { return receipt, nil })
	require.NoError(t, err)
	_, err = f.pool.Pool.Exec(f.ctx, `UPDATE payment_attempts SET closed_by_sep_admission_command_id=$2,
	state='failed',financial_outcome_resolved=true,failed_at=now(),failure_code='invented' WHERE id=$1`, attemptID, operationID)
	assertViolation(t, err, "BN004")
	require.NoError(t, closeCustomerAction(operationID))

	attempts := paymentattemptrp.New()
	var historical model.PaymentAttempt
	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			attemptsQ := attempts.Tx(tx)
			var err error
			historical, err = attemptsQ.GetByIDWithItems(ctx, attemptID)
			return err
		})
	}))
	require.NotNil(t, historical.ClosedBySepAdmissionCommandID)
	require.Equal(t, operationID, *historical.ClosedBySepAdmissionCommandID)
	require.Nil(t, historical.ReplacementSepAdmissionCommandID)
	require.False(t, historical.FinancialOutcomeResolved)
	require.Equal(t, model.SubmittedPaymentAttemptState, historical.State)
	require.Equal(t, providerAttempt, *historical.FinancialPaymentAttemptID)
	require.Equal(t, sessionID, *historical.FinancialPaymentSessionID)
	require.Equal(t, link, *historical.PaymentURL)
	require.True(t, historical.BlocksNewPaymentAttempt(), "legacy economic guard must remain intact")
	require.False(t, historical.CanReserveFinancialSessionCreate())
	require.Len(t, historical.Items, 1)

	// Admission is immutable, and ordinary replacement/legacy retry cannot
	// bypass the still-active financial guard. Phase 10 must add its exact
	// authorized successor path rather than weaken this invariant.
	_, err = f.pool.Pool.Exec(f.ctx, "UPDATE payment_attempts SET closed_by_sep_admission_command_id=NULL WHERE id=$1", attemptID)
	assertViolation(t, err, "BN004")
	assertViolation(t, closeCustomerAction(wrong.Consent.OperationID), "BN004")
	_, err = f.pool.Pool.Exec(f.ctx, `INSERT INTO payment_attempts (
	contract_id, installment_id, amount_minor, currency, purpose, state, channel, idempotency_key, request_fingerprint,
	success_return_url, failure_return_url, cancel_return_url, retry_of_attempt_id
) VALUES ($1,$2,100,'IRR','checkout_first_installment','created','gateway',$3,$4,
 'https://bnpl.example/success','https://bnpl.example/failure','https://bnpl.example/cancel',$5)`,
		f.contract, f.installment, uuid.NewString(), "sha256:"+strings.Repeat("0", 64), attemptID)
	assertViolation(t, err, "BN003")
}
