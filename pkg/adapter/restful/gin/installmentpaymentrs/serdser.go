package installmentpaymentrs

import (
	"fmt"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/repaymentbatchuc"
)

type createPaymentAttemptRequest struct {
	Channel string `json:"payment_channel" binding:"required" example:"gateway" enums:"gateway,bank_transfer,wallet"`
}

type singlePaymentInput struct {
	Subject        model.ExternalSubjectID
	ContractID     model.ContractID
	InstallmentID  model.InstallmentID
	IdempotencyKey string
	Channel        model.PaymentChannel
}

func toCreatePaymentAttemptInput(c *gin.Context) (singlePaymentInput, bool) {
	const op = "installmentpaymentrs.toCreatePaymentAttemptInput"

	authCtx, ok := permission.FromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(
			fmt.Errorf("%s: authentication context is missing", op),
		))
		return singlePaymentInput{}, false
	}

	idempotencyKey := c.GetHeader(header.IdempotencyKey)
	if idempotencyKey == "" || len(idempotencyKey) > 256 {
		serdser.SerValidationErr(c, header.IdempotencyKey, "validation.idempotency_key_header_required")
		return singlePaymentInput{}, false
	}

	contractID, err := model.ParseContractID(c.Param("contract_id"))
	if err != nil || contractID.IsZero() {
		serdser.SerValidationErr(c, "contract_id", "validation.contract_id_invalid")
		return singlePaymentInput{}, false
	}

	installmentID, err := model.ParseInstallmentID(c.Param("installment_id"))
	if err != nil || installmentID.IsZero() {
		serdser.SerValidationErr(c, "installment_id", "validation.installment_id_invalid")
		return singlePaymentInput{}, false
	}

	var req createPaymentAttemptRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return singlePaymentInput{}, false
	}

	channel := model.PaymentChannel(req.Channel)
	if !channel.IsValid() {
		serdser.SerValidationErr(c, "payment_channel", "validation.channel_invalid")
		return singlePaymentInput{}, false
	}

	return singlePaymentInput{
		ContractID:     contractID,
		InstallmentID:  installmentID,
		Subject:        authCtx.SubjectID.AsExternalSubjectID(),
		IdempotencyKey: idempotencyKey,
		Channel:        channel,
	}, true
}

// collectionResponse exposes the local durable Collection, never provider identities.
type collectionResponse struct {
	CollectionID  uuid.UUID                  `json:"collection_id" format:"uuid"`
	InstallmentID model.InstallmentID        `json:"installment_id" format:"uuid"`
	AmountMinor   uint64                     `json:"amount_minor"`
	Currency      model.Currency             `json:"currency"`
	Status        model.RepaymentBatchStatus `json:"status"`
	Channel       model.PaymentChannel       `json:"payment_channel"`
	RedirectURL   string                     `json:"redirect_url,omitempty"`
}

func toCollectionResponse(input singlePaymentInput, view repaymentbatchuc.CustomerPaymentObservation) collectionResponse {
	return collectionResponse{CollectionID: view.Batch.ID, InstallmentID: input.InstallmentID,
		AmountMinor: view.Batch.TotalAmountMinor, Currency: view.Batch.Currency,
		Status: view.Batch.Status, Channel: input.Channel, RedirectURL: view.RedirectURL}
}
