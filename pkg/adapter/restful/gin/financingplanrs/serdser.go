package financingplanrs

import (
	"fmt"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financingplanuc"
)

type createPlanRequest struct {
	// Code is the unique stable machine code.
	Code string `json:"code" binding:"required,max=64" example:"pay_in_4_upfront"`

	// Name is the human-readable plan name.
	Name string `json:"name" binding:"required,max=200" example:"Pay in 4 with first installment at purchase"`

	// CreditKind is the registered credit kind the plan finances.
	CreditKind         model.CreditKind `json:"credit_kind" binding:"required" swaggertype:"string" example:"pay_in_installments"`
	CatalogVisible     *bool            `json:"catalog_visible,omitempty" example:"true"`
	CatalogRequestable bool             `json:"catalog_requestable" example:"false"`
}

type financingScheduleEntryRequest struct {
	// Sequence is the 1-based installment number.
	Sequence int `json:"sequence"`

	// DueKind selects the due rule.
	DueKind model.FinancingDueKind `json:"due_kind"`

	// Months is the month offset; only for MonthsAfterPurchaseFinancingDue.
	Months int `json:"months,omitempty"`
} // @name financingplanrs.FinancingScheduleEntryRequestSchema

type financingScheduleRequest struct {
	// Installments lists one entry per installment in sequence order.
	Installments []financingScheduleEntryRequest `json:"installments"`
} // @name financingplanrs.FinancingScheduleRequestSchema

func (r *financingScheduleRequest) input() *model.FinancingSchedule {
	if r == nil {
		return nil
	}
	var entries []model.FinancingScheduleEntry
	if r.Installments != nil {
		entries = make([]model.FinancingScheduleEntry, len(r.Installments))
		for i, entry := range r.Installments {
			entries[i] = model.FinancingScheduleEntry{Sequence: entry.Sequence, DueKind: entry.DueKind, Months: entry.Months}
		}
	}
	return &model.FinancingSchedule{Installments: entries}
}

type createVersionRequest struct {
	// InstallmentCount is the total installment count, including an installment due at purchase.
	InstallmentCount int `json:"installment_count" binding:"required,min=1,max=12" example:"4"`

	// InitialPaymentRequired reports whether the first installment is due at purchase.
	InitialPaymentRequired bool `json:"initial_payment_required" example:"true"`

	// Schedule is optional; the canonical monthly schedule is derived when omitted.
	Schedule *financingScheduleRequest `json:"schedule,omitempty"`
}

type planResponse struct {
	ID                 model.FinancingPlanID     `json:"id" swaggertype:"string" format:"uuid" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b"`
	Code               string                    `json:"code" example:"pay_in_4_upfront"`
	Name               string                    `json:"name" example:"Pay in 4 with first installment at purchase"`
	CreditKind         model.CreditKind          `json:"credit_kind" swaggertype:"string" example:"pay_in_installments"`
	Status             model.FinancingPlanStatus `json:"status" swaggertype:"string" enums:"draft,active,retired" example:"active"`
	CurrentVersion     int                       `json:"current_version" example:"1"`
	CreatedAt          time.Time                 `json:"created_at" example:"2026-12-05T10:00:00Z"`
	UpdatedAt          time.Time                 `json:"updated_at" example:"2026-12-05T10:00:00Z"`
	CatalogVisible     bool                      `json:"catalog_visible" example:"true"`
	CatalogRequestable bool                      `json:"catalog_requestable" example:"false"`
}

type versionResponse struct {
	ID                     model.FinancingPlanVersionID `json:"id" swaggertype:"string" format:"uuid" example:"8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c"`
	PlanID                 model.FinancingPlanID        `json:"financing_plan_id" swaggertype:"string" format:"uuid" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b"`
	Version                int                          `json:"version" example:"1"`
	InstallmentCount       int                          `json:"installment_count" example:"4"`
	InitialPaymentRequired bool                         `json:"initial_payment_required" example:"true"`
	Schedule               model.FinancingSchedule      `json:"schedule"`
	Published              bool                         `json:"published" example:"true"`
	CreatedBy              model.SubjectID              `json:"created_by" swaggertype:"string" format:"uuid"`
	CreatedAt              time.Time                    `json:"created_at" example:"2026-12-05T10:00:00Z"`
	PublishedAt            *time.Time                   `json:"published_at,omitempty" example:"2026-12-05T10:05:00Z"`
	PublishedBy            *model.SubjectID             `json:"published_by,omitempty" swaggertype:"string" format:"uuid"`
}

