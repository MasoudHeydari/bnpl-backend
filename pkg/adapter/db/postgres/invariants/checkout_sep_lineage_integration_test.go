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
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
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

	buyerCommandID := uuid.New()
	operationID := commandreceipt.CheckoutSepRetryAdmissionCommandID(attemptID, buyerCommandID)
	command := commandreceipt.CheckoutSepRetryIntent{
		ClientCommandID: buyerCommandID,
		CustomerID:      model.CustomerID(f.customer), ContractID: model.ContractID(f.contract),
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
	attempts := paymentattemptrp.New()
	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			attemptsQ := attempts.Tx(tx)
			_, err := attemptsQ.CloseCheckoutSepPredecessor(ctx, attemptID, operationID, now)
			return err
		})
	}))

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

	// Admission is immutable; an ordinary retry still cannot bypass the
	// unresolved predecessor. Only the exact admitted successor may coexist.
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

	// A later observation cannot silently retarget the admitted predecessor.
	_, err = f.pool.Pool.Exec(f.ctx, "UPDATE payment_attempts SET financial_payment_attempt_id=$2 WHERE id=$1", attemptID, uuid.NewString())
	assertViolation(t, err, "BN004")

	createReplacement := func(id model.PaymentAttemptID, grant uuid.UUID, debt string, itemSource uuid.UUID, positiveBefore bool) error {
		tx, err := f.pool.Pool.Begin(f.ctx)
		if err != nil {
			return err
		}

		defer tx.Rollback(f.ctx)
		if positiveBefore {
			_, err = tx.Exec(f.ctx, "UPDATE payment_attempts SET financial_paid_at=now() WHERE id=$1", attemptID)
			if err != nil {
				return err
			}
		}

		_, err = tx.Exec(f.ctx, `INSERT INTO payment_attempts (
	id,contract_id,installment_id,amount_minor,currency,purpose,state,channel,idempotency_key,request_fingerprint,
	success_return_url,failure_return_url,cancel_return_url,retry_of_attempt_id,replacement_sep_admission_command_id,
	financial_collection_obligation_id
) VALUES ($1,$2,$3,100,'IRR','checkout_first_installment','created','gateway',$4,$5,
 'https://bnpl.example/success','https://bnpl.example/failure','https://bnpl.example/cancel',$6,$7,$8)`,
			id, f.contract, f.installment, uuid.NewString(), "sha256:"+strings.Repeat("0", 64), attemptID, grant, debt)
		if err != nil {
			return err
		}

		_, err = tx.Exec(f.ctx, `INSERT INTO payment_attempt_items(payment_attempt_id,item_type,source_id,amount_minor,effect)
VALUES($1,'principal',$2,100,'debit')`, id, itemSource)
		if err != nil {
			return err
		}

		return tx.Commit(f.ctx)
	}

	assertViolation(t, createReplacement(model.PaymentAttemptID(uuid.New()), wrong.Consent.OperationID, obligation, f.installment, false), "BN003")
	assertViolation(t, createReplacement(model.PaymentAttemptID(uuid.New()), operationID, uuid.NewString(), f.installment, false), "BN004")
	assertViolation(t, createReplacement(model.PaymentAttemptID(uuid.New()), operationID, obligation, uuid.New(), false), "BN004")
	// Positive receipt evidence prevents a new successor even before financial
	// accounting is applied. Roll back this synthetic observation afterwards.
	assertViolation(t, createReplacement(model.PaymentAttemptID(uuid.New()), operationID, obligation, f.installment, true), "BN003")

	var successor model.PaymentAttempt
	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			attemptsQ := attempts.Tx(tx)
			var err error
			successor, err = attemptsQ.CreateSepReplacementWithItems(ctx, attemptID, operationID, uuid.NewString(), now)
			return err
		})
	}))
	successorID := successor.ID
	require.Len(t, successor.Items, len(historical.Items))
	require.Equal(t, historical.Items[0].SourceID, successor.Items[0].SourceID)
	require.Equal(t, historical.Items[0].AmountMinor, successor.Items[0].AmountMinor)
	assertViolation(t, createReplacement(model.PaymentAttemptID(uuid.New()), operationID, obligation, f.installment, false), "BN003")

	var current model.PaymentAttempt
	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			attemptsQ := attempts.Tx(tx)
			var err error
			current, err = attemptsQ.GetByContractIDAndPurposeWithItems(ctx, model.ContractID(f.contract), model.CheckoutFirstInstallmentFinancialCorePaymentPurpose)
			return err
		})
	}))
	require.Equal(t, successorID, current.ID)
	require.Equal(t, attemptID, *current.RetryOfAttemptID)
	require.Equal(t, operationID, *current.ReplacementSepAdmissionCommandID)
	require.Equal(t, obligation, *current.FinancialCollectionObligationID)
	require.False(t, current.CanReserveFinancialSessionCreate(), "admitted successor must never use ordinary CreateCheckoutPayment")
	require.Nil(t, current.FinancialPaymentIntentID)
	require.False(t, current.FinancialOutcomeResolved)
	err = f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			attemptsQ := attempts.Tx(tx)
			_, err := attemptsQ.IncrementFinancialSessionCreateAttemptCount(ctx, successorID, model.MaxFinancialSessionCreateAttempts, now)
			return err
		})
	})
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "legacy session creation reservation must reject the admitted successor: %v", err)
	var unresolvedCount, customerActionCount int
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT
	count(*) FILTER (WHERE NOT financial_outcome_resolved),
	count(*) FILTER (WHERE closed_by_sep_admission_command_id IS NULL AND state IN ('created','submitted','reconciliation_required'))
