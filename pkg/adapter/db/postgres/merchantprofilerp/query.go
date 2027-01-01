package merchantprofilerp

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// merchantProfileColumns is the shared projection used by all read queries.
const merchantProfileColumns = `
	id,
	external_merchant_id,
	external_subject_id,
	display_name,
	status,
	commercial_status,
	funding_models,
	settlement_models,
	currencies,
	risk_tier,
	max_amount_minor,
	currency,
	max_tenure_months,
	jurisdiction,
	aggregate_version,
	created_at,
	updated_at
`

// Create inserts a new merchant profile and returns the persisted row.
func Create[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	merchantID model.ExternalMerchantID,
	displayName string,
	status model.MerchantStatus,
	fundingModels []model.FundingModel,
	settlementModels []model.SettlementModel,
	currencies []model.Currency,
	riskTier model.RiskTier,
	maxAmountMinor uint64,
	currency model.Currency,
	maxTenureMonths uint,
	jurisdiction model.Jurisdiction,
	createdAt time.Time,
	updatedAt time.Time,
) (model.MerchantProfile, error) {
	if err := postgres.RequiredTimes(
		map[string]time.Time{
			"created_at": createdAt,
			"updated_at": updatedAt,
		},
	); err != nil {
		return model.MerchantProfile{}, err
	}

	const query = `
INSERT INTO merchant_profiles (
	external_merchant_id,
	display_name,
	status,
	funding_models,
	settlement_models,
	currencies,
	risk_tier,
	max_amount_minor,
	currency,
	max_tenure_months,
	jurisdiction,
	created_at,
	updated_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
RETURNING` + merchantProfileColumns

	return postgres.QueryOne[model.MerchantProfile](
		ctx,
		q,
		"create merchant profile",
		query,
		merchantID,
		displayName,
		status,
		fundingModels,
		settlementModels,
		currencies,
		riskTier,
		maxAmountMinor,
		currency,
		maxTenureMonths,
		jurisdiction,
		createdAt,
		updatedAt,
	)
}

// GetByID returns a merchant profile by id.
// GetByIDs reads only the requested merchant profiles.
func GetByIDs[Q postgres.Queryer](ctx context.Context, q Q, ids []model.MerchantProfileID) ([]model.MerchantProfile, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	const query = `SELECT` + merchantProfileColumns + ` FROM merchant_profiles WHERE id=ANY($1) ORDER BY id`
	return postgres.QueryAll[model.MerchantProfile](ctx, q, "get merchant profiles by ids", query, ids)
}

func GetByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantProfileID,
) (model.MerchantProfile, error) {
	const query = `SELECT` + merchantProfileColumns + `FROM merchant_profiles WHERE id = $1`

	return postgres.QueryOne[model.MerchantProfile](
		ctx,
		q,
		"get merchant profile by id",
		query,
		id,
	)
}

// GetByMerchantID returns a merchant profile by Merchant Service identity.
func GetByMerchantID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	merchantID model.ExternalMerchantID,
) (model.MerchantProfile, error) {
	const query = `SELECT` + merchantProfileColumns + `FROM merchant_profiles WHERE external_merchant_id = $1`

	return postgres.QueryOne[model.MerchantProfile](
		ctx,
		q,
		"get merchant profile by merchant id",
		query,
		merchantID,
	)
}

// LockByID returns a merchant profile by id and locks it for update.
func LockByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantProfileID,
) (model.MerchantProfile, error) {
	const query = `SELECT` + merchantProfileColumns + `FROM merchant_profiles WHERE id = $1 FOR UPDATE`

	return postgres.QueryOne[model.MerchantProfile](
		ctx,
		q,
		"lock merchant profile by id",
		query,
		id,
	)
}

// LockByMerchantID returns a merchant profile by merchantID and locks it for update.
func LockByMerchantID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	merchantID model.ExternalMerchantID,
) (model.MerchantProfile, error) {
	const query = `SELECT` + merchantProfileColumns + `FROM merchant_profiles WHERE external_merchant_id = $1 FOR UPDATE`

	return postgres.QueryOne[model.MerchantProfile](
		ctx,
		q,
		"lock merchant profile by merchant id",
		query,
		merchantID,
	)
}

// ApplyReferenceProjection updates Merchant-owned projection fields
// for newer versions. The same version may only fill a previously unknown
// subject when all other persisted facts match.
func ApplyReferenceProjection[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	merchantID model.ExternalMerchantID,
	contractingSubjectID *model.ExternalSubjectID,
	displayName string,
	commercialStatus model.MerchantCommercialStatus,
	aggregateVersion int64,
	updatedAt time.Time,
) (bool, error) {
	const op = "merchantprofilerp.ApplyReferenceProjection"

	if aggregateVersion <= 0 {
		return false, fmt.Errorf("%s: aggregate version must be positive", op)
	}

	if !commercialStatus.IsValid() {
		return false, fmt.Errorf("%s: unsupported commercial status %q", op, commercialStatus)
	}

	if err := postgres.RequiredTimes(map[string]time.Time{"updated_at": updatedAt}); err != nil {
		return false, err
	}

	const query = `
UPDATE merchant_profiles
SET
	display_name = $2,
	external_subject_id = COALESCE($6, external_subject_id),
	commercial_status = $3,
	aggregate_version = $4,
	updated_at = $5
WHERE external_merchant_id = $1
  AND (aggregate_version < $4 OR
       (aggregate_version = $4 AND external_subject_id IS NULL AND $6::uuid IS NOT NULL
        AND display_name = $2 AND commercial_status = $3))
RETURNING` + merchantProfileColumns

	_, err := postgres.QueryOne[model.MerchantProfile](
		ctx,
		q,
		"apply merchant reference projection",
		query,
		merchantID,
		displayName,
		commercialStatus,
		aggregateVersion,
		updatedAt,
		contractingSubjectID,
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return false, nil
		}

		return false, err
	}

	return true, nil
}
