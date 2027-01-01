package merchantparticipationrs

import (
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"time"

	corepagination "github.com/parstis/bnpl-backend/pkg/core/pagination"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/pagination"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

type openOnboardingDraftQuery struct {
	StartNew bool `form:"start_new"`
}

func openOnboardingDraftStartNew(c *gin.Context) (bool, bool) {
	var query openOnboardingDraftQuery
	if !serdser.Bind(c, &query, binding.Query) {
		return false, false
	}

	return query.StartNew, true
}

type readOnboardingDraftQuery struct {
	DraftID string `form:"application_id"`
}

func onboardingDraftIDQuery(c *gin.Context) (model.MerchantOnboardingDraftID, bool) {
	var query readOnboardingDraftQuery
	if !serdser.Bind(c, &query, binding.Query) {
		return model.MerchantOnboardingDraftID{}, false
	}

	if query.DraftID == "" {
		return model.MerchantOnboardingDraftID{}, true
	}

	id, err := model.ParseMerchantOnboardingDraftID(query.DraftID)
	if err != nil || id.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(model.ErrInvalidOnboardingDraft))
		return model.MerchantOnboardingDraftID{}, false
	}

	return id, true
}

type onboardingDraftRevision struct {
	DraftID          model.MerchantOnboardingDraftID `json:"application_id" binding:"required" swaggertype:"string" format:"uuid"`
	ExpectedRevision int64                           `json:"expected_revision" binding:"required,gt=0"`
}

type onboardingChannelRequest struct {
	DraftID          model.MerchantOnboardingDraftID `json:"application_id" binding:"required" swaggertype:"string" format:"uuid"`
	ExpectedRevision int64                           `json:"expected_revision" binding:"required,gt=0"`
	ChannelID        model.ExternalSalesChannelID    `json:"sales_channel_id" binding:"required" swaggertype:"string"`
}

type onboardingDraftResponse struct {
	ID        model.MerchantOnboardingDraftID `json:"id" swaggertype:"string" format:"uuid"`
	Revision  int64                           `json:"revision"`
	ChannelID model.ExternalSalesChannelID    `json:"sales_channel_id,omitempty" swaggertype:"string"`
	Sealed    bool                            `json:"sealed"`
}

func sendOnboardingDraft(c *gin.Context, draft model.MerchantOnboardingDraft, err error) {
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	result := onboardingDraftResponse{ID: draft.ID, Revision: draft.Revision, Sealed: draft.SealedAt != nil}
	if draft.Selection != nil {
		result.ChannelID = draft.Selection.ID
	}

	serdser.Ser(c, http.StatusOK, serdser.SuccessCodeMerchantOnboardingDraft, serdser.SuccessMessageMerchantOnboardingDraft, result)
}

type bindDevelopmentPointRequest struct {
	MerchantID    model.ExternalMerchantID        `json:"external_merchant_id" binding:"required" swaggertype:"string" format:"uuid"`
	DraftID       model.MerchantOnboardingDraftID `json:"application_id" binding:"required" swaggertype:"string" format:"uuid"`
	DraftRevision int64                           `json:"expected_draft_revision" binding:"required,gt=0"`
}

type developmentPointResponse struct {
	ID     model.MerchantAcceptancePointID     `json:"id" swaggertype:"string" format:"uuid"`
	Status model.MerchantAcceptancePointStatus `json:"status" swaggertype:"string"`
}

type pointEligibilityRequest struct {
	MerchantID    model.ExternalMerchantID        `json:"external_merchant_id" binding:"required" swaggertype:"string" format:"uuid"`
	PointID       model.MerchantAcceptancePointID `json:"acceptance_point_id" binding:"required" swaggertype:"string" format:"uuid"`
	PlanID        model.FinancingPlanID           `json:"financing_plan_id" binding:"required" swaggertype:"string" format:"uuid"`
	PlanVersionID model.FinancingPlanVersionID    `json:"financing_plan_version_id" binding:"required" swaggertype:"string" format:"uuid"`
	Status        model.EligibilityStatus         `json:"status" binding:"required,oneof=approved revoked" enums:"approved,revoked"`
}

type pointEligibilityResponse struct {
	PointID       model.MerchantAcceptancePointID `json:"acceptance_point_id" swaggertype:"string" format:"uuid"`
	PlanVersionID model.FinancingPlanVersionID    `json:"financing_plan_version_id" swaggertype:"string" format:"uuid"`
	Channel       model.PurchaseChannel           `json:"purchase_channel" enums:"payment_link"`
	Status        model.EligibilityStatus         `json:"status" enums:"approved,revoked"`
	Source        model.PointEligibilitySource    `json:"source"`
	Revision      int64                           `json:"revision"`
}

type participationStatusRequest struct {
	OutletID    model.ExternalOutletID `json:"external_outlet_id,omitempty" swaggertype:"string" format:"uuid"`
	ReasonCodes []string               `json:"reason_codes,omitempty" binding:"max=20"`
}

type pointActivationRequest struct {
	ExpectedRevision *int64 `json:"expected_revision" binding:"required,gte=0"`
}

// reviewInput binds the review body and builds the use-case input.
func reviewInput(c *gin.Context) (merchantparticipationuc.ReviewInput, bool) {
	auth, ok := authFromContext(c)
	if !ok {
		return merchantparticipationuc.ReviewInput{}, false
	}

	requestID, ok := requestIDParam(c)
	if !ok {
		return merchantparticipationuc.ReviewInput{}, false
	}

	var req reviewRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return merchantparticipationuc.ReviewInput{}, false
	}

	return merchantparticipationuc.ReviewInput{
		Auth:        auth,
		RequestID:   requestID,
		CommandID:   req.CommandID,
		ReasonCodes: req.ReasonCodes,
		Notes:       req.Notes,
	}, true
}

// adminFilterFromQuery reads the optional admin queue filters.
func adminFilterFromQuery(c *gin.Context) (repo.MerchantParticipationRequestListFilter, bool) {
	filter := repo.MerchantParticipationRequestListFilter{
		Status: model.MerchantParticipationRequestStatus(c.Query("status")),
	}

	raw := c.Query("external_merchant_id")
	if raw == "" {
		return filter, true
	}

	merchantID, err := model.ParseExternalMerchantID(raw)
	if err != nil || merchantID.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(errInvalid("external_merchant_id")))

		return repo.MerchantParticipationRequestListFilter{}, false
	}

	filter.ExternalMerchantID = &merchantID

	return filter, true
}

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
	id, err := model.ParseMerchantParticipationRequestID(c.Param("request_id"))
	if err != nil || id.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(errInvalid("request_id")))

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

type statusOutputResponse struct {
	Participation              participationSummaryResponse `json:"participation"`
	MerchantProfile            profileSummaryResponse       `json:"merchant_profile"`
	Agreement                  agreementSummaryResponse     `json:"agreement"`
	FinancingEligibility       []financingSummaryResponse   `json:"financing_plan_eligibilities"`
	PurchaseChannelEligibility []channelSummaryResponse     `json:"purchase_channel_eligibilities"`
	Readiness                  readinessSummaryResponse     `json:"readiness"`
	Blockers                   []statusBlockerResponse      `json:"blockers"`
	NextActions                []string                     `json:"next_actions"`
} // @name merchantparticipationrs.StatusOutputResponseSchema

func toStatusOutputResponse(in merchantparticipationuc.StatusOutput) statusOutputResponse {
	return statusOutputResponse{
		Participation:              toParticipationSummaryResponse(in.Participation),
		MerchantProfile:            toProfileSummaryResponse(in.MerchantProfile),
		Agreement:                  toAgreementSummaryResponse(in.Agreement),
		FinancingEligibility:       serdser.MapSlice(in.FinancingEligibility, toFinancingSummaryResponse),
		PurchaseChannelEligibility: serdser.MapSlice(in.PurchaseChannelEligibility, toChannelSummaryResponse),
		Readiness:                  toReadinessSummaryResponse(in.Readiness),
		Blockers:                   serdser.MapSlice(in.Blockers, toStatusBlockerResponse),
		NextActions:                in.NextActions,
	}
}

type participationSummaryResponse struct {
	Exists    bool                                     `json:"exists"`
	RequestID *model.MerchantParticipationRequestID    `json:"request_id,omitempty" format:"uuid" swaggertype:"string"`
	Status    model.MerchantParticipationRequestStatus `json:"status,omitempty"`
} // @name merchantparticipationrs.ParticipationSummaryResponseSchema

func toParticipationSummaryResponse(in merchantparticipationuc.ParticipationSummary) participationSummaryResponse {
	return participationSummaryResponse{
		Exists:    in.Exists,
		RequestID: in.RequestID,
		Status:    in.Status,
	}
}

type profileSummaryResponse struct {
	Exists bool                 `json:"exists"`
	Status model.MerchantStatus `json:"status,omitempty"`
} // @name merchantparticipationrs.ProfileSummaryResponseSchema

func toProfileSummaryResponse(in merchantparticipationuc.ProfileSummary) profileSummaryResponse {
	return profileSummaryResponse{
		Exists: in.Exists,
		Status: in.Status,
	}
}

type agreementSummaryResponse struct {
	Status             model.AgreementStatus `json:"status,omitempty"`
	Effective          bool                  `json:"effective"`
	AcceptanceRequired bool                  `json:"acceptance_required"`
	PendingAgreementID *model.AgreementID    `json:"pending_agreement_id,omitempty" format:"uuid" swaggertype:"string"`
} // @name merchantparticipationrs.AgreementSummaryResponseSchema

func toAgreementSummaryResponse(in merchantparticipationuc.AgreementSummary) agreementSummaryResponse {
	return agreementSummaryResponse{
		Status:             in.Status,
		Effective:          in.Effective,
		AcceptanceRequired: in.AcceptanceRequired,
		PendingAgreementID: in.PendingAgreementID,
	}
}

