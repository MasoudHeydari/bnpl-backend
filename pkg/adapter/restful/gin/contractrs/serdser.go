package contractrs

import (
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/contractuc"
)

type cancelRequest struct {
	Reason string `json:"reason" example:"customer_requested"`
}

type cancelResponse struct {
	ContractID model.ContractID     `json:"contract_id" example:"3fa85f64-5717-4562-b3fc-2c963f66afa6" format:"uuid"`
	Status     model.ContractStatus `json:"status" example:"canceling"`
}

func toCancelInput(c *gin.Context) (contractuc.CancelInput, bool) {
	const op = "contractrs.toCancelInput"

	authCtx, ok := permission.FromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(
			fmt.Errorf("%s: authentication context is missing", op),
		))
		return contractuc.CancelInput{}, false
	}

	contractID, err := model.ParseContractID(c.Param("contract_id"))
	if err != nil || contractID.IsZero() {
		serdser.SerValidationErr(c, "contract_id", "validation.contract_id_invalid")
		return contractuc.CancelInput{}, false
	}

	idempotencyKey := strings.TrimSpace(c.GetHeader(header.IdempotencyKey))
	if idempotencyKey == "" {
		serdser.SerValidationErr(c, "Idempotency-Key", "validation.idempotency_key_header_required")
		return contractuc.CancelInput{}, false
	}

	var req cancelRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return contractuc.CancelInput{}, false
	}

	return contractuc.CancelInput{
		TenantID:          authCtx.TenantID,
		ContextID:         authCtx.ContextID,
		ContractID:        contractID,
		ExternalSubjectID: authCtx.SubjectID.AsExternalSubjectID(),
		IdempotencyKey:    idempotencyKey,
		Reason:            model.ContractCancellationReason(strings.TrimSpace(req.Reason)),
	}, true
}

func toCancelResponse(output contractuc.CancelOutput) cancelResponse {
	return cancelResponse{
		ContractID: output.Contract.ID,
		Status:     output.Contract.Status,
	}
}
