package merchantcommercialtermsrs

import (
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// SuccessSchema documents the proposal and review response envelope.
type SuccessSchema struct {
	Data commandResult                   `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}
