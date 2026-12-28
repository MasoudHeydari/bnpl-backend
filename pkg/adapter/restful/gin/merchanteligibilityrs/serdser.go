package merchanteligibilityrs

import (
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchanteligibilityuc"
)

// requestFinancingRequest is the merchant financing eligibility request body.
type requestFinancingRequest struct {
	// PlanCode is the code of a requestable financing plan.
	PlanCode  string                       `json:"plan_code" binding:"required,max=64" example:"pay_in_4_upfront"`
	VersionID model.FinancingPlanVersionID `json:"financing_plan_version_id" binding:"required" swaggertype:"string" format:"uuid"`
	CommandID uuid.UUID                    `json:"command_id" binding:"required" swaggertype:"string" format:"uuid"`
}

// requestChannelRequest is the merchant purchase channel eligibility request body.
type requestChannelRequest struct {
	// Channel is the purchase channel to request.
	Channel model.PurchaseChannel `json:"channel" binding:"required" swaggertype:"string" enums:"pos,online,payment_link" example:"pos"`
}

// decideRequest is the administrator decision body.
type decideRequest struct {
	// CommandID makes the decision idempotent.
	CommandID uuid.UUID `json:"command_id" binding:"required" swaggertype:"string" format:"uuid" example:"5c8a4b61-2f3d-4e0a-b1c7-0a9d8e7f6b5a"`

	// ReasonCodes are optional stable upper-snake-case reason codes recorded on the Decision.
	ReasonCodes []string `json:"reason_codes,omitempty" binding:"max=20" example:"DOCUMENTS_VERIFIED"`
}

type decideFinancingRequest struct {
	VersionID   model.FinancingPlanVersionID `json:"financing_plan_version_id" binding:"required" swaggertype:"string" format:"uuid"`
	CommandID   uuid.UUID                    `json:"command_id" binding:"required" swaggertype:"string" format:"uuid"`
	ReasonCodes []string                     `json:"reason_codes,omitempty" binding:"max=20"`
}

type planResponse struct {
	ID         model.FinancingPlanID `json:"id" swaggertype:"string" format:"uuid" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b"`
	Code       string                `json:"code" example:"pay_in_4_upfront"`
	Name       string                `json:"name" example:"Pay in 4 with first installment at purchase"`
	CreditKind model.CreditKind      `json:"credit_kind" swaggertype:"string" example:"pay_in_installments"`
}

type ruleResponse struct {
	Visible     bool `json:"visible" example:"true"`
	Requestable bool `json:"requestable" example:"true"`
}

type financingEligibilityResponse struct {
	ID                     model.MerchantFinancingEligibilityID `json:"id" swaggertype:"string" format:"uuid"`
	MerchantProfileID      model.MerchantProfileID              `json:"merchant_profile_id" swaggertype:"string" format:"uuid"`
	FinancingPlanID        model.FinancingPlanID                `json:"financing_plan_id" swaggertype:"string" format:"uuid"`
	FinancingPlanVersionID model.FinancingPlanVersionID         `json:"financing_plan_version_id" swaggertype:"string" format:"uuid"`
	Status                 model.EligibilityStatus              `json:"status" swaggertype:"string" enums:"requested,approved,suspended,revoked,rejected" example:"requested"`
	RequestedAt            time.Time                            `json:"requested_at" example:"2026-12-05T10:00:00Z"`
	DecidedAt              *time.Time                           `json:"decided_at,omitempty" example:"2026-12-05T10:05:00Z"`
	UpdatedAt              time.Time                            `json:"updated_at" example:"2026-12-05T10:05:00Z"`
}

type channelEligibilityResponse struct {
	ID                model.MerchantPurchaseChannelEligibilityID `json:"id" swaggertype:"string" format:"uuid"`
	MerchantProfileID model.MerchantProfileID                    `json:"merchant_profile_id" swaggertype:"string" format:"uuid"`
	Channel           model.PurchaseChannel                      `json:"channel" swaggertype:"string" enums:"pos,online,payment_link" example:"pos"`
	Status            model.EligibilityStatus                    `json:"status" swaggertype:"string" enums:"requested,approved,suspended,revoked,rejected" example:"requested"`
	RequestedAt       time.Time                                  `json:"requested_at" example:"2026-12-05T10:00:00Z"`
	DecidedAt         *time.Time                                 `json:"decided_at,omitempty" example:"2026-12-05T10:05:00Z"`
	UpdatedAt         time.Time                                  `json:"updated_at" example:"2026-12-05T10:05:00Z"`
}

