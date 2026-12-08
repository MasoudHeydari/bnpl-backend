package creditownerrp

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const (
	// creditStateColumns is the projection used by all credit state queries.
	creditStateColumns = `
	co.id,
	co.credit_scope,
	co.scope_generation,
	co.open_membership_id,
	m.status AS open_membership_status
`

	// creditAccountColumns is the projection of expired credit accounts.
	creditAccountColumns = `
	id,
	customer_id,
	credit_owner_id,
	currency,
	credit_kind,
	credit_scope,
	scope_generation,
	membership_id,
	limit_amount_minor,
	exposure_amount_minor,
	status,
	last_limit_decision_id,
	effective_from,
	expires_at,
	revoked_at,
	version,
	created_at,
	updated_at
`
)

// obligationsRow scans the open-obligation counts.
type obligationsRow struct {
	OpenContracts            int64  `db:"open_contracts"`
	UnpaidInstallments       int64  `db:"unpaid_installments"`
	OpenPaymentAttempts      int64  `db:"open_payment_attempts"`
	OpenRepaymentBatches     int64  `db:"open_repayment_batches"`
	UnreleasedCheckoutClaims int64  `db:"unreleased_checkout_claims"`
	ExposureAmountMinor      uint64 `db:"exposure_amount_minor"`
}

// GetCreditState returns the credit scope state of a credit owner.
func GetCreditState[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.CreditOwnerID,
) (model.CreditOwnerCreditState, error) {
	const query = `
SELECT` + creditStateColumns + `
FROM credit_owners co
LEFT JOIN business_partner_memberships m ON m.id = co.open_membership_id
WHERE co.id = $1`

	return postgres.QueryOne[model.CreditOwnerCreditState](
		ctx,
		q,
		"get credit owner credit state",
		query,
		id,
	)
}

// GetCreditStateByCustomer returns the credit scope state of the legal person
// that owns a customer profile.
func GetCreditStateByCustomer[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	customerID model.CustomerID,
) (model.CreditOwnerCreditState, error) {
	const query = `
SELECT` + creditStateColumns + `
FROM credit_owners co
JOIN customer_profiles cp ON cp.credit_owner_id = co.id
LEFT JOIN business_partner_memberships m ON m.id = co.open_membership_id
WHERE cp.id = $1`

	return postgres.QueryOne[model.CreditOwnerCreditState](
		ctx,
		q,
		"get credit owner credit state by customer",
		query,
		customerID,
	)
}

// LockCreditState takes the owner fence before reading membership. Under READ
// COMMITTED a separate statement sees status committed by the previous holder.
func LockCreditState[Q postgres.Queryer](
	ctx context.Context, q Q, id model.CreditOwnerID,
) (model.CreditOwnerCreditState, error) {
	type ownerRow struct {
		ID model.CreditOwnerID `db:"id"`
	}
	row, err := postgres.QueryOne[ownerRow](
		ctx,
		q,
		"lock credit owner",
		`SELECT id FROM credit_owners WHERE id=$1 FOR UPDATE`,
		id,
	)
	if err != nil {
		return model.CreditOwnerCreditState{}, err
	}

	return GetCreditState(ctx, q, row.ID)
}

// LockCreditStateByCustomer locks the legal person, then reads its membership
// in a fresh statement, rather than returning a JOIN captured before the wait.
func LockCreditStateByCustomer[Q postgres.Queryer](
	ctx context.Context, q Q, id model.CustomerID,
) (model.CreditOwnerCreditState, error) {
	type ownerRow struct {
		ID model.CreditOwnerID `db:"id"`
	}
	const query = `SELECT co.id FROM credit_owners co JOIN customer_profiles cp ON cp.credit_owner_id=co.id
    WHERE cp.id=$1 FOR UPDATE OF co`
	row, err := postgres.QueryOne[ownerRow](
		ctx,
		q,
		"lock credit owner by customer",
		query,
		id,
	)
	if err != nil {
		return model.CreditOwnerCreditState{}, err
	}

	return GetCreditState(ctx, q, row.ID)
}