type detailResponse struct {
	Plan     planResponse      `json:"plan"`
	Versions []versionResponse `json:"versions"`
}

type listResponse struct {
	Plans         []planResponse `json:"plans"`
	NextAfterCode string         `json:"next_after_code,omitempty" example:"pay_in_4_upfront"`
}

func toPlanResponse(plan model.FinancingPlan) planResponse {
	return planResponse{
		ID:                 plan.ID,
		Code:               plan.Code,
		Name:               plan.Name,
		CreditKind:         plan.CreditKind,
		Status:             plan.Status,
		CurrentVersion:     plan.CurrentVersion,
		CatalogVisible:     plan.CatalogVisible,
		CatalogRequestable: plan.CatalogRequestable,
		CreatedAt:          plan.CreatedAt,
		UpdatedAt:          plan.UpdatedAt,
	}
}

func toVersionResponse(version model.FinancingPlanVersion) versionResponse {
	// The schedule is validated before it is stored; an undecodable stored
	// value would be a data-integrity bug and is surfaced as an empty schedule
	// rather than failing a read.
	schedule, err := version.Schedule()
	if err != nil {
		schedule = model.FinancingSchedule{Installments: []model.FinancingScheduleEntry{}}
	}

	return versionResponse{
		ID:                     version.ID,
		PlanID:                 version.PlanID,
		Version:                version.Version,
		InstallmentCount:       version.InstallmentCount,
		InitialPaymentRequired: version.InitialPaymentRequired,
		Schedule:               schedule,
		Published:              version.IsPublished(),
		CreatedBy:              version.CreatedBy,
		CreatedAt:              version.CreatedAt,
		PublishedAt:            version.PublishedAt,
		PublishedBy:            version.PublishedBy,
	}
}

func toDetailResponse(detail financingplanuc.PlanDetail) detailResponse {
	versions := make([]versionResponse, 0, len(detail.Versions))
	for _, version := range detail.Versions {
		versions = append(versions, toVersionResponse(version))
	}

	return detailResponse{
		Plan:     toPlanResponse(detail.Plan),
		Versions: versions,
	}
}

func toListResponse(output financingplanuc.ListOutput) listResponse {
	plans := make([]planResponse, 0, len(output.Plans))
	for _, plan := range output.Plans {
		plans = append(plans, toPlanResponse(plan))
	}

	return listResponse{
		Plans:         plans,
		NextAfterCode: output.NextAfterCode,
	}
}

func respondRead(c *gin.Context, status int, data any) {
	serdser.Ser(
		c,
		status,
		serdser.SuccessCodeFinancingPlanRetrieved,
		serdser.SuccessMessageFinancingPlanRetrieved,
		data,
	)
}

func respondWrite(c *gin.Context, status int, data any) {
	serdser.Ser(
		c,
		status,
		serdser.SuccessCodeFinancingPlanConfigured,
		serdser.SuccessMessageFinancingPlanConfigured,
		data,
	)
}

func planIDParam(c *gin.Context) (model.FinancingPlanID, bool) {
	id, err := model.ParseFinancingPlanID(c.Param("financing_plan_id"))
	if err != nil || id.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(errInvalid("financing_plan_id")))

		return model.FinancingPlanID{}, false
	}

	return id, true
}

func versionIDParam(c *gin.Context) (model.FinancingPlanVersionID, bool) {
	id, err := model.ParseFinancingPlanVersionID(c.Param("financing_plan_version_id"))
	if err != nil || id.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(errInvalid("financing_plan_version_id")))

		return model.FinancingPlanVersionID{}, false
	}

	return id, true
}

func actorFromContext(c *gin.Context) (model.SubjectID, bool) {
	auth, ok := permission.FromContext(c.Request.Context())
	if !ok || auth.SubjectID.IsZero() {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("authentication context missing")))

		return model.SubjectID{}, false
	}

	return auth.SubjectID, true
}

