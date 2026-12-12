package merchantcommissionrp

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	uniqueContractConstraint = "uq_merchant_commissions_contract"
	emptyJSONObject          = `{}`
)

// commissionColumns is the shared projection used by all queries.
const commissionColumns = `
	id,
	contract_id,
	merchant_profile_id,
	purchase_channel,
	financing_plan_code,
	gross_purchase_amount_minor,
	commission_rate_bps,
	commission_amount_minor,
	currency,
	policy_id,
	policy_version,
	agreement_id,
	status,
	activation_recognized_at,
	metadata,
	created_at,
	updated_at
`

func metadataOrEmpty(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage(emptyJSONObject)
	}

	return raw
}

// Create inserts a new commission snapshot and returns the persisted row.
func Create[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	params repo.CreateMerchantCommissionParams,
) (model.MerchantCommission, error) {
	const op = "merchantcommissionrp.Create"

	row := model.MerchantCommission{
		ContractID:               params.ContractID,
		MerchantProfileID:        params.MerchantProfileID,
		PurchaseChannel:          params.PurchaseChannel,
		FinancingPlanCode:        params.FinancingPlanCode,
		GrossPurchaseAmountMinor: params.GrossPurchaseAmountMinor,
		CommissionRateBPS:        params.CommissionRateBPS,
		CommissionAmountMinor:    params.CommissionAmountMinor,
		Currency:                 params.Currency,
		PolicyID:                 params.PolicyID,
		PolicyVersion:            params.PolicyVersion,
		AgreementID:              params.AgreementID,
		Status:                   params.Status,
		ActivationRecognizedAt:   params.ActivationRecognizedAt,
		Metadata:                 metadataOrEmpty(params.Metadata),
		CreatedAt:                params.CreatedAt,
		UpdatedAt:                params.CreatedAt,
	}
	if err := row.Validate(); err != nil {
		return model.MerchantCommission{}, fmt.Errorf("%s: %w", op, err)
	}

	err := postgres.RequiredTimes(map[string]time.Time{
		"activation_recognized_at": params.ActivationRecognizedAt,
		"created_at":               params.CreatedAt,
	})
	if err != nil {
		return model.MerchantCommission{}, err
	}

	const query = `
INSERT INTO merchant_commissions (
	contract_id,
	merchant_profile_id,
	purchase_channel,
	financing_plan_code,
	gross_purchase_amount_minor,
	commission_rate_bps,
	commission_amount_minor,
	currency,
	policy_id,
	policy_version,
	agreement_id,
	status,
	activation_recognized_at,
	metadata,
	created_at,
	updated_at
)
VALUES (
	$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $15
)
RETURNING` + commissionColumns

	commission, err := postgres.QueryOne[model.MerchantCommission](
		ctx,
		q,
		"create merchant commission",
		query,
		params.ContractID,
		params.MerchantProfileID,
		params.PurchaseChannel,
		params.FinancingPlanCode,
		params.GrossPurchaseAmountMinor,
		params.CommissionRateBPS,
		params.CommissionAmountMinor,
		params.Currency,
		params.PolicyID,
		params.PolicyVersion,
		postgres.Nullable(params.AgreementID),
		params.Status,
		params.ActivationRecognizedAt,
		metadataOrEmpty(params.Metadata),
		params.CreatedAt,
	)
	if err != nil {
		if postgres.IsUniqueViolation(err, uniqueContractConstraint) {
			return model.MerchantCommission{}, cerr.Conflict(
				fmt.Errorf("%s: merchant commission already exists for contract", op),
			)
		}

		return model.MerchantCommission{}, fmt.Errorf("%s: %w", op, err)
	}

	return commission, nil
}

// GetByID returns a commission by id.
func GetByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantCommissionID,
) (model.MerchantCommission, error) {
	const query = `SELECT` + commissionColumns + `FROM merchant_commissions WHERE id = $1`

	return postgres.QueryOne[model.MerchantCommission](ctx, q, "get merchant commission by id", query, id)
}

// GetByContractID returns a commission by contract id.
func GetByContractID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	contractID model.ContractID,
) (model.MerchantCommission, error) {
	const query = `SELECT` + commissionColumns + `FROM merchant_commissions WHERE contract_id = $1`

	return postgres.QueryOne[model.MerchantCommission](
		ctx,
		q,
		"get merchant commission by contract id",
		query,
		contractID,
	)
}

// LockByContractID returns a commission by contract id and locks it for update.
func LockByContractID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	contractID model.ContractID,
) (model.MerchantCommission, error) {
	const query = `
SELECT` + commissionColumns + `
FROM merchant_commissions
WHERE contract_id = $1
FOR UPDATE`

	return postgres.QueryOne[model.MerchantCommission](
		ctx,
		q,
		"lock merchant commission by contract id",
		query,
		contractID,
	)
}

// UpdateStatus changes status and optional metadata.
func UpdateStatus[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	params repo.UpdateMerchantCommissionStatusParams,
) (model.MerchantCommission, error) {
	const op = "merchantcommissionrp.UpdateStatus"

	if !params.Status.IsValid() {
		return model.MerchantCommission{}, fmt.Errorf("%s: %w", op, model.ErrInvalidMerchantCommission)
	}

	err := postgres.RequiredTimes(map[string]time.Time{"updated_at": params.UpdatedAt})
	if err != nil {
		return model.MerchantCommission{}, err
	}

	const query = `
UPDATE merchant_commissions
SET
	status = $2,
	metadata = COALESCE($3::jsonb, metadata),
	updated_at = $4
WHERE id = $1
RETURNING` + commissionColumns

	var metadata any
	if len(params.Metadata) > 0 {
		metadata = metadataOrEmpty(params.Metadata)
	}

	return postgres.QueryOne[model.MerchantCommission](
		ctx,
		q,
		"update merchant commission status",
		query,
		params.ID,
		params.Status,
		metadata,
		params.UpdatedAt,
	)
}
