package contractrp

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
)

var merchantSaleColumns = `
	c.id,
	c.customer_id,
	c.merchant_outlet_id,
	c.purchase_channel,
	c.requested_amount_minor,
	c.remaining_principal_amount_minor,
	c.currency,
	c.installment_count,
	c.status,
	c.activated_at,
	c.created_at,
	sale.completed_at AS checkout_completed_at,
	sale.completion_method,
    sale.point_id,
    CASE WHEN sale.point_id IS NOT NULL THEN sale.point_plan_id END AS point_plan_id,
    CASE WHEN sale.point_id IS NOT NULL THEN c.financing_plan_version_id END AS point_plan_version_id,
    CASE WHEN sale.point_id IS NOT NULL THEN c.financing_plan_code END AS point_plan_code,
    CASE WHEN sale.point_id IS NOT NULL THEN c.credit_kind END AS point_credit_kind,
    mp.display_name AS point_merchant_display_name,
    CASE WHEN sale.point_id IS NOT NULL THEN sale.point_description END AS point_description,
    CASE WHEN sale.point_id IS NOT NULL THEN ` + postgres.PointUpfrontReceivedSQL("c") + ` END AS point_upfront_received_minor,
    CASE WHEN sale.point_id IS NOT NULL THEN c.approved_financed_amount_minor END AS point_financed_amount_minor,
    CASE WHEN sp.id IS NOT NULL THEN
        CASE WHEN c.status='canceled' THEN 0 ELSE COALESCE(adjustment.revised_net_amount_minor,sp.net_settlement_amount_minor) END
    END AS point_settlement_payable_minor,
    sp.status AS point_settlement_plan_status,
    COALESCE(payout.observations, '[]'::jsonb) AS point_payout_observations
`

// The only wired origination route prepares a Contract from a Checkout Session.
// Activation alone is not merchant verification. Match the original checkout
// without consulting today's credit, agreement, outlet state, or link version.
// The lateral limit makes each Contract one row in both pagination and counts.
const merchantSalesFrom = `
FROM contracts c
JOIN LATERAL (
    SELECT cs.completed_at, cs.completion_method,
           cs.merchant_acceptance_point_id AS point_id,
           cs.selected_point_plan_id AS point_plan_id,
           cs.point_purchase_description AS point_description
    FROM checkout_sessions cs
    WHERE cs.contract_id = c.id
      AND cs.merchant_profile_id = c.merchant_profile_id
      AND cs.merchant_outlet_id IS NOT DISTINCT FROM c.merchant_outlet_id
      AND cs.customer_id = c.customer_id
      AND cs.purchase_channel = c.purchase_channel
      AND cs.status = 'completed'
      AND ((c.purchase_channel = 'payment_link' AND cs.completion_method = 'automatic')
           OR (c.purchase_channel IN ('online', 'pos') AND cs.completion_method = 'merchant_verified'))
    ORDER BY cs.completed_at, cs.id
    LIMIT 1
) sale ON TRUE
`

// Purchase details are a read projection of the same frozen contract and existing
// settlement plan; counts do not need these joins. No payout is inferred from
// the plan status; the settlement detail API remains the payout authority.
const merchantSaleDetails = `
LEFT JOIN merchant_profiles mp ON mp.id=c.merchant_profile_id AND sale.point_id IS NOT NULL
LEFT JOIN merchant_settlement_plans sp ON sp.contract_id=c.id AND sale.point_id IS NOT NULL
LEFT JOIN LATERAL (
    SELECT revised_net_amount_minor FROM merchant_settlement_adjustments
    WHERE plan_id=sp.id AND left(command_key,16) <> 'late_settlement:'
    ORDER BY revised_gross_amount_minor ASC, created_at DESC, id DESC LIMIT 1
) adjustment ON TRUE
LEFT JOIN LATERAL (
    SELECT jsonb_agg(jsonb_build_object(
        'sequence', si.sequence, 'amount_minor', si.amount_minor,
        'schedule_status', si.status,
        'observed_payout_status', si.payout_status_evidence->>'status',
        'observed_at', si.payout_status_evidence->'status_changed_at',
        'evidence_conflict', si.payout_status_conflict
    ) ORDER BY si.sequence) AS observations
    FROM merchant_settlement_installments si
    WHERE si.plan_id=sp.id
) payout ON TRUE
`