type financingSummaryResponse struct {
	FinancingPlanID        model.FinancingPlanID        `json:"financing_plan_id" format:"uuid" swaggertype:"string"`
	FinancingPlanVersionID model.FinancingPlanVersionID `json:"financing_plan_version_id" format:"uuid" swaggertype:"string"`
	Status                 model.EligibilityStatus      `json:"status"`
	Current                bool                         `json:"current"`
} // @name merchantparticipationrs.FinancingSummaryResponseSchema

func toFinancingSummaryResponse(in merchantparticipationuc.FinancingSummary) financingSummaryResponse {
	return financingSummaryResponse{
		FinancingPlanID:        in.FinancingPlanID,
		FinancingPlanVersionID: in.FinancingPlanVersionID,
		Status:                 in.Status,
		Current:                in.Current,
	}
}

type channelSummaryResponse struct {
	Channel model.PurchaseChannel   `json:"purchase_channel"`
	Status  model.EligibilityStatus `json:"status"`
} // @name merchantparticipationrs.ChannelSummaryResponseSchema

func toChannelSummaryResponse(in merchantparticipationuc.ChannelSummary) channelSummaryResponse {
	return channelSummaryResponse{
		Channel: in.Channel,
		Status:  in.Status,
	}
}

type readinessSummaryResponse struct {
	LocalReady            bool   `json:"local_ready"`
	CommercialTermsReady  bool   `json:"commercial_terms_ready"`
	HasLocalSellingOutlet bool   `json:"has_local_selling_outlet"`
	SettlementReadiness   string `json:"settlement_readiness" enums:"unknown"`
} // @name merchantparticipationrs.ReadinessSummaryResponseSchema

func toReadinessSummaryResponse(in merchantparticipationuc.ReadinessSummary) readinessSummaryResponse {
	return readinessSummaryResponse{
		LocalReady:            in.LocalReady,
		CommercialTermsReady:  in.CommercialTermsReady,
		HasLocalSellingOutlet: in.HasLocalSellingOutlet,
		SettlementReadiness:   in.SettlementReadiness,
	}
}

type statusBlockerResponse struct {
	Code string `json:"code"`
} // @name merchantparticipationrs.StatusBlockerResponseSchema

func toStatusBlockerResponse(in merchantparticipationuc.StatusBlocker) statusBlockerResponse {
	return statusBlockerResponse{
		Code: in.Code,
	}
}

type onboardingReviewSummaryResponse struct {
	DecisionID *model.DecisionID            `json:"decision_id,omitempty" swaggertype:"string" format:"uuid"`
	Revision   int64                        `json:"revision"`
	Stage      string                       `json:"stage"`
	Status     model.OnboardingReviewStatus `json:"status" enums:"retryable,review_required,retry_approved,rejected,resolved"`
	ReasonCode string                       `json:"reason_code"`
} // @name merchantparticipationrs.OnboardingReviewSummaryResponseSchema

func toOnboardingReviewSummaryResponse(in merchantparticipationuc.OnboardingReviewSummary) onboardingReviewSummaryResponse {
	return onboardingReviewSummaryResponse{DecisionID: in.DecisionID, Revision: in.Revision, Stage: in.Stage, Status: in.Status, ReasonCode: in.ReasonCode}
}

type publicationReadyPlanResponse struct {
	PlanID        model.FinancingPlanID        `json:"financing_plan_id" swaggertype:"string" format:"uuid"`
	PlanVersionID model.FinancingPlanVersionID `json:"financing_plan_version_id" swaggertype:"string" format:"uuid"`
}

func toPublicationReadyPlanResponse(in model.PointActivationPlanSelection) publicationReadyPlanResponse {
	return publicationReadyPlanResponse{PlanID: in.PlanID, PlanVersionID: in.PlanVersionID}
}

type onboardingWizardStatusResponse struct {
	Review                     *onboardingReviewSummaryResponse  `json:"application_review,omitempty"`
	OnboardingComplete         bool                              `json:"onboarding_complete"`
	CurrentStage               string                            `json:"current_stage"`
	CompletedStages            []string                          `json:"completed_stages"`
	Draft                      *onboardingWizardDraftResponse    `json:"draft"`
	Profile                    *onboardingWizardProfileResponse  `json:"merchant_profile"`
	Master                     *onboardingWizardDocumentResponse `json:"master_agreement"`
	Points                     []onboardingWizardPointResponse   `json:"acceptance_points"`
	Readiness                  onboardingWizardReadinessResponse `json:"readiness"`
	Blockers                   []statusBlockerResponse           `json:"blockers"`
	NextActions                []string                          `json:"next_actions"`
	AgreementDocumentsAccess   string                            `json:"agreement_documents_access" enums:"available,restricted"`
	PublicationReadyPlans      []publicationReadyPlanResponse    `json:"publication_ready_plans"`
	CanIssuePaymentLink        bool                              `json:"can_issue_payment_link"`
	CanIssuePreviewPaymentLink bool                              `json:"can_issue_preview_payment_link"`
	PurchaseAvailable          bool                              `json:"purchase_available"`
	NewCommitmentAllowed       bool                              `json:"new_commitment_allowed"`
} // @name merchantparticipationrs.OnboardingStatusResponseSchema

func toOnboardingWizardStatusResponse(in merchantparticipationuc.OnboardingWizardStatus) onboardingWizardStatusResponse {
	return onboardingWizardStatusResponse{
		Review:                     serdser.MapOptional(in.Review, toOnboardingReviewSummaryResponse),
		OnboardingComplete:         in.OnboardingComplete,
		CurrentStage:               in.CurrentStage,
		CompletedStages:            in.CompletedStages,
		Draft:                      serdser.MapOptional(in.Draft, toOnboardingWizardDraftResponse),
		Profile:                    serdser.MapOptional(in.Profile, toOnboardingWizardProfileResponse),
		Master:                     serdser.MapOptional(in.Master, toOnboardingWizardDocumentResponse),
		Points:                     serdser.MapSlice(in.Points, toOnboardingWizardPointResponse),
		Readiness:                  toOnboardingWizardReadinessResponse(in.Readiness),
		Blockers:                   serdser.MapSlice(in.Blockers, toStatusBlockerResponse),
		NextActions:                in.NextActions,
		AgreementDocumentsAccess:   in.AgreementDocumentsAccess,
		PublicationReadyPlans:      serdser.MapSlice(in.PublicationReadyPlans, toPublicationReadyPlanResponse),
		CanIssuePaymentLink:        in.CanIssuePaymentLink,
		CanIssuePreviewPaymentLink: in.CanIssuePreviewPaymentLink,
		PurchaseAvailable:          in.PurchaseAvailable,
		NewCommitmentAllowed:       in.NewCommitmentAllowed,
	}
}

type onboardingWizardDocumentResponse struct {
	ID               model.AgreementID             `json:"id" swaggertype:"string" format:"uuid"`
	Status           model.AgreementStatus         `json:"status"`
	TemplateID       model.AgreementTemplateID     `json:"template_id" swaggertype:"string" format:"uuid"`
	TemplateVersion  int                           `json:"template_version"`
	Digest           string                        `json:"document_sha256,omitempty"`
	Acknowledged     bool                          `json:"acknowledged"`
	Effective        bool                          `json:"effective"`
	MasterID         *model.AgreementID            `json:"master_agreement_id,omitempty" swaggertype:"string" format:"uuid"`
	PlanVersionID    *model.FinancingPlanVersionID `json:"financing_plan_version_id,omitempty" swaggertype:"string" format:"uuid"`
	ApprovalRevision int64                         `json:"approval_revision,omitempty"`
	// TermsCurrent is omitted when current commercial terms were not evaluated.
	TermsCurrent *bool `json:"terms_current,omitempty"`
} // @name merchantparticipationrs.OnboardingDocumentResponseSchema

func toOnboardingWizardDocumentResponse(in merchantparticipationuc.OnboardingWizardDocument) onboardingWizardDocumentResponse {
	return onboardingWizardDocumentResponse{
		ID:               in.ID,
		Status:           in.Status,
		TemplateID:       in.TemplateID,
		TemplateVersion:  in.TemplateVersion,
		Digest:           in.Digest,
		Acknowledged:     in.Acknowledged,
		Effective:        in.Effective,
		MasterID:         in.MasterID,
		PlanVersionID:    in.PlanVersionID,
		ApprovalRevision: in.ApprovalRevision,
		TermsCurrent:     in.TermsCurrent,
	}
}

type onboardingWizardPointResponse struct {
	ID                     model.MerchantAcceptancePointID       `json:"id" swaggertype:"string" format:"uuid"`
	Channel                model.ExternalSalesChannelID          `json:"sales_channel_id" swaggertype:"string"`
	Status                 model.MerchantAcceptancePointStatus   `json:"status"`
	LifecycleRevision      int64                                 `json:"lifecycle_revision"`
	Selected               bool                                  `json:"selected"`
	Eligibility            []onboardingWizardEligibilityResponse `json:"financing_plan_eligibilities"`
	Annexes                []onboardingWizardDocumentResponse    `json:"annexes"`
	ChannelSuspended       bool                                  `json:"administratively_suspended"`
	ChannelActivationStale bool                                  `json:"channel_activation_stale"`
	EverActivated          bool                                  `json:"ever_activated"`
	OnboardingComplete     bool                                  `json:"onboarding_complete"`
	PaymentLinks           onboardingWizardPaymentLinksResponse  `json:"payment_links"`
} // @name merchantparticipationrs.OnboardingPointResponseSchema

