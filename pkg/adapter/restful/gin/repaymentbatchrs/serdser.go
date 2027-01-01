package repaymentbatchrs

import (
	"context"
	"fmt"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/checkoutprojection"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/paymentview"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	paymentlimitsv1 "github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/paymentlimits/v1"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/repaymentbatchuc"
)

type statusResponse struct {
	Payment            checkoutprojection.PaymentSchema `json:"payment"`
	SepRetry           *sepRetrySelectionResponse       `json:"sep_retry,omitempty"`
	ProviderOutcome    extcollection.ProviderOutcome    `json:"provider_outcome,omitempty" swaggertype:"string" enums:"not_started,pending,unknown,succeeded,failed,reversed"`
	PostingOutcome     extcollection.PostingOutcome     `json:"posting_outcome,omitempty" swaggertype:"string" enums:"not_posted,pending,posted,reversal_pending,reversed"`
	ReplacementCreated *bool                            `json:"replacement_attempt_created,omitempty"`
}

type sepRetrySelectionResponse struct {
	SelectionID uuid.UUID                                     `json:"selection_id"`
	Disclosures []checkoutprojection.SepRetryDisclosureSchema `json:"disclosures"`
	// FC admission and explicit customer consent are required, not inferred from selection.
	AdmissionRequired       bool `json:"admission_required"`
	CustomerConsentRequired bool `json:"customer_consent_required"`
}

type retryRequest struct {
	SelectionID       uuid.UUID          `json:"selection_id" binding:"required"`
	Mode              model.SepRetryMode `json:"mode" binding:"required"`
	DisclosureVersion string             `json:"disclosure_version" binding:"required"`
	Confirmed         bool               `json:"retry_confirmed" binding:"required"`
}

func toCustomerPaymentResponse(ctx context.Context, view repaymentbatchuc.CustomerPaymentObservation) statusResponse {
	out := toStatusResponse(view.Batch)
	out.Payment.RedirectURL = view.RedirectURL
	if view.RedirectURL != "" {
		out.Payment.Status = "requires_customer_action"
		out.Payment.NextAction = "resume_payment"
	}
	out.ProviderOutcome = view.ProviderOutcome
	out.PostingOutcome = view.PostingOutcome
	out.ReplacementCreated = view.ReplacementCreated
	if view.SelectionID != uuid.Nil {
		out.SepRetry = &sepRetrySelectionResponse{SelectionID: view.SelectionID, AdmissionRequired: true, CustomerConsentRequired: true}
		out.SepRetry.Disclosures = checkoutprojection.ProjectSepRetryDisclosures(ctx)
		if out.Payment.RedirectURL == "" {
			out.Payment.NextAction = "review_retry"
		}
	}
	return out
}

func input(c *gin.Context) (uuid.UUID, permission.AuthContext, bool) {
	auth, ok := permission.FromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("authenticated customer is required")))
		return uuid.Nil, permission.AuthContext{}, false
	}

	id, err := uuid.Parse(c.Param("payment_id"))
	if err != nil || id == uuid.Nil {
		serdser.SerValidationErr(c, "payment_id", "validation.repayment_batch_id_invalid")
		return uuid.Nil, permission.AuthContext{}, false
	}

	return id, auth, true
}

// Create takes only BNPL installment IDs. The server loads authoritative
// customer obligations, validates their payable amounts and resolves FC
// economic references using a trusted service, never customer-supplied rules.
type createRequest struct {
	InstallmentIDs []string `json:"installment_ids" binding:"required,min=1"`
}

func toStatusResponse(row repo.RepaymentBatchRow) statusResponse {
	payment := paymentview.Collection(row.ID, row.TotalAmountMinor, row.Currency, row.Status, row.SnapshotExpiresAt)
	return statusResponse{Payment: *checkoutprojection.Payment(&payment)}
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

	if err := paymentlimitsv1.ValidateItemCount(len(req.InstallmentIDs)); err != nil {
		serdser.SerErr(c, err)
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

// toSepRetrySelection binds the transport DTO and maps only explicit buyer
// consent. Financial Core admission remains exclusively a UseCase decision.
func toSepRetrySelection(c *gin.Context) (repaymentbatchuc.SepRetrySelection, bool) {
	var request retryRequest
	if !serdser.Bind(c, &request, binding.JSON) {
		return repaymentbatchuc.SepRetrySelection{}, false
	}

	return repaymentbatchuc.SepRetrySelection{
		SelectionID: request.SelectionID, Mode: request.Mode,
		DisclosureVersion: request.DisclosureVersion, Confirmed: request.Confirmed,
	}, true
}

func repaymentKey(c *gin.Context) (string, bool) {
	key := c.GetHeader(header.IdempotencyKey)
	if key == "" || len(key) > 256 {
		serdser.SerValidationErr(c, header.IdempotencyKey, "validation.idempotency_key_header_required")
		return "", false
	}

	return key, true
}

func toLogicalCheckoutPaymentInput(id uuid.UUID, auth permission.AuthContext) checkoutsessionuc.GetLogicalPaymentInput {
	return checkoutsessionuc.GetLogicalPaymentInput{PaymentID: id, Subject: auth.SubjectID.AsExternalSubjectID(), Tenant: auth.TenantID, Context: auth.ContextID}
}

func toLogicalCheckoutPaymentResponse(view paymentview.View) statusResponse {
	return statusResponse{Payment: *checkoutprojection.Payment(&view)}
}
