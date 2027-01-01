package checkoutprojection

import "github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"

// CancelSuccessSchema is a schema-only success envelope for checkout cancellation.
type CancelSuccessSchema struct {
	Data CancelResponseSchema            `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
} // @name checkoutsessionrs.CancelSuccessSchema