func toOnboardingWizardPointResponse(in merchantparticipationuc.OnboardingWizardPoint) onboardingWizardPointResponse {
	return onboardingWizardPointResponse{
		ChannelSuspended: in.ChannelSuspended, ChannelActivationStale: in.ChannelActivationStale,
		ID:                 in.ID,
		Channel:            in.Channel,
		Status:             in.Status,
		LifecycleRevision:  in.LifecycleRevision,
		Selected:           in.Selected,
		Eligibility:        serdser.MapSlice(in.Eligibility, toOnboardingWizardEligibilityResponse),
		Annexes:            serdser.MapSlice(in.Annexes, toOnboardingWizardDocumentResponse),
		EverActivated:      in.EverActivated,
		OnboardingComplete: in.OnboardingComplete,
		PaymentLinks:       toOnboardingWizardPaymentLinksResponse(in.PaymentLinks),
	}
}

type onboardingWizardReadinessResponse struct {
	CommercialTerms       string     `json:"commercial_terms" enums:"unconfirmed,snapshot_available"`
	PublicationCommercial string     `json:"commercial_publication_status" enums:"unknown,ready,blocked"`
	SettlementReadiness   string     `json:"settlement_readiness" enums:"unknown,ready,not_configured,not_ready,destination_changed"`
	SettlementObservedAt  *time.Time `json:"settlement_observed_at,omitempty"`
	OperationalReady      bool       `json:"operational_ready"`
} // @name merchantparticipationrs.OnboardingReadinessResponseSchema

func toOnboardingWizardReadinessResponse(in merchantparticipationuc.OnboardingWizardReadiness) onboardingWizardReadinessResponse {
	return onboardingWizardReadinessResponse{
		CommercialTerms:       in.CommercialTerms,
		PublicationCommercial: in.PublicationCommercial,
		SettlementReadiness:   in.SettlementReadiness,
		SettlementObservedAt:  in.SettlementObservedAt,
		OperationalReady:      in.OperationalReady,
	}
}

type autoActivatePointOutputResponse struct {
	PointID  model.MerchantAcceptancePointID     `json:"acceptance_point_id"`
	Status   model.MerchantAcceptancePointStatus `json:"status"`
	Revision int64                               `json:"revision"`
} // @name merchantparticipationrs.AutoActivatePointOutputResponseSchema

func toAutoActivatePointOutputResponse(in merchantparticipationuc.AutoActivatePointOutput) autoActivatePointOutputResponse {
	return autoActivatePointOutputResponse{
		PointID:  in.PointID,
		Status:   in.Status,
		Revision: in.Revision,
	}
}

type onboardingWizardDraftResponse struct {
	ID       model.MerchantOnboardingDraftID `json:"id" swaggertype:"string" format:"uuid"`
	Revision int64                           `json:"revision"`
	Channel  model.ExternalSalesChannelID    `json:"sales_channel_id,omitempty" swaggertype:"string"`
	Sealed   bool                            `json:"sealed"`
} // @name merchantparticipationrs.OnboardingDraftResponseSchema

func toOnboardingWizardDraftResponse(in repo.OnboardingWizardDraft) onboardingWizardDraftResponse {
	return onboardingWizardDraftResponse{
		ID:       in.ID,
		Revision: in.Revision,
		Channel:  in.Channel,
		Sealed:   in.Sealed,
	}
}

type onboardingWizardProfileResponse struct {
	ID               model.MerchantProfileID        `json:"id" swaggertype:"string" format:"uuid"`
	Status           model.MerchantStatus           `json:"status"`
	CommercialStatus model.MerchantCommercialStatus `json:"commercial_status"`
} // @name merchantparticipationrs.OnboardingProfileResponseSchema

func toOnboardingWizardProfileResponse(in repo.OnboardingWizardProfile) onboardingWizardProfileResponse {
	return onboardingWizardProfileResponse{
		ID:               in.ID,
		Status:           in.Status,
		CommercialStatus: in.CommercialStatus,
	}
}

type onboardingWizardEligibilityResponse struct {
	PlanID          model.FinancingPlanID        `json:"financing_plan_id" swaggertype:"string" format:"uuid"`
	PlanVersionID   model.FinancingPlanVersionID `json:"financing_plan_version_id" swaggertype:"string" format:"uuid"`
	PlanCode        string                       `json:"financing_plan_code"`
	Status          model.EligibilityStatus      `json:"status"`
	Source          model.PointEligibilitySource `json:"source"`
	ControlRevision int64                        `json:"control_revision"`
	MerchantPaused  bool                         `json:"merchant_paused"`
	AdminSuspended  bool                         `json:"admin_suspended"`
	Revision        int64                        `json:"revision"`
	Current         bool                         `json:"current"`
	// TermsAvailable is omitted when commercial terms were not evaluated.
	TermsAvailable *bool `json:"terms_available,omitempty"`
} // @name merchantparticipationrs.OnboardingEligibilityResponseSchema

func toOnboardingWizardEligibilityResponse(in repo.OnboardingWizardEligibility) onboardingWizardEligibilityResponse {
	return onboardingWizardEligibilityResponse{
		PlanID:          in.PlanID,
		PlanVersionID:   in.PlanVersionID,
		PlanCode:        in.PlanCode,
		Status:          in.Status,
		Source:          in.Source,
		ControlRevision: in.ControlRevision, MerchantPaused: in.MerchantPaused, AdminSuspended: in.AdminSuspended,
		Revision:       in.Revision,
		Current:        in.Current,
		TermsAvailable: in.TermsAvailable,
	}
}

type onboardingWizardPaymentLinksResponse struct {
	PreparedCount        int64 `json:"prepared_count"`
	PublishedCount       int64 `json:"published_count"`
	ValidPublishedCount  int64 `json:"valid_published_count"`
	UsablePublishedCount int64 `json:"usable_published_count"`
} // @name merchantparticipationrs.OnboardingPaymentLinksResponseSchema

func toOnboardingWizardPaymentLinksResponse(in repo.OnboardingWizardPaymentLinks) onboardingWizardPaymentLinksResponse {
	return onboardingWizardPaymentLinksResponse{
		PreparedCount:        in.PreparedCount,
		PublishedCount:       in.PublishedCount,
		ValidPublishedCount:  in.ValidPublishedCount,
		UsablePublishedCount: in.UsablePublishedCount,
	}
}

func toActivatePointInput(c *gin.Context) (merchantparticipationuc.AutoActivatePointInput, bool) {
	auth, ok := authFromContext(c)
	if !ok {
		return merchantparticipationuc.AutoActivatePointInput{}, false
	}

	point, err := model.ParseMerchantAcceptancePointID(c.Param("acceptance_point_id"))
	if err != nil {
		serdser.SerErr(c, cerr.InvalidArgument(err))
		return merchantparticipationuc.AutoActivatePointInput{}, false
	}

	var req pointActivationRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return merchantparticipationuc.AutoActivatePointInput{}, false
	}

	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return merchantparticipationuc.AutoActivatePointInput{}, false
	}

	return merchantparticipationuc.AutoActivatePointInput{
		CommandID: command, PointID: point, ExpectedRevision: *req.ExpectedRevision, Auth: auth,
	}, true
}

func toAdminSubmitInput(c *gin.Context) (merchantparticipationuc.AdminProxySubmitInput, bool) {
	auth, ok := authFromContext(c)
	if !ok {
		return merchantparticipationuc.AdminProxySubmitInput{}, false
	}

	var req adminSubmitRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return merchantparticipationuc.AdminProxySubmitInput{}, false
	}

	return merchantparticipationuc.AdminProxySubmitInput{
		Auth:               auth,
		ExternalMerchantID: req.ExternalMerchantID,
		CommandID:          req.CommandID,
		IdempotencyKey:     req.IdempotencyKey,
		Payload:            req.payload(),
	}, true
}

func toBindPointInput(c *gin.Context) (merchantparticipationuc.BindOnboardingPointInput, bool) {
	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return merchantparticipationuc.BindOnboardingPointInput{}, false
	}

	var input bindDevelopmentPointRequest
	if !serdser.Bind(c, &input, binding.JSON) {
		return merchantparticipationuc.BindOnboardingPointInput{}, false
	}

	return merchantparticipationuc.BindOnboardingPointInput{
		CommandID: command, MerchantID: input.MerchantID, DraftID: input.DraftID, DraftRevision: input.DraftRevision,
	}, true
}

func toDecidePointEligibilityInput(c *gin.Context) (merchantparticipationuc.DecidePointEligibilityInput, bool) {
	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return merchantparticipationuc.DecidePointEligibilityInput{}, false
	}

	var in pointEligibilityRequest
	if !serdser.Bind(c, &in, binding.JSON) {
		return merchantparticipationuc.DecidePointEligibilityInput{}, false
	}

	return merchantparticipationuc.DecidePointEligibilityInput{
		CommandID: command, MerchantID: in.MerchantID, PointID: in.PointID,
		PlanID: in.PlanID, PlanVersionID: in.PlanVersionID, Status: in.Status,
	}, true
}

func toGetMineInput(c *gin.Context) (merchantparticipationuc.GetInput, bool) {
	auth, ok := authFromContext(c)
	if !ok {
		return merchantparticipationuc.GetInput{}, false
	}

	requestID, ok := requestIDParam(c)
	if !ok {
		return merchantparticipationuc.GetInput{}, false
	}

	return merchantparticipationuc.GetInput{
		Auth:      auth,
		RequestID: requestID,
	}, true
}

func toListAdminInput(c *gin.Context) (merchantparticipationuc.AdminListInput, int, bool) {
	filter, ok := adminFilterFromQuery(c)
	if !ok {
		return merchantparticipationuc.AdminListInput{}, 0, false
	}

	page, ok := pagination.ParseKeyset(c)
	if !ok {
		return merchantparticipationuc.AdminListInput{}, 0, false
	}

	fetch, limit := pagination.KeysetWindow(page)

	return merchantparticipationuc.AdminListInput{
		Filter: filter,
		Page:   fetch,
	}, limit, true
}