// SetCreditScope persists the credit owner's scope and open membership fence.
func SetCreditScope[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.CreditOwnerID,
	scope *model.CreditScope,
	openMembershipID *model.BusinessPartnerMembershipID,
) error {
	const op = "creditownerrp.SetCreditScope"

	if id.IsZero() {
		return fmt.Errorf("%s: credit owner id is required", op)
	}

	if scope != nil && !scope.IsValid() {
		return fmt.Errorf("%s: invalid credit scope %q", op, *scope)
	}

	const query = `
UPDATE credit_owners
SET
	credit_scope = $2,
	open_membership_id = $3
WHERE id = $1`

	affected, err := q.Exec(
		ctx,
		query,
		id,
		postgres.Nullable(scope),
		postgres.Nullable(openMembershipID),
	)
	if err != nil {
		return fmt.Errorf("%s: %w", op, postgres.MapError(err))
	}

	if affected != 1 {
		return fmt.Errorf("%s: credit owner not found", op)
	}

	return nil
}

// CountOpenObligations counts everything that blocks termination or scope
// transfer. Future (scheduled) installments are included on purpose.
func CountOpenObligations[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.CreditOwnerID,
) (model.CreditOwnerObligations, error) {
	const query = `
SELECT
	(SELECT count(*) FROM contracts c
		WHERE c.credit_owner_id = $1
		AND c.status IN ('payment_pending', 'active', 'canceling', 'defaulted')) AS open_contracts,
	(SELECT count(*) FROM installments i
		JOIN contracts c ON c.id = i.contract_id
		WHERE c.credit_owner_id = $1
		AND i.status IN ('scheduled', 'due', 'overdue')) AS unpaid_installments,
	(SELECT count(*) FROM payment_attempts pa
		JOIN contracts c ON c.id = pa.contract_id
		WHERE c.credit_owner_id = $1
		AND pa.state IN ('created', 'submitted', 'reconciliation_required', 'manual_review_required')) AS open_payment_attempts,
    (SELECT count(*) FROM repayment_batches b JOIN customer_profiles cp ON cp.id=b.customer_id
        WHERE cp.credit_owner_id=$1
        AND (b.status IN ('created','prepared','starting','requires_action','reconciling','accounting_pending','manual_review')
            OR EXISTS (SELECT 1 FROM repayment_batch_installment_claims bc WHERE bc.batch_id=b.id AND bc.released_at IS NULL))
    ) AS open_repayment_batches,
	(SELECT count(*) FROM credit_owner_checkout_claims coc
		WHERE coc.credit_owner_id = $1
		AND coc.released_at IS NULL) AS unreleased_checkout_claims,
	COALESCE((SELECT sum(ca.exposure_amount_minor) FROM credit_accounts ca
		WHERE ca.credit_owner_id = $1), 0)::bigint AS exposure_amount_minor`

	row, err := postgres.QueryOne[obligationsRow](
		ctx,
		q,
		"count credit owner open obligations",
		query,
		id,
	)
	if err != nil {
		return model.CreditOwnerObligations{}, err
	}

	if row.OpenRepaymentBatches < 0 {
		return model.CreditOwnerObligations{}, fmt.Errorf("invalid repayment batch count")
	}

	return model.CreditOwnerObligations{
		OpenContracts:            uint64(row.OpenContracts),
		UnpaidInstallments:       uint64(row.UnpaidInstallments),
		OpenPaymentAttempts:      uint64(row.OpenPaymentAttempts),
		OpenRepaymentBatches:     uint64(row.OpenRepaymentBatches),
		UnreleasedCheckoutClaims: uint64(row.UnreleasedCheckoutClaims),
		ExposureAmountMinor:      uint64(row.ExposureAmountMinor),
	}, nil
}

// ExpireCreditAccounts moves every active credit account of the owner to
// expired and returns the changed accounts.
func ExpireCreditAccounts[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.CreditOwnerID,
	now time.Time,
) ([]model.CreditAccount, error) {
	const op = "creditownerrp.ExpireCreditAccounts"

	if id.IsZero() {
		return nil, fmt.Errorf("%s: credit owner id is required", op)
	}

	err := postgres.RequiredTimes(map[string]time.Time{"now": now})
	if err != nil {
		return nil, err
	}

	const query = `
UPDATE credit_accounts
SET
	status = 'expired',
	expires_at = LEAST(COALESCE(expires_at, $2), $2),
	version = version + 1,
	updated_at = $2
WHERE credit_owner_id = $1
	AND status = 'active'
RETURNING` + creditAccountColumns

	accounts, err := postgres.QueryAll[model.CreditAccount](
		ctx,
		q,
		"expire credit owner credit accounts",
		query,
		id,
		now,
	)
	if err != nil {
		return nil, err
	}

	if accounts == nil {
		return []model.CreditAccount{}, nil
	}

	return accounts, nil
}
