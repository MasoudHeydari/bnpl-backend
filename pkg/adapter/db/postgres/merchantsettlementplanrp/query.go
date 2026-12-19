package merchantsettlementplanrp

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
	uniqueContractConstraint = "uq_merchant_settlement_plans_contract"
	emptyJSONObject          = `{}`
)

// planColumns is the shared projection used by all queries.
const planColumns = `
	id,
	contract_id,
	merchant_commission_id,
	merchant_profile_id,
	gross_purchase_amount_minor,
	commission_amount_minor,
	net_settlement_amount_minor,
	currency,
	policy_id,
	policy_version,
	agreement_id,
	status,
	activation_recognized_at,
	recoverable_amount_minor,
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

// Create inserts a new settlement plan and returns the persisted row.
func Create[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	params repo.CreateMerchantSettlementPlanParams,
) (model.MerchantSettlementPlan, error) {
	const op = "merchantsettlementplanrp.Create"

	row := model.MerchantSettlementPlan{
		ContractID:               params.ContractID,
		MerchantCommissionID:     params.MerchantCommissionID,
		MerchantProfileID:        params.MerchantProfileID,
		GrossPurchaseAmountMinor: params.GrossPurchaseAmountMinor,
		CommissionAmountMinor:    params.CommissionAmountMinor,
		NetSettlementAmountMinor: params.NetSettlementAmountMinor,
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
		return model.MerchantSettlementPlan{}, fmt.Errorf("%s: %w", op, err)
	}

	err := postgres.RequiredTimes(map[string]time.Time{
		"activation_recognized_at": params.ActivationRecognizedAt,
		"created_at":               params.CreatedAt,
	})
	if err != nil {
		return model.MerchantSettlementPlan{}, err
	}

	const query = `
INSERT INTO merchant_settlement_plans (
	contract_id,
	merchant_commission_id,
	merchant_profile_id,
	gross_purchase_amount_minor,
	commission_amount_minor,
	net_settlement_amount_minor,
	currency,
	policy_id,
	policy_version,
	agreement_id,
	status,
	activation_recognized_at,
	recoverable_amount_minor,
	metadata,
	created_at,
	updated_at
)
VALUES (
	$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, 0, $13, $14, $14
)
RETURNING` + planColumns

	plan, err := postgres.QueryOne[model.MerchantSettlementPlan](
		ctx,
		q,
		"create merchant settlement plan",
		query,
		params.ContractID,
		params.MerchantCommissionID,
		params.MerchantProfileID,
		params.GrossPurchaseAmountMinor,
		params.CommissionAmountMinor,
		params.NetSettlementAmountMinor,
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
			return model.MerchantSettlementPlan{}, cerr.Conflict(
				fmt.Errorf("%s: merchant settlement plan already exists for contract", op),
			)
		}

		return model.MerchantSettlementPlan{}, fmt.Errorf("%s: %w", op, err)
	}

	return plan, nil
}

// GetByID returns a plan by id.
func GetByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantSettlementPlanID,
) (model.MerchantSettlementPlan, error) {
	const query = `SELECT` + planColumns + `FROM merchant_settlement_plans WHERE id = $1`

	return postgres.QueryOne[model.MerchantSettlementPlan](ctx, q, "get merchant settlement plan by id", query, id)
}

// GetByContractID returns a plan by contract id.
func GetByContractID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	contractID model.ContractID,
) (model.MerchantSettlementPlan, error) {
	const query = `SELECT` + planColumns + `FROM merchant_settlement_plans WHERE contract_id = $1`

	return postgres.QueryOne[model.MerchantSettlementPlan](
		ctx,
		q,
		"get merchant settlement plan by contract id",
		query,
		contractID,
	)
}

// LockByID returns a plan by id and locks it for update.
func LockByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantSettlementPlanID,
) (model.MerchantSettlementPlan, error) {
	const query = `SELECT` + planColumns + `FROM merchant_settlement_plans WHERE id = $1 FOR UPDATE`

	return postgres.QueryOne[model.MerchantSettlementPlan](
		ctx,
		q,
		"lock merchant settlement plan by id",
		query,
		id,
	)
}

// LockByContractID returns a plan by contract id and locks it for update.
func LockByContractID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	contractID model.ContractID,
) (model.MerchantSettlementPlan, error) {
	const query = `
SELECT` + planColumns + `
FROM merchant_settlement_plans
WHERE contract_id = $1
FOR UPDATE`

	return postgres.QueryOne[model.MerchantSettlementPlan](
		ctx,
		q,
		"lock merchant settlement plan by contract id",
		query,
		contractID,
	)
}

// UpdateStatus changes status and optional metadata.
func UpdateStatus[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	params repo.UpdateMerchantSettlementPlanStatusParams,
) (model.MerchantSettlementPlan, error) {
	const op = "merchantsettlementplanrp.UpdateStatus"

	if !params.Status.IsValid() {
		return model.MerchantSettlementPlan{}, fmt.Errorf("%s: %w", op, model.ErrInvalidMerchantSettlementPlan)
	}

	err := postgres.RequiredTimes(map[string]time.Time{"updated_at": params.UpdatedAt})
	if err != nil {
		return model.MerchantSettlementPlan{}, err
	}

	const query = `
UPDATE merchant_settlement_plans
SET
	status = $2,
	recoverable_amount_minor = COALESCE($3, recoverable_amount_minor),
	metadata = COALESCE($4::jsonb, metadata),
	updated_at = $5
WHERE id = $1
RETURNING` + planColumns

	var metadata any
	if len(params.Metadata) > 0 {
		metadata = metadataOrEmpty(params.Metadata)
	}

	return postgres.QueryOne[model.MerchantSettlementPlan](
		ctx,
		q,
		"update merchant settlement plan status",
		query,
		params.ID,
		params.Status,
		postgres.Nullable(params.RecoverableAmountMinor),
		metadata,
		params.UpdatedAt,
	)
}
