package agreementrp

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func findGoverningHead[Q postgres.Queryer](ctx context.Context, q Q, scope model.Agreement) (model.Agreement, error) {
	const annex = `SELECT` + agreementColumns + `
FROM agreements WHERE merchant_profile_id = $1 AND agreement_type = $2 AND acceptance_point_id = $3
	AND governing_since IS NOT NULL AND superseded_at IS NULL
	AND (terms_snapshot #>> '{merchant_terms,0,plan_id}' = $4::text
		OR ($4::text IS NULL AND (SELECT COUNT(*) FROM agreements a
			WHERE a.merchant_profile_id = $1 AND a.agreement_type = $2 AND a.acceptance_point_id = $3
			AND a.governing_since IS NOT NULL AND a.superseded_at IS NULL) = 1))`
	const merchant = `SELECT` + agreementColumns + `
FROM agreements WHERE merchant_profile_id = $1 AND agreement_type = $2 AND acceptance_point_id IS NULL
	AND governing_since IS NOT NULL AND superseded_at IS NULL`
	const partner = `SELECT` + agreementColumns + `
FROM agreements WHERE business_partner_id = $1 AND agreement_type = $2 AND guaranteed_limit_currency = $3
	AND governing_since IS NOT NULL AND superseded_at IS NULL`

	if scope.AgreementType == model.AcceptancePointCommercialAnnexAgreementType {
		return postgres.QueryOne[model.Agreement](
			ctx,
			q,
			"find governing acceptance-point annex head",
			annex,
			postgres.Nullable(scope.MerchantProfileID),
			scope.AgreementType,
			postgres.Nullable(scope.AcceptancePointID),
			postgres.Nullable(scope.AnnexPlanID),
		)
	}

	if scope.BusinessPartnerID != nil {
		return postgres.QueryOne[model.Agreement](
			ctx,
			q,
			"find governing partner agreement head",
			partner,
			*scope.BusinessPartnerID,
			scope.AgreementType,
			scope.GuaranteedLimitCurrency,
		)
	}

	return postgres.QueryOne[model.Agreement](
		ctx,
		q,
		"find governing merchant agreement head",
		merchant,
		postgres.Nullable(scope.MerchantProfileID),
		scope.AgreementType,
	)
}

func supersede[Q postgres.Queryer](ctx context.Context, q Q, id model.AgreementID, at time.Time) error {
	const query = `
UPDATE agreements
SET status = CASE WHEN status IN ('active', 'suspended') THEN 'superseded' ELSE status END,
	superseded_at = $2, updated_at = $2
WHERE id = $1 AND governing_since IS NOT NULL AND superseded_at IS NULL
RETURNING id`

	type row struct {
		ID model.AgreementID `db:"id"`
	}
	_, err := postgres.QueryOne[row](
		ctx,
		q,
		"supersede governing agreement",
		query,
		id,
		at,
	)
	return err
}
