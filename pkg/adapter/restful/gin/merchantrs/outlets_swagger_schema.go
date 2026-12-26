package merchantrs

import "github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"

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
