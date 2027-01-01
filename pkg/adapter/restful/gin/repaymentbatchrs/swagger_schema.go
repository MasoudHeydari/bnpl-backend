package repaymentbatchrs

import (
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// Schema-only wrappers for the generated Swagger API contract.
// The schema literal is required by Swaggo. TestPaymentLimitSwaggerContract
// checks it against the versioned Core policy; runtime uses that policy directly.
type CreateRepaymentRequestSchema struct {
	InstallmentIDs []string `json:"installment_ids" binding:"required,min=1,max=100"`
}

type RetryPaymentRequestSchema retryRequest

type PaymentStatusSchema statusResponse

type PaymentSuccessSchema struct {
	Data PaymentStatusSchema `json:"data"`
	Meta serdser.SuccessMeta `json:"meta"`
}
