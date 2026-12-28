package merchantuc

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ListSales returns the authenticated merchant's successful historical sales.
//
// An empty list is a successful result, including when no merchant profile exists
// for the external subject ID. Optional purchase_channel is applied in SQL so
// keyset HasNext and page totals stay correct.
func (uc *UseCase) ListSales(ctx context.Context, input ListSalesInput) (ListSalesOutput, error) {
	if input.ExternalMerchantID.IsZero() {
		return ListSalesOutput{}, merchantIDRequiredError()
	}

	if !input.OutletScope.IsValid() {
		return ListSalesOutput{}, cerr.Forbidden(nil)
	}

	if input.PurchaseChannel != "" && !input.PurchaseChannel.IsValid() {
		return ListSalesOutput{}, cerr.NewPublic(
			cerr.CodeInvalidArgument,
			"error.purchase_channel_invalid",
			nil,
			cerr.Details{
				Fields: []string{"purchase_channel"},
				Violations: []cerr.Violation{{
					Code:       "INVALID",
					MessageKey: "error.purchase_channel_invalid",
					Fields:     []string{"purchase_channel"},
				}},
			},
		)
	}

	if !input.Mode.IsValid() {
		return ListSalesOutput{}, invalidPaginationModeError()
	}

	switch input.Mode {
	case PaginationModeKeyset:
		return uc.listSalesKeyset(ctx, input)

	case PaginationModePage:
		return uc.listSalesPage(ctx, input)

	default:
		return ListSalesOutput{}, invalidPaginationModeError()
	}
}

func (uc *UseCase) listSalesKeyset(ctx context.Context, input ListSalesInput) (ListSalesOutput, error) {
	page := input.Keyset
	page.Order = pagination.OrderDesc
	page.Normalize()
	if err := page.Validate(); err != nil {
		return ListSalesOutput{}, invalidPaginationError(err)
	}

	sales, err := uc.loadSales(ctx, input.ExternalMerchantID, func(
		ctx context.Context,
		contractQ repo.ContractConnQueryer,
		merchantProfileID model.MerchantProfileID,
	) ([]model.MerchantSale, error) {
		return contractQ.ListSalesByMerchantProfileID(
			ctx,
			merchantProfileID,
			input.OutletScope,
			input.PurchaseChannel,
			page,
		)
	})
	if err != nil {
		return ListSalesOutput{}, err
	}

	hasNext := len(sales) > page.Limit
	if hasNext {
		sales = sales[:page.Limit]
	}

	meta := pagination.KeysetMeta{
		PaginationType: "keyset",
		Limit:          page.Limit,
		HasNext:        hasNext,
	}

	if hasNext && len(sales) > 0 {
		last := sales[len(sales)-1]
		afterID := last.ID.String()
		afterCreatedAt := last.CreatedAt.UTC().Format(time.RFC3339Nano)
		meta.NextAfterID = &afterID
		meta.NextAfterCreatedAt = &afterCreatedAt
	}

	return ListSalesOutput{
		Sales:  sales,
		Keyset: &meta,
	}, nil
}

func (uc *UseCase) listSalesPage(ctx context.Context, input ListSalesInput) (ListSalesOutput, error) {
	page := input.Offset
	page.Order = pagination.OrderDesc
	page.Sort = pagination.DefaultSort
	page.Normalize()

	var (
		sales []Sale
		total int64
	)

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.ReadSnapshot(ctx, func(ctx context.Context, tx repo.Tx) error {
			merchantProfileQ := uc.merchantProfile.Tx(tx)
			profile, err := merchantProfileQ.GetByMerchantID(ctx, input.ExternalMerchantID)
			if err != nil {
				if cerr.IsCode(err, cerr.CodeResourceNotFound) {
					sales = nil
					total = 0
					return nil
				}

				return err
			}

			contractQ := uc.contract.Tx(tx)
			count, countErr := contractQ.CountSalesByMerchantProfileID(
				ctx,
				profile.ID,
				input.OutletScope,
				input.PurchaseChannel,
			)
			if countErr != nil {
				return countErr
			}

			total = count

			rows, listErr := contractQ.ListSalesByMerchantProfileIDOffset(
				ctx,
				profile.ID,
				input.OutletScope,
				input.PurchaseChannel,
				page,
			)
			if listErr != nil {
				return listErr
			}

			sales = rows
			return nil
		})
	})
	if err != nil {
		return ListSalesOutput{}, err
	}

	meta := pagination.NewPageMeta(page, total)
	return ListSalesOutput{
		Sales: sales,
		Page:  &meta,
	}, nil
}

func (uc *UseCase) loadSales(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	listFn func(
		ctx context.Context,
		contractQ repo.ContractConnQueryer,
		merchantProfileID model.MerchantProfileID,
	) ([]model.MerchantSale, error),
) ([]Sale, error) {
	var sales []Sale

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		merchantProfileQ := uc.merchantProfile.Conn(conn)
		profile, err := merchantProfileQ.GetByMerchantID(ctx, merchantID)
		if err != nil {
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				sales = nil
				return nil
			}

			return err
		}

		contractQ := uc.contract.Conn(conn)
		rows, listErr := listFn(ctx, contractQ, profile.ID)
		if listErr != nil {
			return listErr
		}

		sales = rows
		return nil
	})
	if err != nil {
		return nil, err
	}

	return sales, nil
}

// ListSalesInput identifies the authenticated external merchant and pagination mode.
//
// ExternalMerchantID is the Merchant Workspace identity (merchant_profiles.external_merchant_id), not merchant_profiles.id.
//
// Exactly one of Keyset or Offset is consumed according to Mode.
type ListSalesInput struct {
	// ExternalMerchantID is the resolved Merchant identity mapped to merchant_profiles.external_merchant_id.
	ExternalMerchantID model.ExternalMerchantID
	// OutletScope is the resolved authorization scope for the query.
	OutletScope model.MerchantOutletScope
	// PurchaseChannel optionally filters sales to one trusted channel
	// (for example payment_link). Empty means all channels.
	PurchaseChannel model.PurchaseChannel
	// Mode selects the pagination mode.
	Mode PaginationMode
	// Keyset carries keyset pagination parameters or results.
	Keyset pagination.KeysetRequest
	// Offset carries offset pagination parameters or results.
	Offset pagination.OffsetRequest
}

// ListSalesOutput carries the sales page and pagination metadata for the selected mode.
//
// Keyset is set when Mode is keyset. Page is set when Mode is page.
type ListSalesOutput struct {
	// Sales lists the sale records.
	Sales []Sale
	// Keyset carries keyset pagination parameters or results.
	Keyset *pagination.KeysetMeta
	// Page carries pagination request or response metadata.
	Page *pagination.PageMeta
}