func toListMineInput(c *gin.Context) (merchantparticipationuc.ListMineInput, int, bool) {
	auth, ok := authFromContext(c)
	if !ok {
		return merchantparticipationuc.ListMineInput{}, 0, false
	}

	page, ok := pagination.ParseKeyset(c)
	if !ok {
		return merchantparticipationuc.ListMineInput{}, 0, false
	}

	fetch, limit := pagination.KeysetWindow(page)

	return merchantparticipationuc.ListMineInput{
		Auth: auth,
		Page: fetch,
	}, limit, true
}

func toParticipationStatusInput(c *gin.Context) (merchantparticipationuc.ActivationInput, bool) {
	auth, ok := authFromContext(c)
	if !ok {
		return merchantparticipationuc.ActivationInput{}, false
	}

	id, ok := requestIDParam(c)
	if !ok {
		return merchantparticipationuc.ActivationInput{}, false
	}

	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return merchantparticipationuc.ActivationInput{}, false
	}

	var req participationStatusRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return merchantparticipationuc.ActivationInput{}, false
	}

	return merchantparticipationuc.ActivationInput{
		Auth: auth, CommandID: command, RequestID: id, OutletID: req.OutletID, ReasonCodes: req.ReasonCodes,
	}, true
}

func toSealOnboardingDraftInput(c *gin.Context) (merchantparticipationuc.SealOnboardingDraft, bool) {
	auth, ok := authFromContext(c)
	if !ok {
		return merchantparticipationuc.SealOnboardingDraft{}, false
	}

	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return merchantparticipationuc.SealOnboardingDraft{}, false
	}

	var input onboardingDraftRevision
	if !serdser.Bind(c, &input, binding.JSON) {
		return merchantparticipationuc.SealOnboardingDraft{}, false
	}

	return merchantparticipationuc.SealOnboardingDraft{
		Auth: auth, CommandID: command, DraftID: input.DraftID, ExpectedRevision: input.ExpectedRevision,
	}, true
}

func toSelectOnboardingChannelInput(c *gin.Context) (merchantparticipationuc.SelectOnboardingDraftChannel, bool) {
	auth, ok := authFromContext(c)
	if !ok {
		return merchantparticipationuc.SelectOnboardingDraftChannel{}, false
	}

	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return merchantparticipationuc.SelectOnboardingDraftChannel{}, false
	}

	var input onboardingChannelRequest
	if !serdser.Bind(c, &input, binding.JSON) {
		return merchantparticipationuc.SelectOnboardingDraftChannel{}, false
	}

	return merchantparticipationuc.SelectOnboardingDraftChannel{
		Auth: auth, CommandID: command, DraftID: input.DraftID, ExpectedRevision: input.ExpectedRevision, ChannelID: input.ChannelID,
	}, true
}

func toStartReviewInput(c *gin.Context) (merchantparticipationuc.StartReviewInput, bool) {
	auth, ok := authFromContext(c)
	if !ok {
		return merchantparticipationuc.StartReviewInput{}, false
	}

	requestID, ok := requestIDParam(c)
	if !ok {
		return merchantparticipationuc.StartReviewInput{}, false
	}

	commandID, ok := serdser.RequireCommandID(c)
	if !ok {
		return merchantparticipationuc.StartReviewInput{}, false
	}

	return merchantparticipationuc.StartReviewInput{
		CommandID: commandID,
		Auth:      auth,
		RequestID: requestID,
	}, true
}

func toSubmitInput(c *gin.Context) (merchantparticipationuc.SubmitInput, bool) {
	auth, ok := authFromContext(c)
	if !ok {
		return merchantparticipationuc.SubmitInput{}, false
	}

	var req submitRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return merchantparticipationuc.SubmitInput{}, false
	}

	return merchantparticipationuc.SubmitInput{
		Auth:           auth,
		CommandID:      req.CommandID,
		IdempotencyKey: req.IdempotencyKey,
		Payload:        req.payload(),
	}, true
}

func toDevelopmentPointResponse(point model.MerchantAcceptancePoint) developmentPointResponse {
	return developmentPointResponse{ID: point.ID, Status: point.Status}
}

func toPointEligibilityResponse(decision model.PointEligibilityEvent) pointEligibilityResponse {
	return pointEligibilityResponse{
		PointID: decision.Scope.AcceptancePointID, PlanVersionID: decision.Scope.PlanVersionID,
		Channel: model.PaymentLinkPurchaseChannel, Status: decision.Status, Source: decision.Source, Revision: decision.Revision,
	}
}

func toAdminPage(items []model.MerchantParticipationRequest, limit int) corepagination.KeysetPage[adminRequestResponse] {
	return pagination.NewKeysetPage(toAdminResponses(items), limit, adminCursor)
}

func toMerchantPage(items []model.MerchantParticipationRequest, limit int) corepagination.KeysetPage[merchantRequestResponse] {
	return pagination.NewKeysetPage(toMerchantResponses(items), limit, merchantCursor)
}

// pointLifecycleRequest contains only the merchant-owned point's requested
// transition. The authenticated workspace supplies its merchant identity.
type pointLifecycleRequest struct {
	ExpectedRevision *int64                              `json:"expected_revision" binding:"required,gte=0"`
	Status           model.MerchantAcceptancePointStatus `json:"status" binding:"required,oneof=suspended pending_readiness terminated" enums:"suspended,pending_readiness,terminated"`
	Reason           string                              `json:"reason" binding:"required,max=500"`
}

// adminPointLifecycleRequest identifies an explicit merchant scope. It is
// accepted only by the independently authorized administrative endpoint.
type adminPointLifecycleRequest struct {
	InternalNote     string                              `json:"internal_note,omitempty" binding:"max=500"`
	MerchantID       model.ExternalMerchantID            `json:"external_merchant_id" binding:"required" swaggertype:"string" format:"uuid"`
	ExpectedRevision *int64                              `json:"expected_revision" binding:"required,gte=0"`
	Status           model.MerchantAcceptancePointStatus `json:"status" binding:"required,oneof=suspended pending_readiness terminated" enums:"suspended,pending_readiness,terminated"`
	Reason           string                              `json:"reason" binding:"required,max=500"`
}

type pointLifecycleResponse struct {
	DecisionID model.DecisionID                    `json:"decision_id" swaggertype:"string" format:"uuid"`
	PointID    model.MerchantAcceptancePointID     `json:"acceptance_point_id" swaggertype:"string" format:"uuid"`
	MerchantID model.ExternalMerchantID            `json:"external_merchant_id" swaggertype:"string" format:"uuid"`
	Revision   int64                               `json:"revision"`
	From       model.MerchantAcceptancePointStatus `json:"previous_status"`
	Status     model.MerchantAcceptancePointStatus `json:"status"`
	Actor      model.SubjectID                     `json:"actor_subject_id" swaggertype:"string" format:"uuid"`
	Tenant     model.TenantID                      `json:"tenant_id" swaggertype:"string" format:"uuid"`
	Context    model.ContextID                     `json:"context_id" swaggertype:"string" format:"uuid"`
	ActorType  string                              `json:"actor_type" enums:"merchant,admin"`
	Reason     string                              `json:"reason"`
	OccurredAt time.Time                           `json:"occurred_at"`
}

func toPointLifecycleResponse(in merchantparticipationuc.PointLifecycleOutput, actorType string) pointLifecycleResponse {
	return pointLifecycleResponse{
		DecisionID: in.DecisionID, PointID: in.PointID, MerchantID: in.MerchantID, Revision: in.Revision,
		From: in.From, Status: in.To, Actor: in.Actor, Tenant: in.Tenant,
		Context: in.Context, ActorType: actorType, Reason: in.Reason, OccurredAt: in.OccurredAt,
	}
}

// Strict decoding prevents a caller from supplying a merchant/actor identity
// to the merchant endpoint or appending a second command document.
type onboardingCommandJSON struct{}

func (onboardingCommandJSON) Name() string { return "json" }

func (onboardingCommandJSON) Bind(request *http.Request, input any) error {
	const op = "merchantparticipationrs.onboardingCommandJSON.Bind"

	mediaType, _, err := mime.ParseMediaType(request.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return fmt.Errorf("%s: application/json is required", op)
	}

	trailing, err := serdser.DecodeStrictJSON(request.Body, input)
	if err != nil {
		return fmt.Errorf("%s: decode one command document: %w", op, err)
	}

	if trailing {
		return fmt.Errorf("%s: multiple command documents are not allowed", op)
	}

	return binding.Validator.ValidateStruct(input)
}

func toPointLifecycleInput(c *gin.Context, admin bool) (merchantparticipationuc.PointLifecycleInput, bool) {
	auth, ok := authFromContext(c)
	if !ok {
		return merchantparticipationuc.PointLifecycleInput{}, false
	}

	point, err := model.ParseMerchantAcceptancePointID(c.Param("acceptance_point_id"))
	if err != nil || point.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(model.ErrInvalidAcceptancePoint))
		return merchantparticipationuc.PointLifecycleInput{}, false
	}

	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return merchantparticipationuc.PointLifecycleInput{}, false
	}

	out := merchantparticipationuc.PointLifecycleInput{CommandID: command, PointID: point, Auth: auth}
	if admin {
		var request adminPointLifecycleRequest
		if !serdser.Bind(c, &request, onboardingCommandJSON{}) {
			return merchantparticipationuc.PointLifecycleInput{}, false
		}

		if request.MerchantID.IsZero() {
			serdser.SerErr(c, cerr.InvalidArgument(model.ErrInvalidAcceptancePoint))
			return merchantparticipationuc.PointLifecycleInput{}, false
		}

		out.AdminMerchant = request.MerchantID
		out.ExpectedRevision = *request.ExpectedRevision
		out.To = request.Status
		out.Reason = request.Reason
		out.InternalNote = request.InternalNote
	} else {
		var request pointLifecycleRequest
		if !serdser.Bind(c, &request, onboardingCommandJSON{}) {
			return merchantparticipationuc.PointLifecycleInput{}, false
		}

		out.ExpectedRevision = *request.ExpectedRevision
		out.To = request.Status
		out.Reason = request.Reason
	}

	return out, true
}

