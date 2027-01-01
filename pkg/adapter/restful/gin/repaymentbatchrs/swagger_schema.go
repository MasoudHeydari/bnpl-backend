package repaymentbatchrs

import (
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// Schema-only wrappers for the generated Swagger API contract.
// The schema literal is required by Swaggo. TestPaymentLimitSwaggerContract
// checks it against the versioned Core policy; runtime uses that policy directly.
type CreateBatchRequestSchema struct {
	InstallmentIDs []string `json:"installment_ids" binding:"required,min=1,max=100"`
}

type RetryBatchRequestSchema retryRequest

type BatchStatusSchema statusResponse

type StartBatchSchema startResponse

type BatchSuccessSchema struct {
	Data BatchStatusSchema   `json:"data"`
	Meta serdser.SuccessMeta `json:"meta"`
}

type StartBatchSuccessSchema struct {
	Data StartBatchSchema    `json:"data"`
	Meta serdser.SuccessMeta `json:"meta"`
}
