package contractrs

import (
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// CancelRequestSchema is a schema-only contract cancellation request body.
type CancelRequestSchema cancelRequest

// CancelResponseSchema is a schema-only contract cancellation response data.
type CancelResponseSchema cancelResponse

// CancelSuccessSchema is a schema-only success envelope for contract cancellation.
type CancelSuccessSchema struct {
	Data CancelResponseSchema            `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}
