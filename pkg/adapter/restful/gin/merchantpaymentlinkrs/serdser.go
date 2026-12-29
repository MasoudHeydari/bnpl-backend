package merchantpaymentlinkrs

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantpaymentlinkuc"
)

const cacheControlNoStore = "no-store"

const maxGraceSeconds = int64(math.MaxInt64 / int64(time.Second))

type createRequest struct {
	PlanID                     *model.FinancingPlanID           `json:"plan_id,omitempty" swaggertype:"string" format:"uuid"`
	PlanVersionID              *model.FinancingPlanVersionID    `json:"plan_version_id,omitempty" swaggertype:"string" format:"uuid"`
	ExternalOutletID           *model.ExternalOutletID          `json:"external_outlet_id,omitempty" swaggertype:"string" example:"8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c" format:"uuid"`
	PointID                    *model.MerchantAcceptancePointID `json:"point_id,omitempty" swaggertype:"string" format:"uuid"`
	ExpectedActivationRevision *int64                           `json:"expected_activation_revision,omitempty" minimum:"1" example:"1"`
}

type rotateRequest struct {
	GracePeriodSeconds *int64 `json:"grace_period_seconds,omitempty" binding:"omitempty,min=0" example:"3600" minimum:"0"`
}

type linkResponse struct {
	LifecycleUsable    bool                             `json:"lifecycle_usable" example:"true"`
	PreviewOnly        bool                             `json:"preview_only" example:"false"`
	LinkID             model.MerchantPaymentLinkID      `json:"id" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b" format:"uuid"`
	RootLinkID         model.MerchantPaymentLinkID      `json:"root_link_id" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b" format:"uuid"`
	ExternalMerchantID model.ExternalMerchantID         `json:"external_merchant_id" example:"8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c" format:"uuid"`
	ExternalOutletID   *model.ExternalOutletID          `json:"external_outlet_id,omitempty" swaggertype:"string" example:"8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c" format:"uuid"`
	PointID            *model.MerchantAcceptancePointID `json:"point_id,omitempty" swaggertype:"string" format:"uuid"`
	PlanID             *model.FinancingPlanID           `json:"plan_id,omitempty" swaggertype:"string" format:"uuid"`
	PlanVersionID      *model.FinancingPlanVersionID    `json:"plan_version_id,omitempty" swaggertype:"string" format:"uuid"`
	ActivationRevision int64                            `json:"activation_revision,omitempty" minimum:"1" example:"1"`
	PurchaseChannel    model.PurchaseChannel            `json:"purchase_channel" example:"payment_link"`
	Version            int64                            `json:"version" example:"1"`
	Status             model.MerchantPaymentLinkStatus  `json:"status" example:"active"`
	ValidFrom          time.Time                        `json:"valid_from" example:"2026-08-09T12:00:00Z"`
	ValidUntil         *time.Time                       `json:"valid_until,omitempty" example:"2026-08-09T13:00:00Z"`
	CreatedAt          time.Time                        `json:"created_at" example:"2026-08-09T12:00:00Z"`
	UpdatedAt          time.Time                        `json:"updated_at" example:"2026-08-09T12:00:00Z"`
}

type createResponse struct {
	PreviewOnly        bool                             `json:"preview_only" example:"false"`
	PointID            *model.MerchantAcceptancePointID `json:"point_id,omitempty" swaggertype:"string" format:"uuid"`
	PlanID             *model.FinancingPlanID           `json:"plan_id,omitempty" swaggertype:"string" format:"uuid"`
	PlanVersionID      *model.FinancingPlanVersionID    `json:"plan_version_id,omitempty" swaggertype:"string" format:"uuid"`
	ActivationRevision int64                            `json:"activation_revision,omitempty" minimum:"1" example:"1"`
	LinkID             model.MerchantPaymentLinkID      `json:"id" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b" format:"uuid"`
	RootLinkID         model.MerchantPaymentLinkID      `json:"root_link_id" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b" format:"uuid"`
	ExternalMerchantID model.ExternalMerchantID         `json:"external_merchant_id" example:"8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c" format:"uuid"`
	ExternalOutletID   *model.ExternalOutletID          `json:"external_outlet_id,omitempty" swaggertype:"string" example:"8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c" format:"uuid"`
	PurchaseChannel    model.PurchaseChannel            `json:"purchase_channel" example:"payment_link"`
	Version            int64                            `json:"version" example:"1"`
	Status             model.MerchantPaymentLinkStatus  `json:"status" example:"active"`
	PublicToken        string                           `json:"public_token" example:"mpl_example"`
	ValidFrom          time.Time                        `json:"valid_from" example:"2026-08-09T12:00:00Z"`
	ExpiresAt          time.Time                        `json:"token_replayable_until" example:"2026-08-10T12:00:00Z"`
	Replayed           bool                             `json:"replayed" example:"false"`
}

