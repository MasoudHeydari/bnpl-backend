//go:build development && integration

package invariants

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// TestCreditOwnerCheckoutClaimIsExclusive proves that two phone accounts for
// one national code may open concurrent checkouts but cannot enter two financial
// confirmations concurrently, even if the products are different. The uniqueness guarantee comes from PostgreSQL.
func TestCreditOwnerCheckoutClaimIsExclusive(t *testing.T) {
	f := newFixture(t, true)
	ctx := f.ctx
	var ownerID, externalMerchantID, merchantID uuid.UUID
	err := f.pool.Pool.QueryRow(ctx, `
SELECT cp.credit_owner_id, mp.external_merchant_id, mp.id
FROM customer_profiles cp
CROSS JOIN merchant_profiles mp
WHERE cp.id=$1 LIMIT 1`, f.customer).Scan(&ownerID, &externalMerchantID, &merchantID)
	require.NoError(t, err)

	outletID := uuid.New()
	f.exec(
		t,
		`INSERT INTO merchant_outlets
(id,merchant_profile_id,external_merchant_id,external_outlet_id,status,presences,jurisdiction)
VALUES($1,$2,$3,$4,'active','["VIRTUAL"]','IR')`,
		outletID,
		merchantID,
		externalMerchantID,
		uuid.New(),
	)

	secondCustomerID := uuid.New()
	f.exec(
		t,
		`INSERT INTO customer_profiles
(id,external_subject_id,external_customer_id,credit_owner_id,jurisdiction,status)
VALUES($1,$2,$3,$4,'IR','active')`,
		secondCustomerID,
		uuid.New(),
		uuid.New(),
		ownerID,
	)
	var creditAccountID uuid.UUID
	err = f.pool.Pool.QueryRow(ctx, `
SELECT id FROM credit_accounts WHERE customer_id=$1`, f.customer).Scan(&creditAccountID)
	require.NoError(t, err)

	// Merely creating customer B must not give it visibility of credit A.
	var enrolledCredit uuid.UUID
	err = f.pool.Pool.QueryRow(ctx, `
SELECT credit_account_id FROM customer_credit_enrollments WHERE customer_id=$1`, secondCustomerID).Scan(&enrolledCredit)
	require.ErrorIs(t, err, pgx.ErrNoRows)

	// B cannot obtain a second pay-in-installments credit row for the same
	// legal person, regardless of its distinct CRS and Identity identifiers.
	_, err = f.pool.Pool.Exec(ctx, `
INSERT INTO credit_accounts (customer_id, currency, credit_kind, status, effective_from)
VALUES ($1, 'IRR', 'pay_in_installments', 'active', now())`, secondCustomerID)
	var duplicateCredit *pgconn.PgError
	require.ErrorAs(t, err, &duplicateCredit)
	require.Equal(t, "uq_credit_accounts_owner_gen_currency_kind", duplicateCredit.ConstraintName)

	// B explicitly requests access to the existing person credit.
	f.exec(
		t,
		`INSERT INTO customer_credit_enrollments
(customer_id,credit_account_id,credit_owner_id) VALUES($1,$2,$3)`,
		secondCustomerID,
		creditAccountID,
		ownerID,
	)
	err = f.pool.Pool.QueryRow(ctx, `
SELECT credit_account_id FROM customer_credit_enrollments WHERE customer_id=$1`, secondCustomerID).Scan(&enrolledCredit)
	require.NoError(t, err)
	require.Equal(t, creditAccountID, enrolledCredit)

	newCheckout := func(customerID uuid.UUID, label string, kind any) error {
		const op = "invariants.TestCreditOwnerCheckoutClaimIsExclusive.newCheckout"
		publicToken := "cs_" + strings.Repeat(label, 64)
		_, err := f.pool.Pool.Exec(
			ctx,
			`
INSERT INTO checkout_sessions (
 public_token,origin,merchant_profile_id,merchant_outlet_id,purchase_channel,
 idempotency_key,merchant_order_id,customer_id,
 return_destination,return_url,requested_amount_minor,currency,status,expires_at,selected_credit_kind
) VALUES($1,'external_partner',$2,$3,'online',$4,$5,$6,'merchant','https://example.test/return',
 1000000,'IRR','open',now()+interval '30 minutes',$7)`,
			publicToken,
			merchantID,
			outletID,
			fmt.Sprintf("checkout-%s", label),
			fmt.Sprintf("order-%s", label),
			customerID,
			kind,
		)
		if err != nil {
			return fmt.Errorf("%s: insert checkout session: %w", op, err)
		}

		return nil
	}

	// A Checkout that asks for an unenrolled credit kind must not reserve the
	// entire legal person's purchase slot.
	require.NoError(t, newCheckout(secondCustomerID, "c", model.PayNextMonthCreditKind))
	var monthlyClaims int
	err = f.pool.Pool.QueryRow(ctx, `SELECT count(*) FROM credit_owner_checkout_claims
WHERE checkout_session_id = (SELECT id FROM checkout_sessions WHERE public_token=$1)`,
		"cs_"+strings.Repeat("c", 64),
	).Scan(&monthlyClaims)
	require.NoError(t, err)
	require.Zero(t, monthlyClaims)

	// Opening and binding a second account does not reserve anything.
	require.NoError(t, newCheckout(f.customer, "a", nil))
	require.NoError(t, newCheckout(secondCustomerID, "b", nil))
	var openClaims int
	err = f.pool.Pool.QueryRow(ctx, `SELECT count(*) FROM credit_owner_checkout_claims
WHERE credit_owner_id=$1 AND released_at IS NULL`, ownerID).Scan(&openClaims)
	require.NoError(t, err)
	require.Zero(t, openClaims)

	confirm := func(label string) error {
		_, err := f.pool.Pool.Exec(ctx, `UPDATE checkout_sessions
SET status='confirming', confirmation_attempt_id=gen_random_uuid() WHERE public_token=$1`,
			"cs_"+strings.Repeat(label, 64))
		return err
	}
	require.NoError(t, confirm("a"))
	_, err = f.pool.Pool.Exec(ctx, `UPDATE credit_owner_checkout_claims
SET released_at=now() WHERE credit_owner_id=$1 AND released_at IS NULL`, ownerID)
	assertViolation(t, err, "23514")
	err = confirm("b")
	var pgError *pgconn.PgError
	require.ErrorAs(t, err, &pgError)
	require.Equal(t, "23505", pgError.Code)
	require.Equal(t, "credit_owner_checkout_in_progress", pgError.ConstraintName)
	var status string
	err = f.pool.Pool.QueryRow(ctx, `SELECT status FROM checkout_sessions WHERE public_token=$1`,
		"cs_"+strings.Repeat("b", 64)).Scan(&status)
	require.NoError(t, err)
	require.Equal(t, "open", status)

	// Safe pre-contract reopen is not financial ambiguity. It releases only
	// the exact old claim and can later acquire a new one for that session.
	f.exec(t, `UPDATE checkout_sessions SET status='open', confirmation_attempt_id=NULL
WHERE public_token=$1`, "cs_"+strings.Repeat("a", 64))
	require.NoError(t, confirm("b"))
	require.ErrorAs(t, confirm("a"), &pgError)
	f.exec(t, `UPDATE checkout_sessions SET status='expired', confirmation_attempt_id=NULL
WHERE public_token=$1`, "cs_"+strings.Repeat("b", 64))
	require.NoError(t, confirm("a"))
	var historyCount, activeCount int
	err = f.pool.Pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE released_at IS NULL)
FROM credit_owner_checkout_claims WHERE credit_owner_id=$1`, ownerID).Scan(&historyCount, &activeCount)
	require.NoError(t, err)
	require.Equal(t, 3, historyCount)
	require.Equal(t, 1, activeCount)
}
