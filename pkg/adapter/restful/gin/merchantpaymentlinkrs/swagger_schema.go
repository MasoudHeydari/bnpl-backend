package merchantpaymentlinkrs

import (
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// CreateRequestSchema is a schema-only representation of the create body.
type CreateRequestSchema createRequest

// RotateRequestSchema is a schema-only representation of the optional rotate body.
type RotateRequestSchema rotateRequest

// LinkResponseSchema is a schema-only representation of one payment-link row.
type LinkResponseSchema linkResponse

// CreateResponseSchema is a schema-only representation of create/rotate issuance data.
type CreateResponseSchema createResponse

// RotateResponseSchema is a schema-only representation of rotate response data.
type RotateResponseSchema rotateResponse

// RevokeResponseSchema is a schema-only representation of revoke response data.
type RevokeResponseSchema revokeResponse

// CreateSuccessSchema is a schema-only success envelope for create.
type CreateSuccessSchema struct {
	Data CreateResponseSchema            `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// ListSuccessSchema is a schema-only success envelope for list.
//
// Data is a list: empty when the merchant has no payment links yet.
type ListSuccessSchema struct {
	Data []LinkResponseSchema            `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// GetSuccessSchema is a schema-only success envelope for get.
type GetSuccessSchema struct {
	Data LinkResponseSchema              `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// RotateSuccessSchema is a schema-only success envelope for rotate.
type RotateSuccessSchema struct {
	Data RotateResponseSchema            `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// RevokeSuccessSchema is a schema-only success envelope for revoke.
type RevokeSuccessSchema struct {
	Data RevokeResponseSchema            `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// HistorySuccessSchema is a schema-only success envelope for history.
type HistorySuccessSchema struct {
	Data []LinkResponseSchema            `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}
