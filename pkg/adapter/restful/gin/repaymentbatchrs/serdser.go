package repaymentbatchrs

import (
	"fmt"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/repaymentbatchuc"
)

type statusResponse struct {
	ID               uuid.UUID                  `json:"id"`
	Status           string                     `json:"status"`
	TotalAmountMinor uint64                     `json:"total_amount_minor"`
	Currency         string                     `json:"currency"`
	RedirectURL      string                     `json:"redirect_url,omitempty"`
	SepRetry         *sepRetrySelectionResponse `json:"sep_retry,omitempty"`
}

type sepRetrySelectionResponse struct {
	SelectionID uuid.UUID               `json:"selection_id"`
	Disclosures []sepDisclosureResponse `json:"disclosures"`
}

type sepDisclosureResponse struct {
	Mode    model.SepRetryMode `json:"mode"`
	Version string             `json:"disclosure_version"`
	Text    string             `json:"disclosure"`
}

type retryRequest struct {
	SelectionID       uuid.UUID          `json:"selection_id" binding:"required"`
	Mode              model.SepRetryMode `json:"mode" binding:"required"`
	DisclosureVersion string             `json:"disclosure_version" binding:"required"`
	Confirmed         bool               `json:"customer_confirmed_retry" binding:"required"`
}

func toCustomerPaymentResponse(view repaymentbatchuc.CustomerPaymentObservation) statusResponse {
	out := toStatusResponse(view.Batch)
	out.RedirectURL = view.RedirectURL
	if view.SelectionID != uuid.Nil {
		out.SepRetry = &sepRetrySelectionResponse{SelectionID: view.SelectionID}
		for _, mode := range []model.SepRetryMode{model.SepRetryNeverDispatched, model.SepRetryUnresolvedAfterWindow} {
			out.SepRetry.Disclosures = append(out.SepRetry.Disclosures, sepDisclosureResponse{
				Mode: mode, Version: mode.DisclosureVersion(), Text: commandreceipt.CheckoutSepRetryDisclosure(mode),
			})
		}
	}
	return out
}

type startResponse struct {
	ID          uuid.UUID `json:"id"`
	Status      string    `json:"status"`
	RedirectURL string    `json:"redirect_url,omitempty"`
}

func input(c *gin.Context) (uuid.UUID, permission.AuthContext, bool) {
	auth, ok := permission.FromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("authenticated customer is required")))
		return uuid.Nil, permission.AuthContext{}, false
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil || id == uuid.Nil {
		serdser.SerValidationErr(c, "id", "validation.repayment_batch_id_invalid")
		return uuid.Nil, permission.AuthContext{}, false
	}

	return id, auth, true
}

// Create takes only BNPL installment IDs. The server loads authoritative
// customer obligations, validates their payable amounts and resolves FC
// economic references using a trusted service, never customer-supplied rules.
type createRequest struct {
	InstallmentIDs []string `json:"installment_ids" binding:"required,min=1,max=50"`
}

func toStatusResponse(row repo.RepaymentBatchRow) statusResponse {
	return statusResponse{
		ID:               row.ID,
		Status:           string(row.Status),
		TotalAmountMinor: row.TotalAmountMinor,
		Currency:         string(row.Currency),
	}
}

func toStartResponse(id uuid.UUID, result extcollection.Result) startResponse {
	return startResponse{
		ID:          id,
		Status:      string(result.Status),
		RedirectURL: result.PaymentLink,
	}
}

func toCreateParams(c *gin.Context) (model.ExternalSubjectID, []model.InstallmentID, string, bool) {
	auth, ok := permission.FromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("authenticated customer required")))
		return model.ExternalSubjectID{}, nil, "", false
	}

	key, ok := repaymentKey(c)
	if !ok {
		return model.ExternalSubjectID{}, nil, "", false
	}

	var req createRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return model.ExternalSubjectID{}, nil, "", false
	}

	ids := make([]model.InstallmentID, 0, len(req.InstallmentIDs))
	for _, raw := range req.InstallmentIDs {
		id, err := model.ParseInstallmentID(raw)
		if err != nil || id.IsZero() {
			serdser.SerValidationErr(c, "installment_ids", "validation.installment_id_invalid")
			return model.ExternalSubjectID{}, nil, "", false
		}

		ids = append(ids, id)
	}

	return auth.SubjectID.AsExternalSubjectID(), ids, key, true
}

func repaymentKey(c *gin.Context) (string, bool) {
	key := c.GetHeader(header.IdempotencyKey)
	if key == "" || len(key) > 256 {
		serdser.SerValidationErr(c, header.IdempotencyKey, "validation.idempotency_key_header_required")
		return "", false
	}

	return key, true
}