type retiringLinkResponse struct {
	LinkID     model.MerchantPaymentLinkID `json:"id" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b" format:"uuid"`
	Version    int64                       `json:"version" example:"1"`
	ValidUntil time.Time                   `json:"valid_until" example:"2026-08-09T13:00:00Z"`
}

type rotateResponse struct {
	PreviewOnly        bool                             `json:"preview_only" example:"false"`
	PointID            *model.MerchantAcceptancePointID `json:"point_id,omitempty" swaggertype:"string" format:"uuid"`
	PlanID             *model.FinancingPlanID           `json:"plan_id,omitempty" swaggertype:"string" format:"uuid"`
	PlanVersionID      *model.FinancingPlanVersionID    `json:"plan_version_id,omitempty" swaggertype:"string" format:"uuid"`
	ActivationRevision int64                            `json:"activation_revision,omitempty" minimum:"1" example:"1"`
	LinkID             model.MerchantPaymentLinkID      `json:"id" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b" format:"uuid"`
	RootLinkID         model.MerchantPaymentLinkID      `json:"root_link_id" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b" format:"uuid"`
	ExternalMerchantID model.ExternalMerchantID         `json:"external_merchant_id" example:"8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c" format:"uuid"`
	Version            int64                            `json:"version" example:"2"`
	Status             model.MerchantPaymentLinkStatus  `json:"status" example:"active"`
	PublicToken        string                           `json:"public_token" example:"mpl_example"`
	ValidFrom          time.Time                        `json:"valid_from" example:"2026-08-09T12:00:00Z"`
	Retiring           *retiringLinkResponse            `json:"retiring,omitempty"`
	ExpiresAt          time.Time                        `json:"token_replayable_until" example:"2026-08-10T12:00:00Z"`
	Replayed           bool                             `json:"replayed" example:"false"`
}

type revokeResponse struct {
	RootLinkID model.MerchantPaymentLinkID   `json:"root_link_id" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b" format:"uuid"`
	RevokedIDs []model.MerchantPaymentLinkID `json:"revoked_ids"`
	RevokedAt  time.Time                     `json:"revoked_at" example:"2026-08-09T12:00:00Z"`
}

func idempotencyKey(c *gin.Context) (string, bool) {
	key := strings.TrimSpace(c.GetHeader(header.IdempotencyKey))
	if key == "" {
		serdser.SerValidationErr(c, header.IdempotencyKey, "validation.idempotency_key_header_required")

		return "", false
	}

	return key, true
}

func authenticatedWorkspace(c *gin.Context) (permission.MerchantWorkspace, bool) {
	const op = "merchantpaymentlinkrs.authenticatedWorkspace"

	workspace, ok := permission.MerchantWorkspaceFromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("%s: merchant workspace is missing", op)))

		return permission.MerchantWorkspace{}, false
	}

	if !workspace.Scope.IsValid() {
		serdser.SerErr(c, cerr.Forbidden(fmt.Errorf("%s: invalid outlet scope", op)))

		return permission.MerchantWorkspace{}, false
	}

	return workspace, true
}