type onboardingAdvanceResponse struct {
	Wizard          onboardingWizardStatusResponse `json:"onboarding_status"`
	PerformedStages []string                       `json:"performed_stages"`
	WaitingFor      string                         `json:"waiting_for"`
	AvailablePlans  []onboardingPlanOptionResponse `json:"available_plans"`
}

func toOnboardingAdvanceResponse(in merchantparticipationuc.OnboardingAdvanceOutput) onboardingAdvanceResponse {
	return onboardingAdvanceResponse{Wizard: toOnboardingWizardStatusResponse(in.Wizard), PerformedStages: in.PerformedStages, WaitingFor: in.WaitingFor, AvailablePlans: serdser.MapSlice(in.AvailablePlans, toOnboardingPlanOptionResponse)}
}

func applicationDraftIDParam(c *gin.Context) (model.MerchantOnboardingDraftID, bool) {
	id, err := model.ParseMerchantOnboardingDraftID(c.Param("application_id"))
	if err != nil || id.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(model.ErrInvalidOnboardingDraft))
		return model.MerchantOnboardingDraftID{}, false
	}

	return id, true
}

type adminOnboardingApplicationFilter struct {
	MerchantID string `form:"external_merchant_id"`
	Stage      string `form:"stage"`
	Status     string `form:"status"`
}

func toAdminOnboardingListInput(c *gin.Context) (merchantparticipationuc.AdminListOnboardingInput, bool) {
	var filter adminOnboardingApplicationFilter
	if !serdser.Bind(c, &filter, binding.Query) {
		return merchantparticipationuc.AdminListOnboardingInput{}, false
	}

	page, ok := pagination.ParseKeyset(c)
	if !ok {
		return merchantparticipationuc.AdminListOnboardingInput{}, false
	}

	out := merchantparticipationuc.AdminListOnboardingInput{Stage: filter.Stage, Status: filter.Status, Page: page}
	if filter.MerchantID != "" {
		owner, err := model.ParseExternalMerchantID(filter.MerchantID)
		if err != nil || owner.IsZero() {
			serdser.SerErr(c, cerr.InvalidArgument(model.ErrInvalidOnboardingDraft))
			return merchantparticipationuc.AdminListOnboardingInput{}, false
		}

		out.MerchantID = &owner
	}

	return out, true
}

type adminOnboardingApplicationReviewResponse struct {
	DecisionID *model.DecisionID               `json:"decision_id,omitempty" swaggertype:"string" format:"uuid"`
	DraftID    model.MerchantOnboardingDraftID `json:"application_id" swaggertype:"string" format:"uuid"`
	MerchantID model.ExternalMerchantID        `json:"external_merchant_id" swaggertype:"string" format:"uuid"`
	Revision   int64                           `json:"revision"`
	Stage      string                          `json:"stage"`
	Status     model.OnboardingReviewStatus    `json:"status" enums:"retryable,review_required,retry_approved,rejected,resolved"`
	ReasonCode string                          `json:"reason_code"`
	Reason     string                          `json:"reason,omitempty"`
	ActorType  model.DecisionActorType         `json:"actor_type"`
	Actor      model.SubjectID                 `json:"actor_subject_id" swaggertype:"string" format:"uuid"`
	Tenant     model.TenantID                  `json:"actor_tenant_id" swaggertype:"string" format:"uuid"`
	Context    model.ContextID                 `json:"actor_context_id" swaggertype:"string" format:"uuid"`
	CommandID  uuid.UUID                       `json:"command_id" swaggertype:"string" format:"uuid"`
	OccurredAt time.Time                       `json:"occurred_at"`
}

func toAdminOnboardingReviewResponse(in model.OnboardingApplicationReview) adminOnboardingApplicationReviewResponse {
	return adminOnboardingApplicationReviewResponse{
		DecisionID: in.DecisionID,
		DraftID:    in.DraftID, MerchantID: in.MerchantID, Revision: in.Revision,
		Stage: in.Stage, Status: in.Status, ReasonCode: in.ReasonCode, Reason: in.Reason,
		ActorType: in.ActorType, Actor: in.Actor, Tenant: in.Tenant, Context: in.Context,
		CommandID: in.CommandID, OccurredAt: in.OccurredAt,
	}
}

// Keep operator-only audit metadata separate from the merchant wizard response.
type adminOnboardingDetailResponse struct {
	Wizard onboardingWizardStatusResponse            `json:"onboarding_status"`
	Review *adminOnboardingApplicationReviewResponse `json:"review,omitempty"`
}

func toAdminOnboardingDetailResponse(in merchantparticipationuc.OnboardingWizardStatus) adminOnboardingDetailResponse {
	return adminOnboardingDetailResponse{Wizard: toOnboardingWizardStatusResponse(in), Review: serdser.MapOptional(in.AdminReview, toAdminOnboardingReviewResponse)}
}

type adminOnboardingListItemResponse struct {
	MerchantID model.ExternalMerchantID        `json:"external_merchant_id" swaggertype:"string" format:"uuid"`
	DraftID    model.MerchantOnboardingDraftID `json:"application_id" swaggertype:"string" format:"uuid"`
	CreatedAt  time.Time                       `json:"created_at"`
	Status     string                          `json:"status"`
	Details    adminOnboardingDetailResponse   `json:"details"`
}

func toAdminOnboardingListItemResponse(in merchantparticipationuc.AdminOnboardingApplication) adminOnboardingListItemResponse {
	return adminOnboardingListItemResponse{
		MerchantID: in.MerchantID, DraftID: in.DraftID, CreatedAt: in.CreatedAt,
		Status: in.Status, Details: toAdminOnboardingDetailResponse(in.Wizard),
	}
}

func toAdminOnboardingPage(in merchantparticipationuc.AdminListOnboardingOutput) corepagination.KeysetPage[adminOnboardingListItemResponse] {
	return corepagination.KeysetPage[adminOnboardingListItemResponse]{
		Data: serdser.MapSlice(in.Applications, toAdminOnboardingListItemResponse), Meta: in.Keyset,
	}
}

func adminOnboardingMerchantParam(c *gin.Context) (model.ExternalMerchantID, bool) {
	owner, err := model.ParseExternalMerchantID(c.Query("external_merchant_id"))
	if err != nil || owner.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(model.ErrInvalidOnboardingDraft))
		return model.ExternalMerchantID{}, false
	}

	return owner, true
}

type adminOnboardingReviewHistoryQuery struct {
	BeforeRevision int64 `form:"before_revision" binding:"gte=0"`
	Limit          int   `form:"limit" binding:"omitempty,min=1,max=100"`
}

type adminOnboardingReviewHistoryResponse struct {
	Events             []adminOnboardingApplicationReviewResponse `json:"events"`
	NextBeforeRevision *int64                                     `json:"next_before_revision,omitempty"`
}

func toAdminOnboardingReviewHistoryResponse(in merchantparticipationuc.AdminOnboardingReviewHistoryOutput) adminOnboardingReviewHistoryResponse {
	return adminOnboardingReviewHistoryResponse{
		Events: serdser.MapSlice(in.Events, toAdminOnboardingReviewResponse), NextBeforeRevision: in.NextBeforeRevision,
	}
}

func toAdminOnboardingReviewHistoryInput(c *gin.Context) (merchantparticipationuc.AdminOnboardingReviewHistoryInput, bool) {
	owner, ok := adminOnboardingMerchantParam(c)
	if !ok {
		return merchantparticipationuc.AdminOnboardingReviewHistoryInput{}, false
	}

	draft, ok := applicationDraftIDParam(c)
	if !ok {
		return merchantparticipationuc.AdminOnboardingReviewHistoryInput{}, false
	}

	var query adminOnboardingReviewHistoryQuery
	if !serdser.Bind(c, &query, binding.Query) {
		return merchantparticipationuc.AdminOnboardingReviewHistoryInput{}, false
	}

	return merchantparticipationuc.AdminOnboardingReviewHistoryInput{MerchantID: owner, DraftID: draft, BeforeRevision: query.BeforeRevision, Limit: query.Limit}, true
}

type adminOnboardingReviewRequest struct {
	MerchantID       model.ExternalMerchantID `json:"external_merchant_id" binding:"required" swaggertype:"string" format:"uuid"`
	ExpectedRevision int64                    `json:"expected_review_revision" binding:"required,gt=0"`
	Action           string                   `json:"action" binding:"required,oneof=approve retry reject" enums:"approve,retry,reject"`
	Reason           string                   `json:"reason" binding:"required,max=500"`
}

