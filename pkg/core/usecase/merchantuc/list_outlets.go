package merchantuc

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ListOutlets returns the authenticated merchant's merchant outlets (selling points).
//
// All outlet statuses are included. An empty list is a successful result,
// including when no merchant profile exists for the external subject ID.
func (uc *UseCase) ListOutlets(ctx context.Context, input ListOutletsInput) (ListOutletsOutput, error) {
	if input.ExternalMerchantID.IsZero() {
		return ListOutletsOutput{}, merchantIDRequiredError()
	}

	if !input.OutletScope.IsValid() {
		return ListOutletsOutput{}, cerr.Forbidden(nil)
	}

	if !input.Mode.IsValid() {
		return ListOutletsOutput{}, invalidPaginationModeError()
	}

	switch input.Mode {
	case PaginationModeKeyset:
		return uc.listOutletsKeyset(ctx, input)

	case PaginationModePage:
		return uc.listOutletsPage(ctx, input)

	default:
		return ListOutletsOutput{}, invalidPaginationModeError()
	}
}

func (uc *UseCase) listOutletsKeyset(ctx context.Context, input ListOutletsInput) (ListOutletsOutput, error) {
	page := input.Keyset
	page.Order = pagination.OrderDesc
	page.Normalize()
	if err := page.Validate(); err != nil {
		return ListOutletsOutput{}, invalidPaginationError(err)
	}

	fetchLimit := page.Limit + 1
	fetchPage := page
	fetchPage.Limit = fetchLimit

	outlets, err := uc.loadOutlets(ctx, input.ExternalMerchantID, func(
		ctx context.Context,
		outletQ repo.MerchantOutletConnQueryer,
		merchantID model.ExternalMerchantID,
	) ([]model.MerchantOutlet, error) {
		return outletQ.ListByMerchantIDKeyset(ctx, merchantID, input.OutletScope, fetchPage)
	})
	if err != nil {
		return ListOutletsOutput{}, err
	}

	hasNext := len(outlets) > page.Limit
	if hasNext {
		outlets = outlets[:page.Limit]
	}

	meta := pagination.KeysetMeta{
		PaginationType: "keyset",
		Limit:          page.Limit,
		HasNext:        hasNext,
	}

	if hasNext && len(outlets) > 0 {
		last := outlets[len(outlets)-1]
		afterID := last.ID.String()
		afterCreatedAt := last.CreatedAt.UTC().Format(time.RFC3339Nano)
		meta.NextAfterID = &afterID
		meta.NextAfterCreatedAt = &afterCreatedAt
	}

	return ListOutletsOutput{
		Outlets: outlets,
		Keyset:  &meta,
	}, nil
}

func (uc *UseCase) listOutletsPage(ctx context.Context, input ListOutletsInput) (ListOutletsOutput, error) {
	page := input.Offset
	page.Order = pagination.OrderDesc
	page.Sort = pagination.DefaultSort
	page.Normalize()

	var (
		outlets []Outlet
		total   int64
	)

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		merchantProfileQ := uc.merchantProfile.Conn(conn)
		profile, err := merchantProfileQ.GetByMerchantID(ctx, input.ExternalMerchantID)
		if err != nil {
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				outlets = nil
				total = 0
				return nil
			}

			return err
		}

		// Outlet rows store the external merchant identity, not merchant_profiles.id.
		merchantID := profile.ExternalMerchantID

		outletQ := uc.outlet.Conn(conn)
		count, countErr := outletQ.CountByMerchantID(ctx, merchantID, input.OutletScope)
		if countErr != nil {
			return countErr
		}

		total = count

		rows, listErr := outletQ.ListByMerchantIDOffset(ctx, merchantID, input.OutletScope, page)
		if listErr != nil {
			return listErr
		}

		outlets = mapOutlets(rows)
		return nil
	})
	if err != nil {
		return ListOutletsOutput{}, err
	}

	meta := pagination.NewPageMeta(page, total)
	return ListOutletsOutput{
		Outlets: outlets,
		Page:    &meta,
	}, nil
}

func (uc *UseCase) loadOutlets(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	listFn func(
		ctx context.Context,
		outletQ repo.MerchantOutletConnQueryer,
		merchantID model.ExternalMerchantID,
	) ([]model.MerchantOutlet, error),
) ([]Outlet, error) {
	var outlets []Outlet

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		merchantProfileQ := uc.merchantProfile.Conn(conn)
		profile, err := merchantProfileQ.GetByMerchantID(ctx, merchantID)
		if err != nil {
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				outlets = nil
				return nil
			}

			return err
		}

		outletQ := uc.outlet.Conn(conn)
		rows, listErr := listFn(ctx, outletQ, profile.ExternalMerchantID)
		if listErr != nil {
			return listErr
		}

		outlets = mapOutlets(rows)
		return nil
	})
	if err != nil {
		return nil, err
	}

	return outlets, nil
}

func mapOutlets(rows []model.MerchantOutlet) []Outlet {
	outlets := make([]Outlet, 0, len(rows))
	for _, row := range rows {
		outlets = append(outlets, Outlet{
			ID:                   row.ID,
			ExternalOutletID:     row.ExternalOutletID,
			DisplayName:          row.DisplayName,
			Presences:            row.Presences,
			OrderPreparationOnly: row.OrderPreparationOnly,
			Status:               row.Status,
			Jurisdiction:         row.Jurisdiction,
			CreatedAt:            row.CreatedAt,
			UpdatedAt:            row.UpdatedAt,
		})
	}

	return outlets
}

// ListOutletsInput identifies the authenticated external merchant and pagination mode.
//
// ExternalMerchantID is the Merchant Workspace identity (merchant_profiles.external_merchant_id), not merchant_profiles.id.
//
// Exactly one of Keyset or Offset is consumed according to Mode.
type ListOutletsInput struct {
	// ExternalMerchantID is the resolved Merchant identity mapped to merchant_profiles.external_merchant_id.
	ExternalMerchantID model.ExternalMerchantID
	// OutletScope is the resolved authorization scope for the query.
	OutletScope model.MerchantOutletScope
	// Mode selects the pagination mode.
	Mode PaginationMode
	// Keyset carries keyset pagination parameters or results.
	Keyset pagination.KeysetRequest
	// Offset carries offset pagination parameters or results.
	Offset pagination.OffsetRequest
}

// ListOutletsOutput carries the outlet page and pagination metadata for the selected mode.
//
// Keyset is set when Mode is keyset. Page is set when Mode is page.
type ListOutletsOutput struct {
	// Outlets lists the outlet records.
	Outlets []Outlet
	// Keyset carries keyset pagination parameters or results.
	Keyset *pagination.KeysetMeta
	// Page carries pagination request or response metadata.
	Page *pagination.PageMeta
}
