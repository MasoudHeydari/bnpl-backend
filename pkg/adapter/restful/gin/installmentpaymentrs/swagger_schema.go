package installmentpaymentrs

import "github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"

// CreatePaymentAttemptRequestSchema is the single-installment payment request.
type CreatePaymentAttemptRequestSchema createPaymentAttemptRequest

// SingleCollectionSuccessSchema is the single-installment Collection envelope.
type SingleCollectionSuccessSchema struct {
	Data collectionResponse              `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}