func toAdminOnboardingReviewInput(c *gin.Context) (merchantparticipationuc.ReviewOnboardingApplicationInput, bool) {
	draft, ok := applicationDraftIDParam(c)
	if !ok {
		return merchantparticipationuc.ReviewOnboardingApplicationInput{}, false
	}

	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return merchantparticipationuc.ReviewOnboardingApplicationInput{}, false
	}

	var request adminOnboardingReviewRequest
	if !serdser.Bind(c, &request, onboardingCommandJSON{}) {
		return merchantparticipationuc.ReviewOnboardingApplicationInput{}, false
	}

	if request.MerchantID.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(model.ErrInvalidOnboardingReview))
		return merchantparticipationuc.ReviewOnboardingApplicationInput{}, false
	}

	return merchantparticipationuc.ReviewOnboardingApplicationInput{
		CommandID: command, MerchantID: request.MerchantID, DraftID: draft,
		ExpectedRevision: request.ExpectedRevision, Action: request.Action, Reason: request.Reason,
	}, true
}

type selectOnboardingPlansRequest struct {
	PlanVersionIDs []model.FinancingPlanVersionID `json:"financing_plan_version_ids" binding:"required,min=1,max=100,dive,required" swaggertype:"array,string" format:"uuid"`
}

type onboardingPlanOptionResponse struct {
	PlanID                   model.FinancingPlanID              `json:"financing_plan_id" swaggertype:"string" format:"uuid"`
	PlanVersionID            model.FinancingPlanVersionID       `json:"financing_plan_version_id" swaggertype:"string" format:"uuid"`
	Code                     string                             `json:"code"`
	Name                     string                             `json:"name"`
	InstallmentCount         int                                `json:"installment_count"`
	InitialPaymentRequired   bool                               `json:"initial_payment_required"`
	CommissionRateBPS        model.RateBPS                      `json:"commission_rate_bps"`
	SettlementSchedule       []onboardingPlanSettlementResponse `json:"settlement_schedule"`
	CanSelect                bool                               `json:"can_select"`
	CreditKind               model.CreditKind                   `json:"credit_kind"`
	MaxPurchaseAmountMinor   uint64                             `json:"max_purchase_amount_minor"`
	MaxRepaymentTenureMonths uint                               `json:"max_repayment_tenure_months"`
	Currency                 model.Currency                     `json:"currency"`
}

func toOnboardingPlanOptionResponse(in merchantparticipationuc.OnboardingPlanOption) onboardingPlanOptionResponse {
	return onboardingPlanOptionResponse{
		PlanID: in.PlanID, PlanVersionID: in.PlanVersionID, Code: in.Code, Name: in.Name,
		InstallmentCount: in.InstallmentCount, InitialPaymentRequired: in.InitialPaymentRequired, CanSelect: in.CanSelect,
		CommissionRateBPS: in.CommissionRateBPS, SettlementSchedule: serdser.MapSlice(in.SettlementSchedule, toOnboardingPlanSettlementResponse),
		CreditKind: in.CreditKind, MaxPurchaseAmountMinor: in.MaxPurchaseAmountMinor,
		MaxRepaymentTenureMonths: in.MaxRepaymentTenureMonths, Currency: in.Currency,
	}
}

type onboardingPlanSettlementResponse struct {
	MonthOffset int           `json:"month_offset"`
	DayOfMonth  int           `json:"day_of_month"`
	ShareBPS    model.RateBPS `json:"share_bps"`
}

func toOnboardingPlanSettlementResponse(in model.AgreementSettlementTerm) onboardingPlanSettlementResponse {
	return onboardingPlanSettlementResponse{MonthOffset: in.MonthOffset, DayOfMonth: in.DayOfMonth, ShareBPS: in.ShareBPS}
}

type onboardingPlanSelectionResponse struct {
	Selected  []pointEligibilityResponse     `json:"selected"`
	Available []onboardingPlanOptionResponse `json:"available"`
}

func toOnboardingPlanSelectionResponse(in merchantparticipationuc.OnboardingPlanSelectionOutput) onboardingPlanSelectionResponse {
	return onboardingPlanSelectionResponse{
		Selected:  serdser.MapSlice(in.Selected, toPointEligibilityResponse),
		Available: serdser.MapSlice(in.Available, toOnboardingPlanOptionResponse),
	}
}

func toOnboardingPlanSelectionInput(c *gin.Context) (model.MerchantOnboardingDraftID, uuid.UUID, []model.FinancingPlanVersionID, bool) {
	draft, ok := applicationDraftIDParam(c)
	if !ok {
		return model.MerchantOnboardingDraftID{}, uuid.Nil, nil, false
	}

	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return model.MerchantOnboardingDraftID{}, uuid.Nil, nil, false
	}

	var request selectOnboardingPlansRequest
	if !serdser.Bind(c, &request, onboardingCommandJSON{}) {
		return model.MerchantOnboardingDraftID{}, uuid.Nil, nil, false
	}

	return draft, command, request.PlanVersionIDs, true
}

// The two control requests remain distinct so a merchant cannot nominate a different owner.
type pointPlanLifecycleRequest struct {
	ExpectedRevision *int64 `json:"expected_revision" binding:"required,gte=0"`
	Blocked          *bool  `json:"blocked" binding:"required"`
	Reason           string `json:"reason" binding:"required,max=500"`
}

type adminPointPlanLifecycleRequest struct {
	MerchantID       model.ExternalMerchantID `json:"external_merchant_id" binding:"required" swaggertype:"string" format:"uuid"`
	ExpectedRevision *int64                   `json:"expected_revision" binding:"required,gte=0"`
	Blocked          *bool                    `json:"blocked" binding:"required"`
	Reason           string                   `json:"reason" binding:"required,max=500"`
}

type pointPlanLifecycleResponse struct {
	PointID        model.MerchantAcceptancePointID `json:"acceptance_point_id" swaggertype:"string" format:"uuid"`
	PlanID         model.FinancingPlanID           `json:"financing_plan_id" swaggertype:"string" format:"uuid"`
	Revision       int64                           `json:"control_revision"`
	MerchantPaused bool                            `json:"merchant_paused"`
	AdminSuspended bool                            `json:"admin_suspended"`
}

func toPointPlanLifecycleSources(in DevelopmentPointRepositories) merchantparticipationuc.PointEligibilityRepositories {
	return merchantparticipationuc.PointEligibilityRepositories{Profiles: in.Profiles, Points: in.Points, Plans: in.Plans}
}

func toPointPlanLifecycleResponse(in merchantparticipationuc.PointPlanLifecycleOutput) pointPlanLifecycleResponse {
	return pointPlanLifecycleResponse{PointID: in.PointID, PlanID: in.PlanID, Revision: in.State.Revision, MerchantPaused: in.State.MerchantPaused, AdminSuspended: in.State.AdminSuspended}
}

func toPointPlanLifecycleInput(c *gin.Context, admin bool) (merchantparticipationuc.PointPlanLifecycleInput, bool) {
	auth, ok := authFromContext(c)
	if !ok {
		return merchantparticipationuc.PointPlanLifecycleInput{}, false
	}

	point, err := model.ParseMerchantAcceptancePointID(c.Param("acceptance_point_id"))
	if err != nil || point.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(model.ErrInvalidAcceptancePoint))
		return merchantparticipationuc.PointPlanLifecycleInput{}, false
	}

	plan, err := model.ParseFinancingPlanID(c.Param("financing_plan_id"))
	if err != nil || plan.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(model.ErrPointTermsNotCovered))
		return merchantparticipationuc.PointPlanLifecycleInput{}, false
	}

	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return merchantparticipationuc.PointPlanLifecycleInput{}, false
	}

	out := merchantparticipationuc.PointPlanLifecycleInput{CommandID: command, PointID: point, PlanID: plan, Auth: auth}
	if admin {
		var request adminPointPlanLifecycleRequest
		if !serdser.Bind(c, &request, onboardingCommandJSON{}) {
			return merchantparticipationuc.PointPlanLifecycleInput{}, false
		}

		if request.MerchantID.IsZero() {
			serdser.SerErr(c, cerr.InvalidArgument(model.ErrInvalidAcceptancePoint))
			return merchantparticipationuc.PointPlanLifecycleInput{}, false
		}

		out.AdminMerchant = request.MerchantID
		out.ExpectedRevision = *request.ExpectedRevision
		out.Blocked = *request.Blocked
		out.Reason = request.Reason
	} else {
		var request pointPlanLifecycleRequest
		if !serdser.Bind(c, &request, onboardingCommandJSON{}) {
			return merchantparticipationuc.PointPlanLifecycleInput{}, false
		}

		out.ExpectedRevision = *request.ExpectedRevision
		out.Blocked = *request.Blocked
		out.Reason = request.Reason
	}

	return out, true
}

type onboardingSalesChannelsQuery struct {
	PageSize  uint32 `form:"page_size" binding:"omitempty,min=1,max=100"`
	PageToken string `form:"page_token"`
}

type onboardingSalesChannelResponse struct {
	ID             model.ExternalSalesChannelID `json:"sales_channel_id" swaggertype:"string"`
	Kind           model.SalesChannelKind       `json:"kind" enums:"website,social_media"`
	Status         model.SalesChannelStatus     `json:"status" enums:"active,inactive,retired"`
	DisplayName    *string                      `json:"display_name"`
	ChannelVersion int64                        `json:"channel_version"`
	PublicURL      *string                      `json:"public_url,omitempty"`
	PlatformCode   *string                      `json:"platform_code,omitempty"`
	PlatformLabel  *string                      `json:"platform_label,omitempty" i18n:"localized"`
	AccountHandle  *string                      `json:"account_handle,omitempty"`
}

type onboardingSalesChannelsResponse struct {
	Items         []onboardingSalesChannelResponse `json:"items"`
	NextPageToken string                           `json:"next_page_token,omitempty"`
	ObservedAt    time.Time                        `json:"observed_at"`
}

