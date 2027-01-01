package merchantrs

import (
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// OutletSchema is a schema-only merchant-branch list item.
type OutletSchema outletResponse

// OutletsListSuccessSchema is a schema-only success envelope for listing merchant outlets.
//
// Data is the branch array returned by SerKeyset or SerPage. Meta.pagination
// carries keyset or page pagination state when present.
type OutletsListSuccessSchema struct {
	Data []OutletSchema      `json:"data"`
	Meta serdser.SuccessMeta `json:"meta"`
}

// ProfileSchema is a schema-only merchant profile payload.
type ProfileSchema profileResponse

// GetSuccessSchema is a schema-only success envelope for the merchant profile.
type GetSuccessSchema struct {
	Data ProfileSchema                   `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// SaleSchema is a schema-only merchant-sale list item.
type SaleSchema saleResponse

// SalesListSuccessSchema is a schema-only success envelope for listing merchant sales.
//
// Data is the sale array returned by SerKeyset or SerPage. Meta.pagination
// carries keyset or page pagination state when present.
type SalesListSuccessSchema struct {
	Data []SaleSchema        `json:"data"`
	Meta serdser.SuccessMeta `json:"meta"`
}