func pathLinkID(c *gin.Context) (model.MerchantPaymentLinkID, bool) {
	const op = "merchantpaymentlinkrs.pathLinkID"

	raw := strings.TrimSpace(c.Param("id"))
	id, err := model.ParseMerchantPaymentLinkID(raw)
	if err != nil {
		serdser.SerErr(c, cerr.InvalidArgument(fmt.Errorf("%s: invalid link id: %w", op, err)))

		return model.MerchantPaymentLinkID{}, false
	}

	return id, true
}

func gracePeriod(req rotateRequest) (*time.Duration, bool) {
	if req.GracePeriodSeconds == nil {
		return nil, true
	}

	if *req.GracePeriodSeconds < 0 || *req.GracePeriodSeconds > maxGraceSeconds {
		return nil, false
	}

	d := time.Duration(*req.GracePeriodSeconds) * time.Second

	return &d, true
}

func toLinkResponse(view merchantpaymentlinkuc.LinkView) linkResponse {
	resp := linkResponse{
		LinkID:             view.LinkID,
		RootLinkID:         view.RootLinkID,
		ExternalMerchantID: view.ExternalMerchantID,
		PointID:            view.PointID,
		ActivationRevision: view.ActivationRevision,
		PreviewOnly:        view.PreviewOnly,
		PurchaseChannel:    view.PurchaseChannel,
		Version:            view.Version,
		Status:             view.Status,
		LifecycleUsable:    view.LifecycleUsable,
		ValidFrom:          view.ValidFrom,
		ValidUntil:         view.ValidUntil,
		CreatedAt:          view.CreatedAt,
		UpdatedAt:          view.UpdatedAt,
	}
	if view.PointID != nil && view.PointPlan.IsValid() {
		resp.PlanID = &view.PointPlan.PlanID
		resp.PlanVersionID = &view.PointPlan.PlanVersionID
	}
	if !view.ExternalOutletID.IsZero() {
		outletID := view.ExternalOutletID
		resp.ExternalOutletID = &outletID
	}

	return resp
}

type createInputs struct {
	outlet merchantpaymentlinkuc.CreateInput
	point  *merchantpaymentlinkuc.IssuePointLinkInput
}

func toCreateInput(c *gin.Context) (createInputs, bool) {
	const op = "merchantpaymentlinkrs.toCreateInput"

	workspace, ok := authenticatedWorkspace(c)
	if !ok {
		return createInputs{}, false
	}

	key, ok := idempotencyKey(c)
	if !ok {
		return createInputs{}, false
	}

	var req createRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return createInputs{}, false
	}

	if req.PointID == nil {
		if req.ExpectedActivationRevision != nil || req.PlanID != nil || req.PlanVersionID != nil {
			serdser.SerValidationErr(c, "point_id", "validation.required")
			return createInputs{}, false
		}

		if req.ExternalOutletID == nil || req.ExternalOutletID.IsZero() {
			serdser.SerValidationErr(c, "external_outlet_id", "validation.required")
			return createInputs{}, false
		}

		return createInputs{outlet: merchantpaymentlinkuc.CreateInput{
			ExternalMerchantID: workspace.MerchantID,
			OutletScope:        workspace.Scope,
			ExternalOutletID:   *req.ExternalOutletID,
			IdempotencyKey:     key,
		}}, true
	}

	if len(c.Request.Header.Values(header.IdempotencyKey)) != 1 {
		serdser.SerValidationErr(c, header.IdempotencyKey, "validation.request_payload_invalid")
		return createInputs{}, false
	}

	if req.ExternalOutletID != nil || req.PointID.IsZero() {
		serdser.SerValidationErr(c, "point_id", "validation.request_payload_invalid")
		return createInputs{}, false
	}

	if req.ExpectedActivationRevision == nil || *req.ExpectedActivationRevision <= 0 {
		serdser.SerValidationErr(c, "expected_activation_revision", "validation.request_payload_invalid")
		return createInputs{}, false
	}

	if req.PlanID == nil || req.PlanID.IsZero() {
		serdser.SerValidationErr(c, "plan_id", "validation.required")
		return createInputs{}, false
	}

	if req.PlanVersionID == nil || req.PlanVersionID.IsZero() {
		serdser.SerValidationErr(c, "plan_version_id", "validation.required")
		return createInputs{}, false
	}

	auth, ok := permission.FromContext(c.Request.Context())
	if !ok || auth.SubjectID.IsZero() {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("%s: authenticated merchant actor is required", op)))
		return createInputs{}, false
	}

	if !workspace.Scope.IsAllOutlets() || auth.TenantID.IsZero() || auth.ContextID.IsZero() ||
		!auth.HasAnyPermission(permission.MerchantPaymentLinksManageMerchant) {
		serdser.SerErr(c, cerr.Forbidden(fmt.Errorf("%s: authorized merchant-wide workspace is required", op)))
		return createInputs{}, false
	}

	return createInputs{point: &merchantpaymentlinkuc.IssuePointLinkInput{
		Auth: auth, PointID: *req.PointID, ExpectedActivationRevision: *req.ExpectedActivationRevision, IdempotencyKey: key,
		Selection: model.PointActivationPlanSelection{PlanID: *req.PlanID, PlanVersionID: *req.PlanVersionID},
	}}, true
}

