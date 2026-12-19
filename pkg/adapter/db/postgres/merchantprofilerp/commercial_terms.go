package merchantprofilerp

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

var _ repo.MerchantCommercialTermsWriter = (*Repo)(nil)

// ProvisionInitialCommercialTerms records one governed issuance without changing
// the merchant's participation or projected commercial lifecycle.
func (*Repo) ProvisionInitialCommercialTerms(
	ctx context.Context,
	tx repo.Tx,
	profileID model.MerchantProfileID,
	approvalID model.DecisionID,
	terms model.MerchantCommercialTerms,
	at time.Time,
) (model.MerchantProfile, error) {
	const op = "merchantprofilerp.Repo.ProvisionInitialCommercialTerms"

	if profileID.IsZero() || approvalID.IsZero() || at.IsZero() {
		return model.MerchantProfile{}, cerr.InvalidArgument(fmt.Errorf("%s: profile, approval and issuance time are required", op))
	}

	const statement = `
UPDATE bnpl.merchant_profiles
SET funding_models = $2, settlement_models = $3, currencies = $4,
    risk_tier = $5, max_amount_minor = $6, currency = $7, max_tenure_months = $8,
    commercial_terms_approval_id = $9, updated_at = $10
WHERE id = $1 AND status = 'active' AND commercial_status = 'ACTIVE' AND commercial_terms_approval_id IS NULL
  AND funding_models = '[]'::jsonb AND settlement_models = '[]'::jsonb
  AND currencies = '[]'::jsonb AND risk_tier = 'high'
  AND max_amount_minor = 0 AND currency = '' AND max_tenure_months = 0
RETURNING` + merchantProfileColumns

	q := postgres.MustTx(tx)
	profile, err := postgres.QueryOne[model.MerchantProfile](
		ctx,
		q,
		"issue initial merchant commercial terms",
		statement,
		profileID,
		terms.FundingModels,
		terms.SettlementModels,
		terms.Currencies,
		terms.RiskTier,
		terms.MaxAmountMinor,
		terms.Currency,
		terms.MaxTenureMonths,
		approvalID,
		at,
	)
	if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return profile, err
	}

	if _, loadErr := GetByID(ctx, q, profileID); loadErr != nil {
		return model.MerchantProfile{}, loadErr
	}

	return model.MerchantProfile{}, cerr.Conflict(fmt.Errorf("%s: merchant profile does not permit initial issuance", op))
}
