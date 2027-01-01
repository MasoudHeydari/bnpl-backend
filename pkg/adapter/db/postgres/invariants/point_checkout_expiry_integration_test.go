//go:build development && integration

package invariants

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutsessionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/contractrp"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type pointExpiryQueryer interface {
	CanExpireUnconfirmedPointContract(context.Context, model.ContractID) (bool, error)
}

func verifyPointExpiryCandidate(
	t *testing.T,
	claim model.PointCheckoutFinancialConfirmation,
	withTx func(repo.TxHandler) error,
) {
	t.Helper()

	require.NoError(t, withTx(func(ctx context.Context, tx repo.Tx) error {
		q := contractrp.New().Tx(tx)
		_, err := q.LockByID(ctx, claim.ContractID)
		if err != nil {
			return err
		}

		expiryQ := q.(pointExpiryQueryer)
		safe, err := expiryQ.CanExpireUnconfirmedPointContract(ctx, claim.ContractID)
		require.NoError(t, err)
		require.True(t, safe, "unconfirmed no-upfront preparation can expire without an attempt")

		// The production claim fixture below needs its original attempt-free
		// state. Roll back the paid-mode simulation without bypassing any guard.
		_, err = tx.Exec(ctx, "SAVEPOINT paid_expiry_probe")
		if err != nil {
			return err
		}

		attemptID := seedLocalPointExpiryAttempt(t, ctx, tx, claim)
		safe, err = expiryQ.CanExpireUnconfirmedPointContract(ctx, claim.ContractID)
		require.NoError(t, err)
		require.True(t, safe, "an undispatched local initial-payment attempt may expire")

		// Even an elapsed lease cannot prove that the queued provider call
		// never executed. Either a reservation or stored FC identity is enough.
		for _, update := range []string{
			"financial_session_create_attempt_count = 1",
			"financial_session_create_lease_until = now() - interval '1 minute'",
			"financial_payment_intent_id = 'known-financial-intent'",
		} {
			_, err = tx.Exec(ctx, "SAVEPOINT unsafe_expiry_probe")
			require.NoError(t, err)
			_, err = tx.Exec(ctx, "UPDATE payment_attempts SET "+update+" WHERE id = $1", attemptID)
			require.NoError(t, err)
			safe, err := expiryQ.CanExpireUnconfirmedPointContract(ctx, claim.ContractID)
			require.NoError(t, err)
			require.False(t, safe, update)

			ids, err := q.ListDuePaymentPendingContractIDs(ctx, time.Now().UTC().Add(time.Hour), 0, 1)
			require.NoError(t, err)
			require.NotContains(t, ids, claim.ContractID, update)

			_, err = tx.Exec(ctx, "ROLLBACK TO SAVEPOINT unsafe_expiry_probe")
			require.NoError(t, err)
		}

		_, err = tx.Exec(ctx, "ROLLBACK TO SAVEPOINT paid_expiry_probe")
		return err
	}))
}

func seedLocalPointExpiryAttempt(
	t *testing.T,
	ctx context.Context,
	tx repo.Tx,
	claim model.PointCheckoutFinancialConfirmation,
) model.PaymentAttemptID {
	t.Helper()

	installmentID := model.InstallmentID(uuid.New())
	_, err := tx.Exec(
		ctx,
		`INSERT INTO installments (
			id, decision_id, contract_id, customer_id, merchant_profile_id, installment_order, currency,
			principal_amount_minor, total_amount_minor, due_at, status, collections_policy_id,
			collections_policy_version, collections_default_after_days
		) SELECT $1,decision_id,id,customer_id,merchant_profile_id,1,'IRR',100,100,now(),'offered',
			'collections_default','v3',90 FROM contracts WHERE id=$2`,
		installmentID,
		claim.ContractID,
	)
	require.NoError(t, err)

	attemptID := model.PaymentAttemptID(uuid.New())
	_, err = tx.Exec(
		ctx,
		`INSERT INTO payment_attempts (
			id,contract_id,installment_id,amount_minor,currency,purpose,success_return_url,failure_return_url,
			cancel_return_url,state,channel,idempotency_key,request_fingerprint
		) VALUES($1,$2,$3,100,'IRR','checkout_first_installment',
			'https://checkout.test','https://checkout.test','https://checkout.test','created','gateway',
			'expiry-fixture','sha256:' || repeat('a',64))`,
		attemptID,
		claim.ContractID,
		installmentID,
	)
	require.NoError(t, err)

	_, err = tx.Exec(
		ctx,
		`INSERT INTO payment_attempt_items(payment_attempt_id,item_type,source_id,amount_minor,effect)
		VALUES($1,'principal',$2,100,'debit')`,
		attemptID,
		installmentID,
	)
	require.NoError(t, err)

	return attemptID
}

func verifyPointExpiryBatchWithOlderClaim(
	t *testing.T,
	f *securityFixture,
	preparation repo.PointCheckoutPreparation,
	proof model.PointActivationEvidence,
	claimed model.PointCheckoutFinancialConfirmation,
	withTx func(repo.TxHandler) error,
) {
	t.Helper()

	unclaimed := model.PointCheckoutFinancialConfirmation{
		DecisionID: model.DecisionID(uuid.New()), ContractID: model.ContractID(uuid.New()),
		Destination: proof.SettlementDestination,
	}
	preparation.CustomerID = model.CustomerID(uuid.New())
	preparation.CommandID = uuid.New()
	preparation.Token = model.CheckoutSessionToken("cs_" + "b5777ef8b82c4ef29265a1d46590fd02" + "bf4201a4881243bcb06c4ff55a7ad7db")
	preparation.Now = time.Now().UTC()
	preparation.ExpiresAt = preparation.Now.Add(time.Minute)
	_, err := f.admin.Exec(
		f.ctx,
		`WITH owner AS (INSERT INTO bnpl.credit_owners(national_code) VALUES ('1000000014') RETURNING id)
		INSERT INTO bnpl.customer_profiles(id,external_subject_id,external_customer_id,credit_owner_id,jurisdiction,status)
		SELECT $1,$2,$3,id,'IR','active' FROM owner`,
		preparation.CustomerID,
		uuid.New(),
		uuid.New(),
	)
	require.NoError(t, err)

	err = withTx(func(ctx context.Context, tx repo.Tx) error {
		checkoutQ := checkoutsessionrp.New().Tx(tx).(repo.CheckoutSessionPointTxQueryer)
		var err error
		unclaimed.Source, err = checkoutQ.PreparePointCheckout(ctx, preparation)
		return err
	})
	require.NoError(t, err)
	seedPointFinancialCommitment(t, f, unclaimed, proof, withTx)

	require.NoError(t, withTx(func(ctx context.Context, tx repo.Tx) error {
		q := contractrp.New().Tx(tx)
		ids, err := q.ListDuePaymentPendingContractIDs(ctx, time.Now().UTC().Add(time.Hour), 0, 1)
		require.NoError(t, err)
		require.Equal(t, []model.ContractID{unclaimed.ContractID}, ids, "the older claimed contract must not consume the batch")

		_, err = q.LockByID(ctx, claimed.ContractID)
		if err != nil {
			return err
		}

		expiryQ := q.(pointExpiryQueryer)
		safe, err := expiryQ.CanExpireUnconfirmedPointContract(ctx, claimed.ContractID)
		require.NoError(t, err)
		require.False(t, safe, "the transaction recheck must protect a claim even if it appeared after listing")
		return nil
	}))
}