type channelCatalogEntryResponse struct {
	Channel                           model.PurchaseChannel       `json:"channel" swaggertype:"string" enums:"pos,online,payment_link"`
	SelectableForInitialParticipation bool                        `json:"selectable_for_initial_participation"`
	Requestable                       bool                        `json:"requestable"`
	Eligibility                       *channelEligibilityResponse `json:"eligibility,omitempty"`
}

type catalogEntryResponse struct {
	SelectableForInitialParticipation bool                          `json:"selectable_for_initial_participation"`
	Plan                              planResponse                  `json:"plan"`
	InstallmentCount                  int                           `json:"installment_count" example:"4"`
	Rule                              ruleResponse                  `json:"rule"`
	Eligibility                       *financingEligibilityResponse `json:"eligibility,omitempty"`
	VersionID                         model.FinancingPlanVersionID  `json:"financing_plan_version_id" swaggertype:"string" format:"uuid"`
	Approved                          bool                          `json:"approved" example:"false"`
	Enabled                           bool                          `json:"enabled" example:"false"`
}

// financingRequestResponse is the result of a financing eligibility request.
type financingRequestResponse struct {
	Eligibility financingEligibilityResponse `json:"eligibility"`
	Replayed    bool                         `json:"replayed" example:"false"`
}

// channelRequestResponse is the result of a channel eligibility request.
type channelRequestResponse struct {
	Eligibility channelEligibilityResponse `json:"eligibility"`
	Replayed    bool                       `json:"replayed" example:"false"`
}

// financingDecisionResponse is the result of an administrator financing decision.
type financingDecisionResponse struct {
	Eligibility financingEligibilityResponse `json:"eligibility"`
	DecisionID  model.DecisionID             `json:"decision_id" swaggertype:"string" format:"uuid"`
	Replayed    bool                         `json:"replayed" example:"false"`
}

// channelDecisionResponse is the result of an administrator channel decision.
type channelDecisionResponse struct {
	Eligibility channelEligibilityResponse `json:"eligibility"`
	DecisionID  model.DecisionID           `json:"decision_id" swaggertype:"string" format:"uuid"`
	Replayed    bool                       `json:"replayed" example:"false"`
}

func toFinancingEligibility(eligibility model.MerchantFinancingEligibility) financingEligibilityResponse {
	return financingEligibilityResponse{
		ID:                     eligibility.ID,
		MerchantProfileID:      eligibility.MerchantProfileID,
		FinancingPlanID:        eligibility.FinancingPlanID,
		FinancingPlanVersionID: eligibility.FinancingPlanVersionID,
		Status:                 eligibility.Status,
		RequestedAt:            eligibility.RequestedAt,
		DecidedAt:              eligibility.DecidedAt,
		UpdatedAt:              eligibility.UpdatedAt,
	}
}

func toChannelEligibility(eligibility model.MerchantPurchaseChannelEligibility) channelEligibilityResponse {
	return channelEligibilityResponse{
		ID:                eligibility.ID,
		MerchantProfileID: eligibility.MerchantProfileID,
		Channel:           eligibility.Channel,
		Status:            eligibility.Status,
		RequestedAt:       eligibility.RequestedAt,
		DecidedAt:         eligibility.DecidedAt,
		UpdatedAt:         eligibility.UpdatedAt,
	}
}

