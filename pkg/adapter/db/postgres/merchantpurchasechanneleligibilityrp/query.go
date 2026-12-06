package merchantpurchasechanneleligibilityrp

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const uniquePurchaseChannelEligibilityConstraint = "uq_merchant_purchase_channel_eligibilities"

// eligibilityColumns is the shared projection used by all queries.
const eligibilityColumns = `
	id,
	merchant_profile_id,
	channel,
	status,
	last_decision_id,
	requested_at,
	decided_at,
	created_at,
	updated_at
`

// Create inserts a new eligibility and returns the persisted row. A duplicate
// (merchant, channel) pair is reported as a conflict.
func Create[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	merchantProfileID model.MerchantProfileID,
	channel model.PurchaseChannel,
	status model.EligibilityStatus,
	requestedAt time.Time,
) (model.MerchantPurchaseChannelEligibility, error) {
	const op = "merchantpurchasechanneleligibilityrp.Create"

	if !status.IsValid() {
		return model.MerchantPurchaseChannelEligibility{}, fmt.Errorf("%s: %w", op, model.ErrInvalidEligibilityStatus)
	}

	err := postgres.RequiredTimes(map[string]time.Time{"requested_at": requestedAt})
	if err != nil {
		return model.MerchantPurchaseChannelEligibility{}, err
	}

	const query = `
INSERT INTO merchant_purchase_channel_eligibilities (
	merchant_profile_id,
	channel,
	status,
	requested_at,
	created_at,
	updated_at
)
VALUES ($1, $2, $3, $4, $4, $4)
RETURNING` + eligibilityColumns

	eligibility, err := postgres.QueryOne[model.MerchantPurchaseChannelEligibility](
		ctx,
		q,
		"create merchant purchase channel eligibility",
		query,
		merchantProfileID,
		channel,
		status,
		requestedAt,
	)
	if err != nil {
		if postgres.IsUniqueViolation(err, uniquePurchaseChannelEligibilityConstraint) {
			return model.MerchantPurchaseChannelEligibility{}, cerr.Conflict(fmt.Errorf("%s: merchant purchase channel eligibility already exists", op))
		}

		return model.MerchantPurchaseChannelEligibility{}, fmt.Errorf("%s: %w", op, err)
	}

	return eligibility, nil
}

// GetByID returns an eligibility by id.
func GetByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantPurchaseChannelEligibilityID,
) (model.MerchantPurchaseChannelEligibility, error) {
	const query = `SELECT` + eligibilityColumns + `FROM merchant_purchase_channel_eligibilities WHERE id = $1`

	return postgres.QueryOne[model.MerchantPurchaseChannelEligibility](ctx, q, "get merchant purchase channel eligibility by id", query, id)
}

// GetByMerchantAndChannel returns the eligibility of one merchant for one channel.
func GetByMerchantAndChannel[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	merchantProfileID model.MerchantProfileID,
	channel model.PurchaseChannel,
) (model.MerchantPurchaseChannelEligibility, error) {
	const query = `SELECT` + eligibilityColumns + `
FROM merchant_purchase_channel_eligibilities
WHERE merchant_profile_id = $1 AND channel = $2`

	return postgres.QueryOne[model.MerchantPurchaseChannelEligibility](
		ctx,
		q,
		"get merchant purchase channel eligibility by merchant and channel",
		query,
		merchantProfileID,
		channel,
	)
}

// LockByMerchantAndChannel returns the eligibility and locks it for update.
func LockByMerchantAndChannel[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	merchantProfileID model.MerchantProfileID,
	channel model.PurchaseChannel,
) (model.MerchantPurchaseChannelEligibility, error) {
	const query = `SELECT` + eligibilityColumns + `
FROM merchant_purchase_channel_eligibilities
WHERE merchant_profile_id = $1 AND channel = $2
FOR UPDATE`

	return postgres.QueryOne[model.MerchantPurchaseChannelEligibility](
		ctx,
		q,
		"lock merchant purchase channel eligibility by merchant and channel",
		query,
		merchantProfileID,
		channel,
	)
}

// ListByMerchantProfileID returns a merchant's eligibilities oldest first. A
// zero status keeps every status.
func ListByMerchantProfileID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	merchantProfileID model.MerchantProfileID,
	status model.EligibilityStatus,
) ([]model.MerchantPurchaseChannelEligibility, error) {
	const query = `
SELECT` + eligibilityColumns + `
FROM merchant_purchase_channel_eligibilities
WHERE merchant_profile_id = $1
	AND ($2 = '' OR status = $2)
ORDER BY created_at ASC, id ASC`

	return postgres.QueryAll[model.MerchantPurchaseChannelEligibility](
		ctx,
		q,
		"list merchant purchase channel eligibility by merchant profile id",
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
	id model.MerchantPurchaseChannelEligibilityID,
	status model.EligibilityStatus,
	lastDecisionID *model.DecisionID,
	decidedAt *time.Time,
	updatedAt time.Time,
) (model.MerchantPurchaseChannelEligibility, error) {
	const op = "merchantpurchasechanneleligibilityrp.UpdateStatus"

	if !status.IsValid() {
		return model.MerchantPurchaseChannelEligibility{}, fmt.Errorf("%s: %w", op, model.ErrInvalidEligibilityStatus)
	}

	err := postgres.RequiredTimes(map[string]time.Time{"updated_at": updatedAt})
	if err != nil {
		return model.MerchantPurchaseChannelEligibility{}, err
	}

	const query = `
UPDATE merchant_purchase_channel_eligibilities
SET
	status = $2,
	last_decision_id = COALESCE($3::uuid, last_decision_id),
	decided_at = $4,
	requested_at = CASE WHEN $2 = 'requested' THEN $5 ELSE requested_at END,
	updated_at = $5
WHERE id = $1
RETURNING` + eligibilityColumns

	return postgres.QueryOne[model.MerchantPurchaseChannelEligibility](
		ctx,
		q,
		"update merchant purchase channel eligibility status",
		query,
		id,
		status,
		postgres.Nullable(lastDecisionID),
		decidedAt,
		updatedAt,
	)
}
