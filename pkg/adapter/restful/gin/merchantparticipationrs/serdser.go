package merchantparticipationrs

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

// submitRequest is the merchant-authenticated submission body. It has no
// merchant id: the merchant identity comes from the gateway subject.
type submitRequest struct {
	// CommandID makes the submission idempotent.
	CommandID uuid.UUID `json:"command_id" binding:"required" swaggertype:"string" format:"uuid" example:"0d5f2d0e-3b0c-4b1e-9a77-6b2f4c1f9a10"`

	// IdempotencyKey is optional; when empty it is derived from command_id.
	IdempotencyKey string `json:"idempotency_key,omitempty" binding:"max=128" example:"merchant-onboarding-2026-12"`

	// RequestedFinancingPlanCodes lists the financing plan codes to offer.
	RequestedFinancingPlanCodes []string `json:"requested_financing_plan_codes" binding:"required,min=1,max=50" example:"pay_in_4_upfront"`

	// RequestedPurchaseChannels lists the sales channels to use.
	RequestedPurchaseChannels []model.PurchaseChannel `json:"requested_purchase_channels" binding:"required,min=1" swaggertype:"array,string" enums:"pos,online,payment_link"`

	// RequestedExternalOutletIDs optionally lists the Merchant Service outlets to enable.
	RequestedExternalOutletIDs []model.ExternalOutletID `json:"requested_external_outlet_ids,omitempty" binding:"max=500" swaggertype:"array,string" format:"uuid"`

	// ApplicantNotes is optional free-form text from the applicant.
	ApplicantNotes string `json:"applicant_notes,omitempty" binding:"max=2000" example:"Opening a second branch in Tehran"`
}

func (r submitRequest) payload() model.MerchantParticipationRequestPayload {
	return newPayload(
		r.RequestedFinancingPlanCodes,
		r.RequestedPurchaseChannels,
		r.RequestedExternalOutletIDs,
		r.ApplicantNotes,
	)
}

// adminSubmitRequest is the administrator proxy submission body.
type adminSubmitRequest struct {
	// ExternalMerchantID is the Merchant Service merchant the administrator submits for.
	ExternalMerchantID model.ExternalMerchantID `json:"external_merchant_id" binding:"required" swaggertype:"string" format:"uuid" example:"8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c"`

	// CommandID makes the submission idempotent.
	CommandID uuid.UUID `json:"command_id" binding:"required" swaggertype:"string" format:"uuid" example:"0d5f2d0e-3b0c-4b1e-9a77-6b2f4c1f9a10"`

	// IdempotencyKey is optional; when empty it is derived from command_id.
	IdempotencyKey string `json:"idempotency_key,omitempty" binding:"max=128" example:"admin-proxy-2026-12"`

	// RequestedFinancingPlanCodes lists the financing plan codes to offer.
	RequestedFinancingPlanCodes []string `json:"requested_financing_plan_codes" binding:"required,min=1,max=50" example:"pay_in_4_upfront"`

	// RequestedPurchaseChannels lists the sales channels to use.
	RequestedPurchaseChannels []model.PurchaseChannel `json:"requested_purchase_channels" binding:"required,min=1" swaggertype:"array,string" enums:"pos,online,payment_link"`

	// RequestedExternalOutletIDs optionally lists the Merchant Service outlets to enable.
	RequestedExternalOutletIDs []model.ExternalOutletID `json:"requested_external_outlet_ids,omitempty" binding:"max=500" swaggertype:"array,string" format:"uuid"`

	// ApplicantNotes is optional free-form text recorded with the request.
	ApplicantNotes string `json:"applicant_notes,omitempty" binding:"max=2000" example:"Submitted after a phone call"`
}

func (r adminSubmitRequest) payload() model.MerchantParticipationRequestPayload {
	return newPayload(
		r.RequestedFinancingPlanCodes,
		r.RequestedPurchaseChannels,
		r.RequestedExternalOutletIDs,
		r.ApplicantNotes,
	)
}

// reviewRequest is the approval or rejection body.
type reviewRequest struct {
	// CommandID makes the review idempotent.
	CommandID uuid.UUID `json:"command_id" binding:"required" swaggertype:"string" format:"uuid" example:"5c8a4b61-2f3d-4e0a-b1c7-0a9d8e7f6b5a"`

	// ReasonCodes are optional stable upper-snake-case reason codes recorded on the Decision.
	ReasonCodes []string `json:"reason_codes,omitempty" binding:"max=20" example:"DOCUMENTS_VERIFIED"`

	// Notes are reviewer notes; required for rejection.
	Notes string `json:"notes,omitempty" binding:"max=2000" example:"Commercial registration verified"`
}

