package merchantparticipationrs

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	corepagination "github.com/parstis/bnpl-backend/pkg/core/pagination"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/pagination"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

type openOnboardingDraftQuery struct {
	StartNew bool `form:"start_new"`
}

type readOnboardingDraftQuery struct {
	DraftID string `form:"draft_id"`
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
	DraftID          model.MerchantOnboardingDraftID `json:"draft_id" binding:"required" swaggertype:"string" format:"uuid"`
	ExpectedRevision int64                           `json:"expected_revision" binding:"required,gt=0"`
}

type onboardingChannelRequest struct {
	DraftID          model.MerchantOnboardingDraftID `json:"draft_id" binding:"required" swaggertype:"string" format:"uuid"`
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
	MerchantID    model.ExternalMerchantID        `json:"merchant_id" binding:"required" swaggertype:"string" format:"uuid"`
	DraftID       model.MerchantOnboardingDraftID `json:"draft_id" binding:"required" swaggertype:"string" format:"uuid"`
	DraftRevision int64                           `json:"draft_revision" binding:"required,gt=0"`
}

type developmentPointResponse struct {
	ID     model.MerchantAcceptancePointID     `json:"id" swaggertype:"string" format:"uuid"`
	Status model.MerchantAcceptancePointStatus `json:"status" swaggertype:"string"`
}

type pointEligibilityRequest struct {
	MerchantID    model.ExternalMerchantID        `json:"merchant_id" binding:"required" swaggertype:"string" format:"uuid"`
	PointID       model.MerchantAcceptancePointID `json:"point_id" binding:"required" swaggertype:"string" format:"uuid"`
	PlanID        model.FinancingPlanID           `json:"plan_id" binding:"required" swaggertype:"string" format:"uuid"`
	PlanVersionID model.FinancingPlanVersionID    `json:"plan_version_id" binding:"required" swaggertype:"string" format:"uuid"`
	Status        model.EligibilityStatus         `json:"status" binding:"required,oneof=approved revoked" enums:"approved,revoked"`
}

type pointEligibilityResponse struct {
	PointID       model.MerchantAcceptancePointID `json:"point_id" swaggertype:"string" format:"uuid"`
	PlanVersionID model.FinancingPlanVersionID    `json:"plan_version_id" swaggertype:"string" format:"uuid"`
	Channel       model.PurchaseChannel           `json:"channel" enums:"payment_link"`
	Status        model.EligibilityStatus         `json:"status" enums:"approved,revoked"`
	Revision      int64                           `json:"revision"`
}

type participationStatusRequest struct {
	OutletID    model.ExternalOutletID `json:"outlet_id,omitempty" swaggertype:"string" format:"uuid"`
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

type statusOutputResponse struct {
	Participation              participationSummaryResponse `json:"participation"`
	MerchantProfile            profileSummaryResponse       `json:"merchant_profile"`
	Agreement                  agreementSummaryResponse     `json:"agreement"`
	FinancingEligibility       []financingSummaryResponse   `json:"financing_eligibility"`
	PurchaseChannelEligibility []channelSummaryResponse     `json:"purchase_channel_eligibility"`
	Readiness                  readinessSummaryResponse     `json:"readiness"`
	Blockers                   []statusBlockerResponse      `json:"blockers"`
	NextActions                []string                     `json:"next_actions"`
} // @name merchantparticipationuc.StatusOutput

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
} // @name merchantparticipationuc.ParticipationSummary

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
} // @name merchantparticipationuc.ProfileSummary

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
} // @name merchantparticipationuc.AgreementSummary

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
} // @name merchantparticipationuc.FinancingSummary

func toFinancingSummaryResponse(in merchantparticipationuc.FinancingSummary) financingSummaryResponse {
	return financingSummaryResponse{
		FinancingPlanID:        in.FinancingPlanID,
		FinancingPlanVersionID: in.FinancingPlanVersionID,
		Status:                 in.Status,
		Current:                in.Current,
	}
}

type channelSummaryResponse struct {
	Channel model.PurchaseChannel   `json:"channel"`
	Status  model.EligibilityStatus `json:"status"`
} // @name merchantparticipationuc.ChannelSummary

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
} // @name merchantparticipationuc.ReadinessSummary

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
} // @name merchantparticipationuc.StatusBlocker

func toStatusBlockerResponse(in merchantparticipationuc.StatusBlocker) statusBlockerResponse {
	return statusBlockerResponse{
		Code: in.Code,
	}
}

type onboardingReviewSummaryResponse struct {
	Revision   int64                        `json:"revision"`
	Stage      string                       `json:"stage"`
	Status     model.OnboardingReviewStatus `json:"status" enums:"retryable,review_required,retry_approved,rejected,resolved"`
	ReasonCode string                       `json:"reason_code"`
} // @name merchantparticipationuc.OnboardingReviewSummary