func toRotateInput(c *gin.Context) (merchantpaymentlinkuc.RotateInput, bool) {
	workspace, ok := authenticatedWorkspace(c)
	if !ok {
		return merchantpaymentlinkuc.RotateInput{}, false
	}

	linkID, ok := pathLinkID(c)
	if !ok {
		return merchantpaymentlinkuc.RotateInput{}, false
	}

	key, ok := idempotencyKey(c)
	if !ok {
		return merchantpaymentlinkuc.RotateInput{}, false
	}

	var req rotateRequest
	if c.Request.ContentLength != 0 {
		if !serdser.Bind(c, &req, binding.JSON) {
			return merchantpaymentlinkuc.RotateInput{}, false
		}
	}

	grace, ok := gracePeriod(req)
	if !ok {
		serdser.SerValidationErr(c, "grace_period_seconds", "validation.grace_period_seconds_invalid")

		return merchantpaymentlinkuc.RotateInput{}, false
	}

	auth, _ := permission.FromContext(c.Request.Context())

	return merchantpaymentlinkuc.RotateInput{
		Auth:               auth,
		ExternalMerchantID: workspace.MerchantID,
		OutletScope:        workspace.Scope,
		LinkID:             linkID,
		GracePeriod:        grace,
		IdempotencyKey:     key,
	}, true
}

func toGetInput(c *gin.Context) (merchantpaymentlinkuc.GetInput, bool) {
	workspace, ok := authenticatedWorkspace(c)
	if !ok {
		return merchantpaymentlinkuc.GetInput{}, false
	}

	linkID, ok := pathLinkID(c)
	if !ok {
		return merchantpaymentlinkuc.GetInput{}, false
	}

	return merchantpaymentlinkuc.GetInput{
		ExternalMerchantID: workspace.MerchantID,
		OutletScope:        workspace.Scope,
		LinkID:             linkID,
	}, true
}

func toHistoryInput(c *gin.Context) (merchantpaymentlinkuc.HistoryInput, bool) {
	workspace, ok := authenticatedWorkspace(c)
	if !ok {
		return merchantpaymentlinkuc.HistoryInput{}, false
	}

	linkID, ok := pathLinkID(c)
	if !ok {
		return merchantpaymentlinkuc.HistoryInput{}, false
	}

	return merchantpaymentlinkuc.HistoryInput{
		ExternalMerchantID: workspace.MerchantID,
		OutletScope:        workspace.Scope,
		LinkID:             linkID,
	}, true
}

func toListInput(c *gin.Context) (merchantpaymentlinkuc.ListInput, bool) {
	workspace, ok := authenticatedWorkspace(c)
	if !ok {
		return merchantpaymentlinkuc.ListInput{}, false
	}

	var pointID *model.MerchantAcceptancePointID
	if raw := strings.TrimSpace(c.Query("point_id")); raw != "" {
		parsed, parseErr := model.ParseMerchantAcceptancePointID(raw)
		if parseErr != nil {
			serdser.SerErr(c, cerr.InvalidArgument(fmt.Errorf("invalid point_id: %w", parseErr)))
			return merchantpaymentlinkuc.ListInput{}, false
		}

		pointID = &parsed
	}

	return merchantpaymentlinkuc.ListInput{
		ExternalMerchantID: workspace.MerchantID,
		OutletScope:        workspace.Scope,
		PointID:            pointID,
	}, true
}