func toListOnboardingSalesChannelsInput(c *gin.Context) (merchantparticipationuc.ListOnboardingSalesChannelsInput, bool) {
	auth, ok := authFromContext(c)
	if !ok {
		return merchantparticipationuc.ListOnboardingSalesChannelsInput{}, false
	}

	var query onboardingSalesChannelsQuery
	if !serdser.Bind(c, &query, binding.Query) {
		return merchantparticipationuc.ListOnboardingSalesChannelsInput{}, false
	}

	return merchantparticipationuc.ListOnboardingSalesChannelsInput{
		Auth: auth, PageSize: query.PageSize, PageToken: query.PageToken,
	}, true
}

func toOnboardingSalesChannelsResponse(page merchant.ListSalesChannelsResult) onboardingSalesChannelsResponse {
	items := make([]onboardingSalesChannelResponse, 0, len(page.Channels))
	for _, channel := range page.Channels {
		item := onboardingSalesChannelResponse{
			ID: channel.ID, Kind: channel.Kind, Status: channel.Status,
			DisplayName: channel.DisplayName, ChannelVersion: channel.Version,
		}
		if channel.Website != nil {
			item.PublicURL = &channel.Website.PublicURL
		}

		if channel.Social != nil {
			item.PlatformCode = &channel.Social.PlatformCode
			item.PlatformLabel = &channel.Social.PlatformLabel
			item.AccountHandle = &channel.Social.AccountHandle
		}

		items = append(items, item)
	}

	return onboardingSalesChannelsResponse{
		Items: items, NextPageToken: page.NextPageToken, ObservedAt: page.ObservedAt,
	}
}

type pointGovernanceQuery struct {
	MerchantID        string `form:"external_merchant_id"`
	SuspensionID      string `form:"suspension_decision_id"`
	BeforeGeneration  int64  `form:"before_generation" binding:"min=0"`
	BeforeRevision    int64  `form:"before_revision" binding:"min=0"`
	BeforeRequestedAt string `form:"before_requested_at"`
	BeforeID          string `form:"before_id"`
	Limit             int    `form:"limit" binding:"min=0"`
}

type requestPointSuspensionReviewBody struct {
	SuspensionID model.DecisionID `json:"suspension_decision_id" binding:"required" swaggertype:"string" format:"uuid"`
	Explanation  string           `json:"explanation" binding:"required,max=500"`
}

type resolvePointSuspensionReviewBody struct {
	MerchantID       model.ExternalMerchantID        `json:"external_merchant_id" binding:"required" swaggertype:"string" format:"uuid"`
	SuspensionID     model.DecisionID                `json:"suspension_decision_id" binding:"required" swaggertype:"string" format:"uuid"`
	ExpectedRevision *int64                          `json:"expected_revision" binding:"required,gte=1"`
	Resolution       model.PointSuspensionResolution `json:"resolution" binding:"required,oneof=approved rejected" enums:"approved,rejected"`
	PublicReason     string                          `json:"public_reason" binding:"required,max=500"`
	InternalNote     string                          `json:"internal_note,omitempty" binding:"max=500"`
}

type pointGovernanceEventResponse struct {
	DecisionID         model.DecisionID                    `json:"decision_id" swaggertype:"string" format:"uuid"`
	Revision           int64                               `json:"revision"`
	PreviousStatus     model.MerchantAcceptancePointStatus `json:"previous_status"`
	Status             model.MerchantAcceptancePointStatus `json:"status"`
	ActorType          model.DecisionActorType             `json:"actor_type"`
	Actor              *model.SubjectID                    `json:"actor_subject_id,omitempty" swaggertype:"string" format:"uuid"`
	Tenant             *model.TenantID                     `json:"actor_tenant_id,omitempty" swaggertype:"string" format:"uuid"`
	Context            *model.ContextID                    `json:"actor_context_id,omitempty" swaggertype:"string" format:"uuid"`
	ReasonCode         string                              `json:"reason_code"`
	PublicReason       string                              `json:"public_reason"`
	InternalNote       *string                             `json:"internal_note,omitempty"`
	OccurredAt         time.Time                           `json:"occurred_at"`
	ActivationEvidence json.RawMessage                     `json:"activation_evidence,omitempty" swaggertype:"object"`
}

type pointChannelSuspensionResponse struct {
	DecisionID        model.DecisionID                `json:"decision_id" swaggertype:"string" format:"uuid"`
	PointID           model.MerchantAcceptancePointID `json:"acceptance_point_id" swaggertype:"string" format:"uuid"`
	ChannelID         model.ExternalSalesChannelID    `json:"sales_channel_id"`
	PointRevision     int64                           `json:"point_revision"`
	Generation        int64                           `json:"generation"`
	PublicReason      string                          `json:"public_reason"`
	InternalNote      *string                         `json:"internal_note,omitempty"`
	Actor             *model.SubjectID                `json:"actor_subject_id,omitempty" swaggertype:"string" format:"uuid"`
	ActorTenant       *model.TenantID                 `json:"actor_tenant_id,omitempty" swaggertype:"string" format:"uuid"`
	ActorContext      *model.ContextID                `json:"actor_context_id,omitempty" swaggertype:"string" format:"uuid"`
	CreatedAt         time.Time                       `json:"created_at"`
	ReleaseDecisionID *model.DecisionID               `json:"release_decision_id,omitempty" swaggertype:"string" format:"uuid"`
	ReleasedAt        *time.Time                      `json:"released_at,omitempty"`
}

type pointSuspensionReviewResponse struct {
	ID                   uuid.UUID         `json:"id"`
	SuspensionDecisionID model.DecisionID  `json:"suspension_decision_id" swaggertype:"string" format:"uuid"`
	Explanation          string            `json:"explanation" i18n:"verbatim"`
	RequestedAt          time.Time         `json:"requested_at"`
	Status               string            `json:"status" enums:"pending,approved,rejected"`
	ResolutionDecisionID *model.DecisionID `json:"resolution_decision_id,omitempty" swaggertype:"string" format:"uuid"`
	PublicReason         *string           `json:"public_reason,omitempty"`
	InternalNote         *string           `json:"internal_note,omitempty"`
	Requester            *model.SubjectID  `json:"requester_subject_id,omitempty" swaggertype:"string" format:"uuid"`
	RequesterTenant      *model.TenantID   `json:"requester_tenant_id,omitempty" swaggertype:"string" format:"uuid"`
	RequesterContext     *model.ContextID  `json:"requester_context_id,omitempty" swaggertype:"string" format:"uuid"`
	Reviewer             *model.SubjectID  `json:"reviewer_subject_id,omitempty" swaggertype:"string" format:"uuid"`
	ReviewerTenant       *model.TenantID   `json:"reviewer_tenant_id,omitempty" swaggertype:"string" format:"uuid"`
	ReviewerContext      *model.ContextID  `json:"reviewer_context_id,omitempty" swaggertype:"string" format:"uuid"`
	ResolvedAt           *time.Time        `json:"resolved_at,omitempty"`
}

type pointGovernanceResponse struct {
	PointID               model.MerchantAcceptancePointID     `json:"acceptance_point_id" swaggertype:"string" format:"uuid"`
	ChannelID             model.ExternalSalesChannelID        `json:"sales_channel_id"`
	Status                model.MerchantAcceptancePointStatus `json:"status"`
	Revision              int64                               `json:"lifecycle_revision"`
	EverActivated         bool                                `json:"ever_activated"`
	ChannelSuspended      bool                                `json:"administratively_suspended"`
	Suspension            *pointChannelSuspensionResponse     `json:"suspension"`
	Suspensions           []pointChannelSuspensionResponse    `json:"suspensions"`
	CanRequestReview      bool                                `json:"can_request_suspension_review"`
	NextBeforeGeneration  *int64                              `json:"next_before_generation,omitempty"`
	History               []pointGovernanceEventResponse      `json:"history"`
	Reviews               []pointSuspensionReviewResponse     `json:"suspension_reviews"`
	NextBeforeRevision    *int64                              `json:"next_before_revision,omitempty"`
	NextBeforeRequestedAt *time.Time                          `json:"next_before_requested_at,omitempty"`
	NextBeforeID          *uuid.UUID                          `json:"next_before_id,omitempty"`
}

func toPointGovernanceReadInput(c *gin.Context, admin bool) (merchantparticipationuc.PointGovernanceReadInput, bool) {
	auth, ok := authFromContext(c)
	if !ok {
		return merchantparticipationuc.PointGovernanceReadInput{}, false
	}
	point, err := model.ParseMerchantAcceptancePointID(c.Param("acceptance_point_id"))
	if err != nil || point.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(model.ErrInvalidAcceptancePoint))
		return merchantparticipationuc.PointGovernanceReadInput{}, false
	}
	var query pointGovernanceQuery
	if !serdser.Bind(c, &query, binding.Query) {
		return merchantparticipationuc.PointGovernanceReadInput{}, false
	}
	out := merchantparticipationuc.PointGovernanceReadInput{Auth: auth, Point: point, BeforeRevision: query.BeforeRevision, BeforeGeneration: query.BeforeGeneration, Limit: query.Limit}
	if admin {
		owner, parseErr := model.ParseExternalMerchantID(query.MerchantID)
		if parseErr != nil || owner.IsZero() {
			serdser.SerErr(c, cerr.InvalidArgument(model.ErrInvalidAcceptancePoint))
			return merchantparticipationuc.PointGovernanceReadInput{}, false
		}
		out.AdminMerchant = owner
	} else if query.MerchantID != "" {
		serdser.SerErr(c, cerr.InvalidArgument(model.ErrInvalidAcceptancePoint))
		return merchantparticipationuc.PointGovernanceReadInput{}, false
	}
	if query.SuspensionID != "" {
		id, parseErr := model.ParseDecisionID(query.SuspensionID)
		if parseErr != nil || id.IsZero() {
			serdser.SerErr(c, cerr.InvalidArgument(model.ErrInvalidAcceptancePointTransition))
			return merchantparticipationuc.PointGovernanceReadInput{}, false
		}
		out.Suspension = id
	}
	if query.BeforeRequestedAt != "" || query.BeforeID != "" {
		at, atErr := time.Parse(time.RFC3339Nano, query.BeforeRequestedAt)
		id, idErr := uuid.Parse(query.BeforeID)
		if atErr != nil || idErr != nil || id == uuid.Nil {
			serdser.SerErr(c, cerr.InvalidArgument(model.ErrInvalidAcceptancePointTransition))
			return merchantparticipationuc.PointGovernanceReadInput{}, false
		}
		out.BeforeRequestedAt = &at
		out.BeforeID = id
	}
	return out, true
}

