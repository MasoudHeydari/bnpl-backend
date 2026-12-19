package merchantfinancingeligibilityrp

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const uniqueFinancingEligibilityConstraint = "uq_mfe_merchant_plan_version"

// eligibilityColumns is the shared projection used by all queries.
const eligibilityColumns = `
	id,
	merchant_profile_id,
	financing_plan_id,
	financing_plan_version_id,
	status,
	last_decision_id,
	requested_at,
	decided_at,
	created_at,
	updated_at
`

// Create inserts a new eligibility and returns the persisted row. A duplicate
// (merchant, plan, version) tuple is reported as a conflict.
func Create[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	merchantProfileID model.MerchantProfileID,
	financingPlanID model.FinancingPlanID,
	versionID model.FinancingPlanVersionID,
	status model.EligibilityStatus,
	requestedAt time.Time,
) (model.MerchantFinancingEligibility, error) {
	const op = "merchantfinancingeligibilityrp.Create"

	if !status.IsValid() {
		return model.MerchantFinancingEligibility{}, fmt.Errorf("%s: %w", op, model.ErrInvalidEligibilityStatus)
	}

	err := postgres.RequiredTimes(map[string]time.Time{"requested_at": requestedAt})
	if err != nil {
		return model.MerchantFinancingEligibility{}, err
	}

	const query = `
INSERT INTO merchant_financing_eligibilities (
	merchant_profile_id,
	financing_plan_id,
	financing_plan_version_id,
	status,
	requested_at,
	created_at,
	updated_at
)
VALUES ($1, $2, $3, $4, $5, $5, $5)
RETURNING` + eligibilityColumns

	eligibility, err := postgres.QueryOne[model.MerchantFinancingEligibility](
		ctx,
		q,
		"create merchant financing eligibility",
		query,
		merchantProfileID,
		financingPlanID,
		versionID,
		status,
		requestedAt,
	)
	if err != nil {
		if postgres.IsUniqueViolation(err, uniqueFinancingEligibilityConstraint) {
			return model.MerchantFinancingEligibility{}, cerr.Conflict(fmt.Errorf("%s: merchant financing eligibility already exists", op))
		}

		return model.MerchantFinancingEligibility{}, fmt.Errorf("%s: %w", op, err)
	}

	return eligibility, nil
}

// GetByID returns an eligibility by id.
func GetByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantFinancingEligibilityID,
) (model.MerchantFinancingEligibility, error) {
	const query = `SELECT` + eligibilityColumns + `FROM merchant_financing_eligibilities WHERE id = $1`

	return postgres.QueryOne[model.MerchantFinancingEligibility](ctx, q, "get merchant financing eligibility by id", query, id)
}

// GetByMerchantAndPlanVersion returns the eligibility of one merchant for one exact published version.
func GetByMerchantAndPlanVersion[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	merchantProfileID model.MerchantProfileID,
	financingPlanID model.FinancingPlanID,
	versionID model.FinancingPlanVersionID,
) (model.MerchantFinancingEligibility, error) {
	const query = `SELECT` + eligibilityColumns + `
FROM merchant_financing_eligibilities
WHERE merchant_profile_id = $1 AND financing_plan_id = $2 AND financing_plan_version_id = $3`

	return postgres.QueryOne[model.MerchantFinancingEligibility](
		ctx,
		q,
		"get merchant financing eligibility by merchant and plan",
		query,
		merchantProfileID,
		financingPlanID,
		versionID,
	)
}

// LockByMerchantAndPlanVersion returns the eligibility and locks it for update.
func LockByMerchantAndPlanVersion[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	merchantProfileID model.MerchantProfileID,
	financingPlanID model.FinancingPlanID,
	versionID model.FinancingPlanVersionID,
) (model.MerchantFinancingEligibility, error) {
	const query = `SELECT` + eligibilityColumns + `
FROM merchant_financing_eligibilities
WHERE merchant_profile_id = $1 AND financing_plan_id = $2 AND financing_plan_version_id = $3
FOR UPDATE`

	return postgres.QueryOne[model.MerchantFinancingEligibility](
		ctx,
		q,
		"lock merchant financing eligibility by merchant and plan",
		query,
		merchantProfileID,
		financingPlanID,
		versionID,
	)
}

// ListByMerchantProfileID returns a merchant's eligibilities oldest first. A
// zero status keeps every status.
func ListByMerchantProfileID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	merchantProfileID model.MerchantProfileID,
	status model.EligibilityStatus,
) ([]model.MerchantFinancingEligibility, error) {
	const query = `
SELECT` + eligibilityColumns + `
FROM merchant_financing_eligibilities
WHERE merchant_profile_id = $1
	AND ($2 = '' OR status = $2)
ORDER BY created_at ASC, id ASC`

	return postgres.QueryAll[model.MerchantFinancingEligibility](
		ctx,
		q,
		"list merchant financing eligibility by merchant profile id",
		query,
		merchantProfileID,
		string(status),
	)
}

// UpdateStatus changes the status, decision link, and decision time. A nil
// decidedAt clears the decision time.
func UpdateStatus[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantFinancingEligibilityID,
	status model.EligibilityStatus,
	lastDecisionID *model.DecisionID,
	decidedAt *time.Time,
	updatedAt time.Time,
) (model.MerchantFinancingEligibility, error) {
	const op = "merchantfinancingeligibilityrp.UpdateStatus"

	if !status.IsValid() {
		return model.MerchantFinancingEligibility{}, fmt.Errorf("%s: %w", op, model.ErrInvalidEligibilityStatus)
	}

	err := postgres.RequiredTimes(map[string]time.Time{"updated_at": updatedAt})
	if err != nil {
		return model.MerchantFinancingEligibility{}, err
	}

	const query = `
UPDATE merchant_financing_eligibilities
SET
	status = $2,
	last_decision_id = COALESCE($3::uuid, last_decision_id),
	decided_at = $4,
	requested_at = CASE WHEN $2 = 'requested' THEN $5 ELSE requested_at END,
	updated_at = $5
WHERE id = $1
RETURNING` + eligibilityColumns

	return postgres.QueryOne[model.MerchantFinancingEligibility](
		ctx,
		q,
		"update merchant financing eligibility status",
		query,
		id,
		status,
		postgres.Nullable(lastDecisionID),
		decidedAt,
		updatedAt,
	)
}