func toRevokeInput(c *gin.Context) (merchantpaymentlinkuc.RevokeInput, bool) {
	workspace, ok := authenticatedWorkspace(c)
	if !ok {
		return merchantpaymentlinkuc.RevokeInput{}, false
	}

	linkID, ok := pathLinkID(c)
	if !ok {
		return merchantpaymentlinkuc.RevokeInput{}, false
	}

	return merchantpaymentlinkuc.RevokeInput{
		ExternalMerchantID: workspace.MerchantID,
		OutletScope:        workspace.Scope,
		LinkID:             linkID,
	}, true
}

func toCreateResponse(output merchantpaymentlinkuc.CreateOutput) createResponse {
	return createResponse{
		LinkID: output.LinkID, RootLinkID: output.RootLinkID,
		ExternalMerchantID: output.ExternalMerchantID, ExternalOutletID: &output.ExternalOutletID,
		PurchaseChannel: output.PurchaseChannel, Version: output.Version, Status: output.Status,
		PublicToken: output.PublicToken, ValidFrom: output.ValidFrom, ExpiresAt: output.ExpiresAt, Replayed: output.Replayed,
	}
}

func toPointCreateResponse(output merchantpaymentlinkuc.IssuePointLinkOutput) createResponse {
	point := output.Publication.Scope.AcceptancePointID
	link := output.Publication.Link
	resp := createResponse{
		LinkID: link.ID, RootLinkID: link.RootLinkID,
		ExternalMerchantID: output.Publication.Scope.ExternalMerchantID, PointID: &point,
		ActivationRevision: output.Publication.ActivationRevision, PurchaseChannel: model.PaymentLinkPurchaseChannel,
		Version: link.Version, Status: link.Status, PublicToken: output.PublicToken,
		ValidFrom: output.Publication.ValidFrom, ExpiresAt: output.TokenReplayableUntil, Replayed: output.Replayed,
	}
	if output.Publication.Plan.IsValid() {
		resp.PlanID = &output.Publication.Plan.PlanID
		resp.PlanVersionID = &output.Publication.Plan.PlanVersionID
	}
	return resp
}

func toRotateResponse(output merchantpaymentlinkuc.RotateOutput) rotateResponse {
	var retiring *retiringLinkResponse
	if output.Retiring != nil {
		retiring = &retiringLinkResponse{
			LinkID:     output.Retiring.LinkID,
			Version:    output.Retiring.Version,
			ValidUntil: output.Retiring.ValidUntil,
		}
	}

	resp := rotateResponse{
		PreviewOnly:        output.PreviewOnly,
		PointID:            output.PointID,
		ActivationRevision: output.ActivationRevision,
		LinkID:             output.LinkID,
		RootLinkID:         output.RootLinkID,
		ExternalMerchantID: output.ExternalMerchantID,
		Version:            output.Version,
		Status:             output.Status,
		PublicToken:        output.PublicToken,
		ValidFrom:          output.ValidFrom,
		Retiring:           retiring,
		ExpiresAt:          output.ExpiresAt,
		Replayed:           output.Replayed,
	}
	if output.PointID != nil && output.PointPlan.IsValid() {
		resp.PlanID = &output.PointPlan.PlanID
		resp.PlanVersionID = &output.PointPlan.PlanVersionID
	}
	return resp
}

func toRevokeResponse(output merchantpaymentlinkuc.RevokeOutput) revokeResponse {
	return revokeResponse{
		RootLinkID: output.RootLinkID,
		RevokedIDs: output.RevokedIDs,
		RevokedAt:  output.RevokedAt,
	}
}

func toLinkResponses(views []merchantpaymentlinkuc.LinkView) []linkResponse {
	items := make([]linkResponse, 0, len(views))
	for _, item := range views {
		items = append(items, toLinkResponse(item))
	}
	return items
}