const merchantSalesWhere = `
WHERE c.merchant_profile_id = $1
  AND c.activated_at IS NOT NULL
  AND c.status NOT IN ('payment_pending', 'expired')
  AND ($2 OR EXISTS (
    SELECT 1 FROM merchant_outlets o
    WHERE o.id = c.merchant_outlet_id
      AND o.merchant_profile_id = c.merchant_profile_id
      AND o.external_outlet_id = ANY($3::text[]::uuid[])
  ))
  AND ($4 = '' OR c.purchase_channel = $4)
  AND ($5::uuid IS NULL OR c.id = $5)
`

const merchantSalesOrder = `
ORDER BY c.created_at DESC, c.id DESC
`

func merchantSalesArgs(
	merchantProfileID model.MerchantProfileID,
	scope model.MerchantOutletScope,
	purchaseChannel model.PurchaseChannel,
	receiptID *model.ContractID,
) []any {
	outletIDs := make([]string, 0, len(scope.OutletIDs))
	for _, id := range scope.OutletIDs {
		outletIDs = append(outletIDs, id.String())
	}

	return []any{merchantProfileID, scope.IsAllOutlets(), outletIDs, string(purchaseChannel), receiptID}
}

// ListSalesByMerchantProfileID returns one keyset page plus a lookahead row.
func ListSalesByMerchantProfileID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	merchantProfileID model.MerchantProfileID,
	scope model.MerchantOutletScope,
	purchaseChannel model.PurchaseChannel,
	receiptID *model.ContractID,
	page pagination.KeysetRequest,
) ([]model.MerchantSale, error) {
	if !scope.IsValid() {
		return nil, cerr.Forbidden(nil)
	}

	page.Order = pagination.OrderDesc
	page.Normalize()
	if err := page.Validate(); err != nil {
		return nil, cerr.InvalidArgument(err)
	}

	args := merchantSalesArgs(merchantProfileID, scope, purchaseChannel, receiptID)
	keysetWhere, keysetArgs, err := postgres.KeysetWhere("c.created_at", "c.id", page, len(args)+1)
	if err != nil {
		return nil, cerr.InvalidArgument(err)
	}

	query := "SELECT" + merchantSaleColumns + merchantSalesFrom + merchantSaleDetails + merchantSalesWhere
	if keysetWhere != "" {
		query += " AND " + keysetWhere
		args = append(args, keysetArgs...)
	}

	// The normalized public limit still needs one internal lookahead, including
	// when a merchant asks for the maximum page size.
	limitSQL := fmt.Sprintf("LIMIT $%d", len(args)+1)
	args = append(args, page.Limit+1)

	return postgres.QueryAll[model.MerchantSale](
		ctx,
		q,
		"list historical merchant sales",
		query+merchantSalesOrder+limitSQL,
		args...,
	)
}

// ListSalesByMerchantProfileIDOffset returns one page of successful historical sales.
func ListSalesByMerchantProfileIDOffset[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	merchantProfileID model.MerchantProfileID,
	scope model.MerchantOutletScope,
	purchaseChannel model.PurchaseChannel,
	receiptID *model.ContractID,
	page pagination.OffsetRequest,
) ([]model.MerchantSale, error) {
	if !scope.IsValid() {
		return nil, cerr.Forbidden(nil)
	}

	page.Order = pagination.OrderDesc
	page.Sort = pagination.DefaultSort
	page.Normalize()

	args := merchantSalesArgs(merchantProfileID, scope, purchaseChannel, receiptID)
	limitOffsetSQL, limitOffsetArgs := postgres.LimitOffset(page, len(args)+1)
	args = append(args, limitOffsetArgs...)

	return postgres.QueryAll[model.MerchantSale](
		ctx,
		q,
		"list historical merchant sales by page",
		"SELECT"+merchantSaleColumns+merchantSalesFrom+merchantSaleDetails+merchantSalesWhere+merchantSalesOrder+limitOffsetSQL,
		args...,
	)
}

// CountSalesByMerchantProfileID counts the same successful sales as both list modes.
func CountSalesByMerchantProfileID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	merchantProfileID model.MerchantProfileID,
	scope model.MerchantOutletScope,
	purchaseChannel model.PurchaseChannel,
	receiptID *model.ContractID,
) (int64, error) {
	if !scope.IsValid() {
		return 0, cerr.Forbidden(nil)
	}

	type countRow struct {
		Count int64 `db:"count"`
	}

	args := merchantSalesArgs(merchantProfileID, scope, purchaseChannel, receiptID)
	row, err := postgres.QueryOne[countRow](
		ctx,
		q,
		"count historical merchant sales",
		"SELECT COUNT(*) AS count"+merchantSalesFrom+merchantSalesWhere,
		args...,
	)
	if err != nil {
		return 0, err
	}

	return row.Count, nil
}