func newPayload(
	planCodes []string,
	channels []model.PurchaseChannel,
	outlets []model.ExternalOutletID,
	notes string,
) model.MerchantParticipationRequestPayload {
	return model.MerchantParticipationRequestPayload{
		RequestedFinancingPlanCodes: planCodes,
		RequestedPurchaseChannels:   channels,
		RequestedExternalOutletIDs:  outlets,
		ApplicantNotes:              notes,
	}
}

type payloadResponse struct {
	RequestedFinancingPlanCodes []string                 `json:"requested_financing_plan_codes" example:"pay_in_4_upfront"`
	RequestedPurchaseChannels   []model.PurchaseChannel  `json:"requested_purchase_channels" swaggertype:"array,string" enums:"pos,online,payment_link"`
	RequestedExternalOutletIDs  []model.ExternalOutletID `json:"requested_external_outlet_ids" swaggertype:"array,string" format:"uuid"`
	ApplicantNotes              string                   `json:"applicant_notes" example:"Opening a second branch in Tehran"`
}

// merchantRequestResponse is the merchant view of a participation request.
type merchantRequestResponse struct {
	ID          model.MerchantParticipationRequestID     `json:"id" swaggertype:"string" format:"uuid" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b"`
	Status      model.MerchantParticipationRequestStatus `json:"status" swaggertype:"string" enums:"submitted,under_review,approved,rejected,withdrawn" example:"submitted"`
	Payload     payloadResponse                          `json:"payload"`
	ReviewNotes string                                   `json:"review_notes,omitempty" example:"Commercial registration verified"`
	ReviewedAt  *time.Time                               `json:"reviewed_at,omitempty" example:"2026-12-05T10:05:00Z"`
	CreatedAt   time.Time                                `json:"created_at" example:"2026-12-05T10:00:00Z"`
	UpdatedAt   time.Time                                `json:"updated_at" example:"2026-12-05T10:05:00Z"`
}

// adminRequestResponse is the administrator view of a participation request.
type adminRequestResponse struct {
	ID                        model.MerchantParticipationRequestID     `json:"id" swaggertype:"string" format:"uuid" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b"`
	ExternalMerchantID        model.ExternalMerchantID                 `json:"external_merchant_id" swaggertype:"string" format:"uuid" example:"8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c"`
	MerchantProfileID         *model.MerchantProfileID                 `json:"merchant_profile_id,omitempty" swaggertype:"string" format:"uuid"`
	Status                    model.MerchantParticipationRequestStatus `json:"status" swaggertype:"string" enums:"submitted,under_review,approved,rejected,withdrawn" example:"submitted"`
	ActorKind                 model.MerchantParticipationActorKind     `json:"actor_kind" swaggertype:"string" enums:"merchant,admin" example:"merchant"`
	SubmittedBy               model.SubjectID                          `json:"submitted_by" swaggertype:"string" format:"uuid"`
	Payload                   payloadResponse                          `json:"payload"`
	MerchantReferenceSnapshot json.RawMessage                          `json:"merchant_reference_snapshot,omitempty" swaggertype:"object"`
	ReviewNotes               string                                   `json:"review_notes,omitempty" example:"Commercial registration verified"`
	LastDecisionID            *model.DecisionID                        `json:"last_decision_id,omitempty" swaggertype:"string" format:"uuid"`
	ReviewedAt                *time.Time                               `json:"reviewed_at,omitempty" example:"2026-12-05T10:05:00Z"`
	ReviewedBy                *model.SubjectID                         `json:"reviewed_by,omitempty" swaggertype:"string" format:"uuid"`
	CreatedAt                 time.Time                                `json:"created_at" example:"2026-12-05T10:00:00Z"`
	UpdatedAt                 time.Time                                `json:"updated_at" example:"2026-12-05T10:05:00Z"`
}

// merchantSubmitResponse is the merchant submission result.
type merchantSubmitResponse struct {
	Request  merchantRequestResponse `json:"request"`
	Replayed bool                    `json:"replayed" example:"false"`
}

// adminSubmitResponse is the administrator proxy submission result.
type adminSubmitResponse struct {
	Request  adminRequestResponse `json:"request"`
	Replayed bool                 `json:"replayed" example:"false"`
}

// reviewResponse is the result of a review command.
type reviewResponse struct {
	MerchantProfileStatus *model.MerchantStatus    `json:"merchant_profile_status,omitempty"`
	Request               adminRequestResponse     `json:"request"`
	DecisionID            *model.DecisionID        `json:"decision_id,omitempty" swaggertype:"string" format:"uuid"`
	MerchantProfileID     *model.MerchantProfileID `json:"merchant_profile_id,omitempty" swaggertype:"string" format:"uuid"`
	Replayed              bool                     `json:"replayed" example:"false"`
}

