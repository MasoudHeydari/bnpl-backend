//go:build development && integration

package invariants

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/paymentattemptrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestCheckoutCreateReservationFreezesExactCommandPostgreSQL(t *testing.T) {
	f := newFixture(t, true)
	attemptID := model.PaymentAttemptID(uuid.New())
	key, obligation := uuid.NewString(), uuid.NewString()
	const returnURL = "https://bnpl.example/return"
	var expiresAt time.Time
	var externalID uuid.UUID
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT expires_at FROM contracts WHERE id=$1", f.contract).Scan(&expiresAt))
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT external_customer_id FROM customer_profiles WHERE id=$1", f.customer).Scan(&externalID))

	tx, err := f.pool.Pool.Begin(f.ctx)
	require.NoError(t, err)
	_, err = tx.Exec(f.ctx, `INSERT INTO payment_attempts(
	id, contract_id, installment_id, amount_minor, currency, purpose, state, channel,
	idempotency_key, request_fingerprint, financial_collection_obligation_id,
	success_return_url, failure_return_url, cancel_return_url
) VALUES($1,$2,$3,100,'IRR','checkout_first_installment','created','gateway',$4,$5,$6,$7,$7,$7)`,
		attemptID, f.contract, f.installment, key, "sha256:"+strings.Repeat("0", 64), obligation, returnURL)
	require.NoError(t, err)
	_, err = tx.Exec(f.ctx, `INSERT INTO payment_attempt_items(payment_attempt_id,item_type,source_id,amount_minor,effect)
VALUES($1,'principal',$2,100,'debit')`, attemptID, f.installment)
	require.NoError(t, err)
	require.NoError(t, tx.Commit(f.ctx))

	version := int64(1)
	command := extcheckoutpayment.CreateCheckoutPaymentInput{
		SourceType: "bnpl_contract", SourceID: f.contract.String(), SourceVersion: &version,
		IdempotencyKey: key, CollectionObligationID: obligation, AmountMinor: 100, Currency: "IRR",
		PayerType: "customer", PayerID: externalID.String(), PayeeType: "platform",
		ProviderCode: "", ProviderCodeFrozen: true,
		SuccessReturnURL: returnURL, FailureReturnURL: returnURL, CancelReturnURL: returnURL,
		Description: "checkout command", ExpiresAt: expiresAt.UTC(),
	}
	encode := func(value extcheckoutpayment.CreateCheckoutPaymentInput) json.RawMessage {
		t.Helper()
		raw, err := json.Marshal(value)
		require.NoError(t, err)
		return raw
	}
	attempts := paymentattemptrp.New()
	reserve := func(raw json.RawMessage, at time.Time) (model.PaymentAttempt, error) {
		var result model.PaymentAttempt
		err := f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				q := attempts.Tx(tx)
				var err error
				result, err = q.ReserveCheckoutFinancialSessionCreate(ctx, attemptID, raw, model.MaxFinancialSessionCreateAttempts, at)
				return err
			})
		})
		return result, err
	}
	now := time.Now().UTC()
	wrong := command
	wrong.AmountMinor++
	_, err = reserve(encode(wrong), now)
	require.Error(t, err)
	var count int
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT financial_session_create_attempt_count FROM payment_attempts WHERE id=$1", attemptID).Scan(&count))
	require.Zero(t, count)

	first, err := reserve(encode(command), now)
	require.NoError(t, err)
	require.Equal(t, 1, first.FinancialSessionCreateAttemptCount)
	var persisted extcheckoutpayment.CreateCheckoutPaymentInput
	require.NoError(t, json.Unmarshal(first.FinancialSessionCreateRequest, &persisted))
	require.Equal(t, command, persisted)
	require.NotNil(t, first.FinancialSessionCreateLeaseToken)

	// Exact repeat during the active lease must not reserve another call.
	_, err = reserve(encode(command), now)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	recoveryTime := now.Add(model.FinancialSessionCreateLeaseDuration + time.Second)
	changedProvider := command
	changedProvider.ProviderCode = "changed-default"
	_, err = reserve(encode(changedProvider), recoveryTime)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	changedPayee := command
	changedPayee.PayeeType, changedPayee.PayeeID = "merchant", uuid.NewString()
	_, err = reserve(encode(changedPayee), recoveryTime)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	second, err := reserve(encode(command), recoveryTime)
	require.NoError(t, err)
	require.Equal(t, 2, second.FinancialSessionCreateAttemptCount)
	require.NoError(t, json.Unmarshal(second.FinancialSessionCreateRequest, &persisted))
	require.Equal(t, command, persisted)
	require.NotEqual(t, first.FinancialSessionCreateLeaseToken, second.FinancialSessionCreateLeaseToken)
	require.False(t, second.FinancialOutcomeResolved)
	require.Nil(t, second.FinancialPaymentIntentID)

	_, err = f.pool.Pool.Exec(f.ctx, "UPDATE payment_attempts SET financial_session_create_request=NULL WHERE id=$1", attemptID)
	assertViolation(t, err, "BN004")
	_, err = f.pool.Pool.Exec(f.ctx, "UPDATE payment_attempts SET financial_session_create_request=jsonb_set(financial_session_create_request,'{ProviderCode}', '\"late-change\"') WHERE id=$1", attemptID)
	assertViolation(t, err, "BN004")
}