func toCatalogResponse(entries []merchanteligibilityuc.CatalogEntry) []catalogEntryResponse {
	items := make([]catalogEntryResponse, 0, len(entries))

	for _, entry := range entries {
		item := catalogEntryResponse{
			Plan: planResponse{
				ID:         entry.Plan.ID,
				Code:       entry.Plan.Code,
				Name:       entry.Plan.Name,
				CreditKind: entry.Plan.CreditKind,
			},
			InstallmentCount:                  entry.InstallmentCount,
			SelectableForInitialParticipation: entry.SelectableForInitialParticipation,
			VersionID:                         entry.VersionID,
			Approved:                          entry.Approved,
			Enabled:                           entry.Enabled,
			Rule: ruleResponse{
				Visible:     entry.Rule.Visible,
				Requestable: entry.Rule.Requestable,
			},
		}

		if entry.Eligibility != nil {
			eligibility := toFinancingEligibility(*entry.Eligibility)
			item.Eligibility = &eligibility
		}

		items = append(items, item)
	}

	return items
}

func toFinancingResponse(eligibility model.MerchantFinancingEligibility, replayed bool) financingRequestResponse {
	return financingRequestResponse{
		Eligibility: toFinancingEligibility(eligibility),
		Replayed:    replayed,
	}
}

func toChannelOutputResponse(eligibility model.MerchantPurchaseChannelEligibility, replayed bool) channelRequestResponse {
	return channelRequestResponse{
		Eligibility: toChannelEligibility(eligibility),
		Replayed:    replayed,
	}
}

func toChannelCatalogResponses(entries []merchanteligibilityuc.ChannelCatalogEntry) []channelCatalogEntryResponse {
	items := make([]channelCatalogEntryResponse, 0, len(entries))
	for _, entry := range entries {
		item := channelCatalogEntryResponse{
			Channel:                           entry.Channel,
			SelectableForInitialParticipation: entry.SelectableForInitialParticipation,
			Requestable:                       entry.Requestable,
		}
		if entry.Eligibility != nil {
			eligibility := toChannelEligibility(*entry.Eligibility)
			item.Eligibility = &eligibility
		}

		items = append(items, item)
	}

	return items
}

func toFinancingDecisionResponse(output merchanteligibilityuc.DecideFinancingOutput) financingDecisionResponse {
	return financingDecisionResponse{
		Eligibility: toFinancingEligibility(output.Eligibility),
		DecisionID:  output.Decision.ID,
		Replayed:    output.Replayed,
	}
}

func toChannelDecisionResponse(output merchanteligibilityuc.DecideChannelOutput) channelDecisionResponse {
	return channelDecisionResponse{
		Eligibility: toChannelEligibility(output.Eligibility),
		DecisionID:  output.Decision.ID,
		Replayed:    output.Replayed,
	}
}

func errInvalid(field string) error {
	return fmt.Errorf("invalid %s", field)
}

func respondRead(c *gin.Context, data any) {
	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeMerchantEligibilityRetrieved,
		serdser.SuccessMessageMerchantEligibilityRetrieved,
		data,
	)
}

func respondRequest(c *gin.Context, replayed bool, data any) {
	status := http.StatusCreated
	if replayed {
		status = http.StatusOK
	}

	serdser.Ser(
		c,
		status,
		serdser.SuccessCodeMerchantEligibilityRequested,
		serdser.SuccessMessageMerchantEligibilityRequested,
		data,
	)
}

func respondDecision(c *gin.Context, status int, data any) {
	serdser.Ser(
		c,
		status,
		serdser.SuccessCodeMerchantEligibilityDecided,
		serdser.SuccessMessageMerchantEligibilityDecided,
		data,
	)
}

func merchantProfileIDParam(c *gin.Context) (model.MerchantProfileID, bool) {
	id, err := model.ParseMerchantProfileID(c.Param("merchant_profile_id"))
	if err != nil || id.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(errInvalid("merchant_profile_id")))

		return model.MerchantProfileID{}, false
	}

	return id, true
}

func planIDParam(c *gin.Context) (model.FinancingPlanID, bool) {
	id, err := model.ParseFinancingPlanID(c.Param("plan_id"))
	if err != nil || id.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(errInvalid("plan_id")))

		return model.FinancingPlanID{}, false
	}

	return id, true
}

func channelParam(c *gin.Context) (model.PurchaseChannel, bool) {
	channel := model.PurchaseChannel(c.Param("channel"))
	if !channel.IsValid() {
		serdser.SerErr(c, cerr.InvalidArgument(errInvalid("channel")))

		return "", false
	}

	return channel, true
}