func toRequestPointSuspensionReviewInput(c *gin.Context) (merchantparticipationuc.RequestPointSuspensionReviewInput, bool) {
	auth, ok := authFromContext(c)
	if !ok {
		return merchantparticipationuc.RequestPointSuspensionReviewInput{}, false
	}
	point, err := model.ParseMerchantAcceptancePointID(c.Param("acceptance_point_id"))
	if err != nil || point.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(model.ErrInvalidAcceptancePoint))
		return merchantparticipationuc.RequestPointSuspensionReviewInput{}, false
	}
	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return merchantparticipationuc.RequestPointSuspensionReviewInput{}, false
	}
	var body requestPointSuspensionReviewBody
	if !serdser.Bind(c, &body, onboardingCommandJSON{}) {
		return merchantparticipationuc.RequestPointSuspensionReviewInput{}, false
	}
	return merchantparticipationuc.RequestPointSuspensionReviewInput{Auth: auth, CommandID: command, PointID: point, SuspensionDecisionID: body.SuspensionID, Explanation: body.Explanation}, true
}

func toResolvePointSuspensionReviewInput(c *gin.Context) (merchantparticipationuc.ResolvePointSuspensionReviewInput, bool) {
	auth, ok := authFromContext(c)
	if !ok {
		return merchantparticipationuc.ResolvePointSuspensionReviewInput{}, false
	}
	point, err := model.ParseMerchantAcceptancePointID(c.Param("acceptance_point_id"))
	if err != nil || point.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(model.ErrInvalidAcceptancePoint))
		return merchantparticipationuc.ResolvePointSuspensionReviewInput{}, false
	}
	review, err := uuid.Parse(c.Param("review_id"))
	if err != nil || review == uuid.Nil {
		serdser.SerErr(c, cerr.InvalidArgument(model.ErrInvalidAcceptancePointTransition))
		return merchantparticipationuc.ResolvePointSuspensionReviewInput{}, false
	}
	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return merchantparticipationuc.ResolvePointSuspensionReviewInput{}, false
	}
	var body resolvePointSuspensionReviewBody
	if !serdser.Bind(c, &body, onboardingCommandJSON{}) {
		return merchantparticipationuc.ResolvePointSuspensionReviewInput{}, false
	}
	return merchantparticipationuc.ResolvePointSuspensionReviewInput{Auth: auth, CommandID: command, MerchantID: body.MerchantID, PointID: point, ReviewID: review,
		SuspensionDecisionID: body.SuspensionID, ExpectedRevision: *body.ExpectedRevision, Resolution: body.Resolution, PublicReason: body.PublicReason, InternalNote: body.InternalNote}, true
}

func toPointSuspensionReviewResponse(review model.PointSuspensionReview, admin bool) pointSuspensionReviewResponse {
	out := pointSuspensionReviewResponse{ID: review.ID, SuspensionDecisionID: review.SuspensionDecision, Explanation: review.Explanation, RequestedAt: review.RequestedAt,
		Status: "pending", ResolutionDecisionID: review.ResolutionDecision, PublicReason: review.PublicReason, ResolvedAt: review.ResolvedAt}
	if review.Resolution != nil {
		out.Status = string(*review.Resolution)
	}
	if admin {
		out.InternalNote = review.InternalNote
		out.Requester = &review.Requester
		out.RequesterTenant, out.RequesterContext = &review.RequesterTenant, &review.RequesterContext
		out.Reviewer = review.Reviewer
		out.ReviewerTenant, out.ReviewerContext = review.ReviewerTenant, review.ReviewerContext
	}
	return out
}

func toPointGovernanceResponse(in merchantparticipationuc.PointGovernanceReadOutput, admin bool) pointGovernanceResponse {
	out := pointGovernanceResponse{PointID: in.Point.ID, ChannelID: in.Point.SalesChannel.ID, Status: in.Point.Status, Revision: in.Point.LifecycleRevision,
		EverActivated: in.Point.EverActivated, ChannelSuspended: in.Point.ChannelSuspended, History: []pointGovernanceEventResponse{}, Reviews: []pointSuspensionReviewResponse{},
		NextBeforeRevision: in.NextBeforeRevision, NextBeforeRequestedAt: in.NextBeforeRequestedAt, NextBeforeID: in.NextBeforeID}
	out.CanRequestReview = in.CanRequestReview
	out.NextBeforeGeneration = in.NextBeforeGeneration
	out.Suspensions = []pointChannelSuspensionResponse{}
	for _, hold := range in.Suspensions {
		out.Suspensions = append(out.Suspensions, toPointSuspensionResponse(hold, admin))
	}
	if in.Suspension != nil {
		item := toPointSuspensionResponse(*in.Suspension, admin)
		out.Suspension = &item
	}
	for _, event := range in.History {
		item := pointGovernanceEventResponse{DecisionID: event.DecisionID, Revision: event.Revision, PreviousStatus: event.PreviousStatus, Status: event.Status,
			ActorType: event.ActorType, ReasonCode: event.ReasonCode, PublicReason: event.PublicReason, OccurredAt: event.OccurredAt}
		if admin {
			item.Actor = &event.Actor
			item.Tenant = &event.Tenant
			item.Context = &event.Context
			item.InternalNote = &event.InternalNote
			item.ActivationEvidence = event.ActivationEvidence
		}
		out.History = append(out.History, item)
	}
	for _, review := range in.Reviews {
		out.Reviews = append(out.Reviews, toPointSuspensionReviewResponse(review, admin))
	}
	return out
}

func toPointSuspensionResponse(hold model.PointChannelSuspension, admin bool) pointChannelSuspensionResponse {
	item := pointChannelSuspensionResponse{DecisionID: hold.DecisionID, PointID: hold.PointID, ChannelID: hold.ChannelID, PointRevision: hold.PointRevision,
		Generation: hold.Generation, PublicReason: hold.PublicReason, CreatedAt: hold.CreatedAt, ReleaseDecisionID: hold.ReleaseDecision, ReleasedAt: hold.ReleasedAt}
	if admin {
		item.InternalNote = &hold.InternalNote
		item.Actor = &hold.Actor
		item.ActorTenant, item.ActorContext = &hold.Tenant, &hold.Context
	}
	return item
}

type adminPointSuspensionReviewFilter struct {
	MerchantID string                       `form:"external_merchant_id"`
	PointID    string                       `form:"acceptance_point_id"`
	ChannelID  model.ExternalSalesChannelID `form:"sales_channel_id"`
	ReviewID   string                       `form:"review_id"`
	Status     string                       `form:"status" binding:"omitempty,oneof=pending approved rejected"`
}

func toAdminPointSuspensionReviewFilter(c *gin.Context) (repo.PointSuspensionReviewFilter, bool) {
	var query adminPointSuspensionReviewFilter
	if !serdser.Bind(c, &query, binding.Query) {
		return repo.PointSuspensionReviewFilter{}, false
	}
	out := repo.PointSuspensionReviewFilter{ChannelID: query.ChannelID, Status: query.Status}
	if query.MerchantID != "" {
		id, err := model.ParseExternalMerchantID(query.MerchantID)
		if err != nil || id.IsZero() {
			serdser.SerErr(c, cerr.InvalidArgument(model.ErrInvalidAcceptancePoint))
			return out, false
		}
		out.MerchantID = &id
	}
	if query.PointID != "" {
		id, err := model.ParseMerchantAcceptancePointID(query.PointID)
		if err != nil || id.IsZero() {
			serdser.SerErr(c, cerr.InvalidArgument(model.ErrInvalidAcceptancePoint))
			return out, false
		}
		out.PointID = &id
	}
	if query.ReviewID != "" {
		id, err := uuid.Parse(query.ReviewID)
		if err != nil || id == uuid.Nil {
			serdser.SerErr(c, cerr.InvalidArgument(model.ErrInvalidAcceptancePointTransition))
			return out, false
		}
		out.ReviewID = &id
	}
	return out, true
}

type adminPointSuspensionReviewItemResponse struct {
	MerchantID model.ExternalMerchantID        `json:"external_merchant_id" swaggertype:"string" format:"uuid"`
	PointID    model.MerchantAcceptancePointID `json:"acceptance_point_id" swaggertype:"string" format:"uuid"`
	ChannelID  model.ExternalSalesChannelID    `json:"sales_channel_id"`
	Review     pointSuspensionReviewResponse   `json:"review"`
}

func toAdminPointSuspensionReviewPage(in corepagination.KeysetPage[repo.PointSuspensionReviewRow]) corepagination.KeysetPage[adminPointSuspensionReviewItemResponse] {
	return corepagination.KeysetPage[adminPointSuspensionReviewItemResponse]{Meta: in.Meta,
		Data: serdser.MapSlice(in.Data, func(row repo.PointSuspensionReviewRow) adminPointSuspensionReviewItemResponse {
			return adminPointSuspensionReviewItemResponse{MerchantID: row.MerchantID, PointID: row.PointID, ChannelID: row.ChannelID, Review: toPointSuspensionReviewResponse(row.PointSuspensionReview, true)}
		})}
}