func toPayloadResponse(payload model.MerchantParticipationRequestPayload) payloadResponse {
	plans := payload.RequestedFinancingPlanCodes
	if plans == nil {
		plans = []string{}
	}

	channels := payload.RequestedPurchaseChannels
	if channels == nil {
		channels = []model.PurchaseChannel{}
	}

	outlets := payload.RequestedExternalOutletIDs
	if outlets == nil {
		outlets = []model.ExternalOutletID{}
	}

	return payloadResponse{
		RequestedFinancingPlanCodes: plans,
		RequestedPurchaseChannels:   channels,
		RequestedExternalOutletIDs:  outlets,
		ApplicantNotes:              payload.ApplicantNotes,
	}
}

func toMerchantResponse(request model.MerchantParticipationRequest) merchantRequestResponse {
	return merchantRequestResponse{
		ID:          request.ID,
		Status:      request.Status,
		Payload:     toPayloadResponse(request.Payload),
		ReviewNotes: request.ReviewNotes,
		ReviewedAt:  request.ReviewedAt,
		CreatedAt:   request.CreatedAt,
		UpdatedAt:   request.UpdatedAt,
	}
}

func toMerchantResponses(requests []model.MerchantParticipationRequest) []merchantRequestResponse {
	items := make([]merchantRequestResponse, 0, len(requests))
	for _, request := range requests {
		items = append(items, toMerchantResponse(request))
	}

	return items
}

func toAdminResponse(request model.MerchantParticipationRequest) adminRequestResponse {
	return adminRequestResponse{
		ID:                        request.ID,
		ExternalMerchantID:        request.ExternalMerchantID,
		MerchantProfileID:         request.MerchantProfileID,
		Status:                    request.Status,
		ActorKind:                 request.ActorKind,
		SubmittedBy:               request.SubmittedBy,
		Payload:                   toPayloadResponse(request.Payload),
		MerchantReferenceSnapshot: request.MerchantReferenceSnapshot,
		ReviewNotes:               request.ReviewNotes,
		LastDecisionID:            request.LastDecisionID,
		ReviewedAt:                request.ReviewedAt,
		ReviewedBy:                request.ReviewedBy,
		CreatedAt:                 request.CreatedAt,
		UpdatedAt:                 request.UpdatedAt,
	}
}

func toAdminResponses(requests []model.MerchantParticipationRequest) []adminRequestResponse {
	items := make([]adminRequestResponse, 0, len(requests))
	for _, request := range requests {
		items = append(items, toAdminResponse(request))
	}

	return items
}

func toMerchantSubmitResponse(output merchantparticipationuc.SubmitOutput) merchantSubmitResponse {
	return merchantSubmitResponse{
		Request:  toMerchantResponse(output.Request),
		Replayed: output.Replayed,
	}
}

func toAdminSubmitResponse(output merchantparticipationuc.SubmitOutput) adminSubmitResponse {
	return adminSubmitResponse{
		Request:  toAdminResponse(output.Request),
		Replayed: output.Replayed,
	}
}

func toReviewResponse(output merchantparticipationuc.ReviewOutput) reviewResponse {
	response := reviewResponse{
		Request:  toAdminResponse(output.Request),
		Replayed: output.Replayed,
	}

	if output.Decision != nil {
		decisionID := output.Decision.ID
		response.DecisionID = &decisionID
	}

	if output.MerchantProfile != nil {
		profileID := output.MerchantProfile.ID
		response.MerchantProfileID = &profileID
		profileStatus := output.MerchantProfile.Status
		response.MerchantProfileStatus = &profileStatus
	}

	return response
}

func merchantCursor(item merchantRequestResponse) (string, time.Time) {
	return item.ID.String(), item.CreatedAt
}

func adminCursor(item adminRequestResponse) (string, time.Time) {
	return item.ID.String(), item.CreatedAt
}

func errInvalid(field string) error {
	return fmt.Errorf("invalid %s", field)
}

func respondSubmit(c *gin.Context, replayed bool, data any) {
	status := http.StatusCreated
	if replayed {
		status = http.StatusOK
	}

	serdser.Ser(
		c,
		status,
		serdser.SuccessCodeMerchantParticipationSubmitted,
		serdser.SuccessMessageMerchantParticipationSubmitted,
		data,
	)
}

func respondReview(c *gin.Context, data any) {
	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeMerchantParticipationReviewed,
		serdser.SuccessMessageMerchantParticipationReviewed,
		data,
	)
}

func requestIDParam(c *gin.Context) (model.MerchantParticipationRequestID, bool) {
	id, err := model.ParseMerchantParticipationRequestID(c.Param("id"))
	if err != nil || id.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(errInvalid("id")))

		return model.MerchantParticipationRequestID{}, false
	}

	return id, true
}

// authFromContext returns the trusted gateway authentication context.
func authFromContext(c *gin.Context) (permission.AuthContext, bool) {
	const op = "merchantparticipationrs.authFromContext"

	auth, ok := permission.FromContext(c.Request.Context())
	if !ok || auth.SubjectID.IsZero() {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("%s: authentication context missing", op)))

		return permission.AuthContext{}, false
	}

	return auth, true
}
