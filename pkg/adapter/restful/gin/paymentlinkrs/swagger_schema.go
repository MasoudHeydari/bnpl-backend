package paymentlinkrs

import (
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// ResolvePublicSuccessSchema documents GET /api/v1/payment-links/{payment_link_token}.
type ResolvePublicSuccessSchema struct {
	Data resolvePublicResponse           `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// CreateCheckoutSessionSuccessSchema documents POST .../checkout-sessions.
type CreateCheckoutSessionSuccessSchema struct {
	Data createCheckoutSessionResponse   `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// GetCheckoutSessionSuccessSchema documents GET .../checkout-sessions/{checkout_session_token}.
type GetCheckoutSessionSuccessSchema struct {
	Data getCheckoutSessionResponse      `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// SelectSelectionSuccessSchema documents PUT .../selection.
type SelectSelectionSuccessSchema struct {
	Data selectSelectionResponse         `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// ConfirmSuccessSchema documents POST .../confirm.
type ConfirmSuccessSchema struct {
	Data confirmResponse                 `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}