func toActivateInput(c *gin.Context) (financingplanuc.ActivatePlanInput, bool) {
	commandID, ok := serdser.RequireCommandID(c)
	if !ok {
		return financingplanuc.ActivatePlanInput{}, false
	}

	actor, ok := actorFromContext(c)
	if !ok {
		return financingplanuc.ActivatePlanInput{}, false
	}

	planID, ok := planIDParam(c)
	if !ok {
		return financingplanuc.ActivatePlanInput{}, false
	}

	versionID, ok := versionIDParam(c)
	if !ok {
		return financingplanuc.ActivatePlanInput{}, false
	}

	return financingplanuc.ActivatePlanInput{
		CommandID: commandID,
		PlanID:    planID,
		VersionID: versionID,
		Actor:     actor,
	}, true
}

func toCreateInput(c *gin.Context) (financingplanuc.CreatePlanInput, bool) {
	commandID, ok := serdser.RequireCommandID(c)
	if !ok {
		return financingplanuc.CreatePlanInput{}, false
	}

	actor, ok := actorFromContext(c)
	if !ok {
		return financingplanuc.CreatePlanInput{}, false
	}

	var req createPlanRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return financingplanuc.CreatePlanInput{}, false
	}

	visible := req.CatalogVisible == nil || *req.CatalogVisible
	return financingplanuc.CreatePlanInput{
		CommandID:  commandID,
		Code:       req.Code,
		Name:       req.Name,
		CreditKind: req.CreditKind,
		Actor:      actor,
		Catalog:    model.FinancingPlanCatalogRule{Visible: visible, Requestable: req.CatalogRequestable},
	}, true
}

func toCreateVersionInput(c *gin.Context) (financingplanuc.CreateVersionInput, bool) {
	commandID, ok := serdser.RequireCommandID(c)
	if !ok {
		return financingplanuc.CreateVersionInput{}, false
	}

	planID, ok := planIDParam(c)
	if !ok {
		return financingplanuc.CreateVersionInput{}, false
	}

	actor, ok := actorFromContext(c)
	if !ok {
		return financingplanuc.CreateVersionInput{}, false
	}

	var req createVersionRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return financingplanuc.CreateVersionInput{}, false
	}

	return financingplanuc.CreateVersionInput{
		CommandID:              commandID,
		PlanID:                 planID,
		InstallmentCount:       req.InstallmentCount,
		InitialPaymentRequired: req.InitialPaymentRequired,
		Schedule:               req.Schedule.input(),
		Actor:                  actor,
	}, true
}

func toListInput(c *gin.Context) (financingplanuc.ListInput, bool) {
	limit := 0

	if raw := c.Query("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			serdser.SerErr(c, cerr.InvalidArgument(errInvalid("limit")))

			return financingplanuc.ListInput{}, false
		}

		limit = parsed
	}

	return financingplanuc.ListInput{
		Status:     model.FinancingPlanStatus(c.Query("status")),
		CreditKind: model.CreditKind(c.Query("credit_kind")),
		AfterCode:  c.Query("after_code"),
		Limit:      limit,
	}, true
}

func toPublishInput(c *gin.Context) (financingplanuc.PublishVersionInput, bool) {
	commandID, ok := serdser.RequireCommandID(c)
	if !ok {
		return financingplanuc.PublishVersionInput{}, false
	}

	planID, ok := planIDParam(c)
	if !ok {
		return financingplanuc.PublishVersionInput{}, false
	}

	versionID, ok := versionIDParam(c)
	if !ok {
		return financingplanuc.PublishVersionInput{}, false
	}

	actor, ok := actorFromContext(c)
	if !ok {
		return financingplanuc.PublishVersionInput{}, false
	}

	return financingplanuc.PublishVersionInput{
		CommandID: commandID,
		PlanID:    planID,
		VersionID: versionID,
		Actor:     actor,
	}, true
}

func toRetireInput(c *gin.Context) (financingplanuc.RetirePlanInput, bool) {
	commandID, ok := serdser.RequireCommandID(c)
	if !ok {
		return financingplanuc.RetirePlanInput{}, false
	}

	actor, ok := actorFromContext(c)
	if !ok {
		return financingplanuc.RetirePlanInput{}, false
	}

	planID, ok := planIDParam(c)
	if !ok {
		return financingplanuc.RetirePlanInput{}, false
	}

	return financingplanuc.RetirePlanInput{CommandID: commandID, Actor: actor, PlanID: planID}, true
}
