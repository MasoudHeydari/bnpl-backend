package contractrp

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
)

const merchantSaleColumns = `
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
	sale.completion_method
`

// The only wired origination route prepares a Contract from a Checkout Session.
// Activation alone is not merchant verification. Match the original checkout
// without consulting today's credit, agreement, outlet state, or link version.
// The lateral limit makes each Contract one row in both pagination and counts.
const merchantSalesFrom = `
FROM contracts c
JOIN LATERAL (
    SELECT cs.completed_at, cs.completion_method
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
`

const merchantSalesOrder = `
ORDER BY c.created_at DESC, c.id DESC
`

func merchantSalesArgs(
	merchantProfileID model.MerchantProfileID,
	scope model.MerchantOutletScope,
	purchaseChannel model.PurchaseChannel,
) []any {
	outletIDs := make([]string, 0, len(scope.OutletIDs))
	for _, id := range scope.OutletIDs {
		outletIDs = append(outletIDs, id.String())
	}

	return []any{merchantProfileID, scope.IsAllOutlets(), outletIDs, string(purchaseChannel)}
}

// ListSalesByMerchantProfileID returns one keyset page plus a lookahead row.
func ListSalesByMerchantProfileID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	merchantProfileID model.MerchantProfileID,
	scope model.MerchantOutletScope,
	purchaseChannel model.PurchaseChannel,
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

	args := merchantSalesArgs(merchantProfileID, scope, purchaseChannel)
	keysetWhere, keysetArgs, err := postgres.KeysetWhere("c.created_at", "c.id", page, len(args)+1)
	if err != nil {
		return nil, cerr.InvalidArgument(err)
	}

	query := "SELECT" + merchantSaleColumns + merchantSalesFrom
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
	page pagination.OffsetRequest,
) ([]model.MerchantSale, error) {
	if !scope.IsValid() {
		return nil, cerr.Forbidden(nil)
	}

	page.Order = pagination.OrderDesc
	page.Sort = pagination.DefaultSort
	page.Normalize()

	args := merchantSalesArgs(merchantProfileID, scope, purchaseChannel)
	limitOffsetSQL, limitOffsetArgs := postgres.LimitOffset(page, len(args)+1)
	args = append(args, limitOffsetArgs...)

	return postgres.QueryAll[model.MerchantSale](
		ctx,
		q,
		"list historical merchant sales by page",
		"SELECT"+merchantSaleColumns+merchantSalesFrom+merchantSalesOrder+limitOffsetSQL,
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
) (int64, error) {
	if !scope.IsValid() {
		return 0, cerr.Forbidden(nil)
	}

	type countRow struct {
		Count int64 `db:"count"`
	}

	args := merchantSalesArgs(merchantProfileID, scope, purchaseChannel)
	row, err := postgres.QueryOne[countRow](
		ctx,
		q,
		"count historical merchant sales",
		"SELECT COUNT(*) AS count"+merchantSalesFrom,
		args...,
	)
	if err != nil {
		return 0, err
	}

	return row.Count, nil
}