// authFromContext returns the trusted gateway authentication context.
func authFromContext(c *gin.Context) (permission.AuthContext, bool) {
	const op = "merchanteligibilityrs.authFromContext"

	auth, ok := permission.FromContext(c.Request.Context())
	if !ok || auth.SubjectID.IsZero() {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("%s: authentication context missing", op)))

		return permission.AuthContext{}, false
	}

	return auth, true
}

func toDecideFinancingInput(c *gin.Context, action merchanteligibilityuc.Action) (merchanteligibilityuc.DecideFinancingInput, bool) {
	auth, ok := authFromContext(c)
	if !ok {
		return merchanteligibilityuc.DecideFinancingInput{}, false
	}

	profileID, ok := merchantProfileIDParam(c)
	if !ok {
		return merchanteligibilityuc.DecideFinancingInput{}, false
	}

	planID, ok := planIDParam(c)
	if !ok {
		return merchanteligibilityuc.DecideFinancingInput{}, false
	}

	var req decideFinancingRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return merchanteligibilityuc.DecideFinancingInput{}, false
	}

	return merchanteligibilityuc.DecideFinancingInput{
		Auth:              auth,
		MerchantProfileID: profileID,
		FinancingPlanID:   planID,
		VersionID:         req.VersionID,
		Action:            action,
		CommandID:         req.CommandID,
		ReasonCodes:       req.ReasonCodes,
	}, true
}

func toDecideChannelInput(c *gin.Context, action merchanteligibilityuc.Action) (merchanteligibilityuc.DecideChannelInput, bool) {
	auth, ok := authFromContext(c)
	if !ok {
		return merchanteligibilityuc.DecideChannelInput{}, false
	}

	profileID, ok := merchantProfileIDParam(c)
	if !ok {
		return merchanteligibilityuc.DecideChannelInput{}, false
	}

	channel, ok := channelParam(c)
	if !ok {
		return merchanteligibilityuc.DecideChannelInput{}, false
	}

	var req decideRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return merchanteligibilityuc.DecideChannelInput{}, false
	}

	return merchanteligibilityuc.DecideChannelInput{
		Auth:              auth,
		MerchantProfileID: profileID,
		Channel:           channel,
		Action:            action,
		CommandID:         req.CommandID,
		ReasonCodes:       req.ReasonCodes,
	}, true
}

func toListCatalogInput(c *gin.Context) (merchanteligibilityuc.ListCatalogInput, bool) {
	auth, ok := authFromContext(c)
	if !ok {
		return merchanteligibilityuc.ListCatalogInput{}, false
	}

	return merchanteligibilityuc.ListCatalogInput{Auth: auth}, true
}

func toListChannelsInput(c *gin.Context) (merchanteligibilityuc.ListChannelsInput, bool) {
	auth, ok := authFromContext(c)
	if !ok {
		return merchanteligibilityuc.ListChannelsInput{}, false
	}

	return merchanteligibilityuc.ListChannelsInput{Auth: auth}, true
}

func toRequestChannelInput(c *gin.Context) (merchanteligibilityuc.RequestChannelInput, bool) {
	auth, ok := authFromContext(c)
	if !ok {
		return merchanteligibilityuc.RequestChannelInput{}, false
	}

	var req requestChannelRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return merchanteligibilityuc.RequestChannelInput{}, false
	}

	commandID, ok := serdser.RequireCommandID(c)
	if !ok {
		return merchanteligibilityuc.RequestChannelInput{}, false
	}

	return merchanteligibilityuc.RequestChannelInput{
		Auth:      auth,
		Channel:   req.Channel,
		CommandID: commandID,
	}, true
}

func toRequestFinancingInput(c *gin.Context) (merchanteligibilityuc.RequestFinancingInput, bool) {
	auth, ok := authFromContext(c)
	if !ok {
		return merchanteligibilityuc.RequestFinancingInput{}, false
	}

	var req requestFinancingRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return merchanteligibilityuc.RequestFinancingInput{}, false
	}

	return merchanteligibilityuc.RequestFinancingInput{
		Auth:      auth,
		PlanCode:  req.PlanCode,
		VersionID: req.VersionID,
		CommandID: req.CommandID,
	}, true
}