func toOnboardingReviewSummaryResponse(in merchantparticipationuc.OnboardingReviewSummary) onboardingReviewSummaryResponse {
	return onboardingReviewSummaryResponse{Revision: in.Revision, Stage: in.Stage, Status: in.Status, ReasonCode: in.ReasonCode}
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
	CanIssuePaymentLink        bool                              `json:"can_issue_payment_link"`
	CanIssuePreviewPaymentLink bool                              `json:"can_issue_preview_payment_link"`
	PurchaseAvailable          bool                              `json:"purchase_available"`
	NewCommitmentAllowed       bool                              `json:"new_commitment_allowed"`
} // @name merchantparticipationuc.OnboardingWizardStatus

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
	MasterID         *model.AgreementID            `json:"master_id,omitempty" swaggertype:"string" format:"uuid"`
	PlanVersionID    *model.FinancingPlanVersionID `json:"plan_version_id,omitempty" swaggertype:"string" format:"uuid"`
	ApprovalRevision int64                         `json:"approval_revision,omitempty"`
} // @name merchantparticipationuc.OnboardingWizardDocument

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
	}
}

type onboardingWizardPointResponse struct {
	ID                 model.MerchantAcceptancePointID       `json:"id" swaggertype:"string" format:"uuid"`
	Channel            model.ExternalSalesChannelID          `json:"sales_channel_id" swaggertype:"string"`
	Status             model.MerchantAcceptancePointStatus   `json:"status"`
	LifecycleRevision  int64                                 `json:"lifecycle_revision"`
	Selected           bool                                  `json:"selected"`
	Eligibility        []onboardingWizardEligibilityResponse `json:"eligibility"`
	Annexes            []onboardingWizardDocumentResponse    `json:"annexes"`
	EverActivated      bool                                  `json:"ever_activated"`
	OnboardingComplete bool                                  `json:"onboarding_complete"`
	PaymentLinks       onboardingWizardPaymentLinksResponse  `json:"payment_links"`
} // @name merchantparticipationuc.OnboardingWizardPoint

func toOnboardingWizardPointResponse(in merchantparticipationuc.OnboardingWizardPoint) onboardingWizardPointResponse {
	return onboardingWizardPointResponse{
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
	PublicationCommercial string     `json:"publication_commercial" enums:"unknown,ready,blocked"`
	SettlementReadiness   string     `json:"settlement_readiness" enums:"unknown,ready,not_configured,not_ready,destination_changed"`
	SettlementObservedAt  *time.Time `json:"settlement_observed_at,omitempty"`
	OperationalReady      bool       `json:"operational_ready"`
} // @name merchantparticipationuc.OnboardingWizardReadiness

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
	PointID  model.MerchantAcceptancePointID     `json:"point_id"`
	Status   model.MerchantAcceptancePointStatus `json:"status"`
	Revision int64                               `json:"revision"`
} // @name merchantparticipationuc.AutoActivatePointOutput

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
} // @name repo.OnboardingWizardDraft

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
} // @name repo.OnboardingWizardProfile

func toOnboardingWizardProfileResponse(in repo.OnboardingWizardProfile) onboardingWizardProfileResponse {
	return onboardingWizardProfileResponse{
		ID:               in.ID,
		Status:           in.Status,
		CommercialStatus: in.CommercialStatus,
	}
}

type onboardingWizardEligibilityResponse struct {
	PlanID        model.FinancingPlanID        `json:"plan_id" swaggertype:"string" format:"uuid"`
	PlanVersionID model.FinancingPlanVersionID `json:"plan_version_id" swaggertype:"string" format:"uuid"`
	PlanCode      string                       `json:"plan_code"`
	Status        model.EligibilityStatus      `json:"status"`
	Revision      int64                        `json:"revision"`
	Current       bool                         `json:"current"`
} // @name repo.OnboardingWizardEligibility

func toOnboardingWizardEligibilityResponse(in repo.OnboardingWizardEligibility) onboardingWizardEligibilityResponse {
	return onboardingWizardEligibilityResponse{
		PlanID:        in.PlanID,
		PlanVersionID: in.PlanVersionID,
		PlanCode:      in.PlanCode,
		Status:        in.Status,
		Revision:      in.Revision,
		Current:       in.Current,
	}
}

type onboardingWizardPaymentLinksResponse struct {
	PreparedCount        int64 `json:"prepared_count"`
	PublishedCount       int64 `json:"published_count"`
	UsablePublishedCount int64 `json:"usable_published_count"`
} // @name repo.OnboardingWizardPaymentLinks

func toOnboardingWizardPaymentLinksResponse(in repo.OnboardingWizardPaymentLinks) onboardingWizardPaymentLinksResponse {
	return onboardingWizardPaymentLinksResponse{
		PreparedCount:        in.PreparedCount,
		PublishedCount:       in.PublishedCount,
		UsablePublishedCount: in.UsablePublishedCount,
	}
}

func toActivatePointInput(c *gin.Context) (merchantparticipationuc.AutoActivatePointInput, bool) {
	auth, ok := authFromContext(c)
	if !ok {
		return merchantparticipationuc.AutoActivatePointInput{}, false
	}

	point, err := model.ParseMerchantAcceptancePointID(c.Param("point_id"))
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
		Channel: model.PaymentLinkPurchaseChannel, Status: decision.Status, Revision: decision.Revision,
	}
}

func toAdminPage(items []model.MerchantParticipationRequest, limit int) corepagination.KeysetPage[adminRequestResponse] {
	return pagination.NewKeysetPage(toAdminResponses(items), limit, adminCursor)
}

func toMerchantPage(items []model.MerchantParticipationRequest, limit int) corepagination.KeysetPage[merchantRequestResponse] {
	return pagination.NewKeysetPage(toMerchantResponses(items), limit, merchantCursor)
}