FROM payment_attempts WHERE installment_id=$1`, f.installment).Scan(&unresolvedCount, &customerActionCount))
	require.Equal(t, 2, unresolvedCount)
	require.Equal(t, 1, customerActionCount)

	// Positive provider evidence is a durable debt fence, not a paid attempt.
	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			attemptsQ := attempts.Tx(tx)
			if err := attemptsQ.RecordCheckoutPositiveEvidence(ctx, attemptID, now); err != nil {
				return err
			}
			blocked, err := attemptsQ.HasCheckoutPositiveEvidence(ctx, successorID)
			require.True(t, blocked)
			return err
		})
	}))
	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		attemptsQ := attempts.Conn(conn)
		blocked, err := attemptsQ.HasCheckoutPositiveEvidence(ctx, successorID)
		require.True(t, blocked)
		return err
	}))
	var resolvedObservation bool
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT financial_paid_at IS NULL AND NOT financial_outcome_resolved AND state='submitted' FROM payment_attempts WHERE id=$1`, attemptID).Scan(&resolvedObservation))
	require.True(t, resolvedObservation)
	_, err = f.pool.Pool.Exec(f.ctx, "UPDATE payment_attempts SET financial_positive_observed_at=NULL WHERE id=$1", attemptID)
	assertViolation(t, err, "BN004")

	// Bind primary accounting to the actual predecessor, independently from
	// the successor. Replaying the same receipt is idempotent.
	primaryReceipt := uuid.New()
	bind := func(id model.PaymentAttemptID, receipt uuid.UUID, at time.Time) error {
		return f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				attemptsQ := attempts.Tx(tx)
				_, err := attemptsQ.BindCheckoutAccountingReceipt(ctx, id, receipt, at, now)
				return err
			})
		})
	}
	require.NoError(t, bind(attemptID, primaryReceipt, now))
	require.NoError(t, bind(attemptID, primaryReceipt, now))
	require.True(t, cerr.IsCode(bind(attemptID, uuid.New(), now), cerr.CodeConflict))
	require.True(t, cerr.IsCode(bind(attemptID, primaryReceipt, now.Add(time.Second)), cerr.CodeConflict))
	_, err = f.pool.Pool.Exec(f.ctx, "UPDATE payment_attempts SET financial_accounting_receipt_id=$2 WHERE id=$1", attemptID, uuid.New())
	assertViolation(t, err, "BN004")
	_, err = f.pool.Pool.Exec(f.ctx, "UPDATE payment_attempts SET financial_accounted_at=NULL WHERE id=$1", attemptID)
	assertViolation(t, err, "BN004")
	// Simulate a persisted response for the already-authorized successor only
	// in this isolated invariant test. It cannot own another primary receipt.
	_, err = f.pool.Pool.Exec(f.ctx, `UPDATE payment_attempts SET
      financial_payment_intent_id=$2,financial_payment_attempt_id=$3,financial_payment_session_id=$4,
      state='submitted',submitted_at=now() WHERE id=$1`,
		successorID, uuid.NewString(), uuid.NewString(), uuid.NewString())
	require.NoError(t, err)
	require.True(t, cerr.IsCode(bind(successorID, uuid.New(), now), cerr.CodeConflict))
	require.True(t, cerr.IsCode(bind(successorID, primaryReceipt, now), cerr.CodeConflict))
	var receipts, applied int
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT count(*) FILTER (WHERE financial_accounting_receipt_id IS NOT NULL),
      count(*) FILTER (WHERE applied_at IS NOT NULL OR state='succeeded') FROM payment_attempts WHERE installment_id=$1`, f.installment).Scan(&receipts, &applied))
	require.Equal(t, 1, receipts)
	require.Zero(t, applied, "receipt binding is not itself BNPL application")
}
