package merchantcommissionrp

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// quoteColumns is the shared projection of merchant_commission_quotes.
const quoteColumns = `
	contract_id,
	merchant_profile_id,
	purchase_channel,
	financing_plan_code,
	gross_purchase_amount_minor,
	commission_rate_bps,
	commission_amount_minor,
	used_default_rate,
	currency,
	commission_policy_id,
	commission_policy_version,
	settlement_policy_id,
	settlement_policy_version,
	relative_schedule,
	selection_evidence,
	created_at
`

// GetQuoteByContractID returns the pinned commission quote of a contract.
func GetQuoteByContractID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	contractID model.ContractID,
) (model.MerchantCommissionQuote, error) {
	const query = `SELECT` + quoteColumns + `FROM merchant_commission_quotes WHERE contract_id = $1`

	return postgres.QueryOne[model.MerchantCommissionQuote](
		ctx,
		q,
		"get merchant commission quote by contract id",
		query,
		contractID,
	)
}

// PinQuote inserts quote unless the contract already has one and returns the
// pinned row. A concurrent pin blocks on the unique key until the winner
// commits; the follow-up SELECT runs as a new statement so it observes the
// committed winner under READ COMMITTED.
func PinQuote[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	quote model.MerchantCommissionQuote,
) (model.MerchantCommissionQuote, error) {
	const op = "merchantcommissionrp.PinQuote"

	if err := quote.Validate(); err != nil {
		return model.MerchantCommissionQuote{}, fmt.Errorf("%s: %w", op, err)
	}

	if err := postgres.RequiredTime("created_at", quote.CreatedAt); err != nil {
		return model.MerchantCommissionQuote{}, err
	}

	const query = `
INSERT INTO merchant_commission_quotes (
	contract_id,
	merchant_profile_id,
	purchase_channel,
	financing_plan_code,
	gross_purchase_amount_minor,
	commission_rate_bps,
	commission_amount_minor,
	used_default_rate,
	currency,
	commission_policy_id,
	commission_policy_version,
	settlement_policy_id,
	settlement_policy_version,
	relative_schedule,
	selection_evidence,
	created_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
ON CONFLICT (contract_id) DO NOTHING
RETURNING` + quoteColumns

	pinned, err := postgres.QueryOne[model.MerchantCommissionQuote](
		ctx,
		q,
		"pin merchant commission quote",
		query,
		quote.ContractID,
		quote.MerchantProfileID,
		quote.PurchaseChannel,
		quote.FinancingPlanCode,
		quote.GrossPurchaseAmountMinor,
		quote.CommissionRateBPS,
		quote.CommissionAmountMinor,
		quote.UsedDefaultRate,
		quote.Currency,
		quote.CommissionPolicyID,
		quote.CommissionPolicyVersion,
		quote.SettlementPolicyID,
		quote.SettlementPolicyVersion,
		quote.RelativeSchedule,
		quote.SelectionEvidence,
		quote.CreatedAt,
	)
	if err == nil {
		return pinned, nil
	}

	if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return model.MerchantCommissionQuote{}, fmt.Errorf("%s: %w", op, err)
	}

	existing, err := GetQuoteByContractID(ctx, q, quote.ContractID)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return model.MerchantCommissionQuote{}, cerr.Conflict(
				fmt.Errorf("%s: concurrent quote pin is not visible yet", op),
			)
		}

		return model.MerchantCommissionQuote{}, fmt.Errorf("%s: load pinned quote: %w", op, err)
	}

	return existing, nil
}
