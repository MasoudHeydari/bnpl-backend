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
	ExternalOutletID   model.ExternalOutletID           `json:"external_outlet_id" binding:"required" example:"8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c" format:"uuid"`
	ExternalPresenceID model.ExternalMerchantPresenceID `json:"external_presence_id" binding:"required" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b" format:"uuid"`
}

type rotateRequest struct {
	GracePeriodSeconds *int64 `json:"grace_period_seconds,omitempty" binding:"omitempty,min=0" example:"3600" minimum:"0"`
}

type linkResponse struct {
	LifecycleUsable    bool                             `json:"lifecycle_usable" example:"true"`
	LinkID             model.MerchantPaymentLinkID      `json:"id" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b" format:"uuid"`
	RootLinkID         model.MerchantPaymentLinkID      `json:"root_link_id" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b" format:"uuid"`
	ExternalMerchantID model.ExternalMerchantID         `json:"external_merchant_id" example:"8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c" format:"uuid"`
	ExternalOutletID   model.ExternalOutletID           `json:"external_outlet_id" example:"8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c" format:"uuid"`
	ExternalPresenceID model.ExternalMerchantPresenceID `json:"external_presence_id" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b" format:"uuid"`
	PurchaseChannel    model.PurchaseChannel            `json:"purchase_channel" example:"payment_link"`
	Version            int64                            `json:"version" example:"1"`
	Status             model.MerchantPaymentLinkStatus  `json:"status" example:"active"`
	ValidFrom          time.Time                        `json:"valid_from" example:"2026-08-09T12:00:00Z"`
	ValidUntil         *time.Time                       `json:"valid_until,omitempty" example:"2026-08-09T13:00:00Z"`
	CreatedAt          time.Time                        `json:"created_at" example:"2026-08-09T12:00:00Z"`
	UpdatedAt          time.Time                        `json:"updated_at" example:"2026-08-09T12:00:00Z"`
}

type createResponse struct {
	LinkID             model.MerchantPaymentLinkID      `json:"id" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b" format:"uuid"`
	RootLinkID         model.MerchantPaymentLinkID      `json:"root_link_id" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b" format:"uuid"`
	ExternalMerchantID model.ExternalMerchantID         `json:"external_merchant_id" example:"8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c" format:"uuid"`
	ExternalOutletID   model.ExternalOutletID           `json:"external_outlet_id" example:"8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c" format:"uuid"`
	ExternalPresenceID model.ExternalMerchantPresenceID `json:"external_presence_id" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b" format:"uuid"`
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
	LinkID             model.MerchantPaymentLinkID     `json:"id" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b" format:"uuid"`
	RootLinkID         model.MerchantPaymentLinkID     `json:"root_link_id" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b" format:"uuid"`
	ExternalMerchantID model.ExternalMerchantID        `json:"external_merchant_id" example:"8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c" format:"uuid"`
	Version            int64                           `json:"version" example:"2"`
	Status             model.MerchantPaymentLinkStatus `json:"status" example:"active"`
	PublicToken        string                          `json:"public_token" example:"mpl_example"`
	ValidFrom          time.Time                       `json:"valid_from" example:"2026-08-09T12:00:00Z"`
	Retiring           *retiringLinkResponse           `json:"retiring,omitempty"`
	ExpiresAt          time.Time                       `json:"token_replayable_until" example:"2026-08-10T12:00:00Z"`
	Replayed           bool                            `json:"replayed" example:"false"`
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
	return linkResponse{
		LinkID:             view.LinkID,
		RootLinkID:         view.RootLinkID,
		ExternalMerchantID: view.ExternalMerchantID,
		ExternalOutletID:   view.ExternalOutletID,
		ExternalPresenceID: view.ExternalPresenceID,
		PurchaseChannel:    view.PurchaseChannel,
		Version:            view.Version,
		Status:             view.Status,
		LifecycleUsable:    view.LifecycleUsable,
		ValidFrom:          view.ValidFrom,
		ValidUntil:         view.ValidUntil,
		CreatedAt:          view.CreatedAt,
		UpdatedAt:          view.UpdatedAt,
	}
}

func toCreateInput(c *gin.Context) (merchantpaymentlinkuc.CreateInput, bool) {
	workspace, ok := authenticatedWorkspace(c)
	if !ok {
		return merchantpaymentlinkuc.CreateInput{}, false
	}

	key, ok := idempotencyKey(c)
	if !ok {
		return merchantpaymentlinkuc.CreateInput{}, false
	}

	var req createRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return merchantpaymentlinkuc.CreateInput{}, false
	}

	return merchantpaymentlinkuc.CreateInput{
		ExternalMerchantID: workspace.MerchantID,
		OutletScope:        workspace.Scope,
		ExternalOutletID:   req.ExternalOutletID,
		ExternalPresenceID: req.ExternalPresenceID,
		IdempotencyKey:     key,
	}, true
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

	return merchantpaymentlinkuc.RotateInput{
		ExternalMerchantID: workspace.MerchantID,
		OutletScope:        workspace.Scope,
		LinkID:             linkID,
		GracePeriod:        grace,
		IdempotencyKey:     key,
	}, true
}
