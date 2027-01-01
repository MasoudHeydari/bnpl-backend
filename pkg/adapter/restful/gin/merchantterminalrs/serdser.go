package merchantterminalrs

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
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantterminaluc"
)

// cacheControlNoStore keeps responses that carry a plaintext API key out of
// shared and browser caches.
const cacheControlNoStore = "no-store"

// maxGraceSeconds is the largest grace period that converts to a time.Duration
// without overflow. Larger values are clamped and rejected by the use case as
// exceeding the configured maximum.
const maxGraceSeconds = int64(math.MaxInt64 / int64(time.Second))

type provisionRequest struct {
	// Channel is the explicitly selected checkout channel for this terminal.
	Channel model.PurchaseChannel `json:"purchase_channel" binding:"required" swaggertype:"string" enums:"online,pos" example:"online"`
}

type rotateRequest struct {
	// GracePeriodSeconds is how long the previous API key stays accepted. Omit
	// it to use the server default; 0 retires the previous key immediately.
	GracePeriodSeconds *int64 `json:"grace_period_seconds,omitempty" binding:"omitempty,min=0" example:"3600" minimum:"0"`
}

type provisionResponse struct {
	ExternalMerchantID model.ExternalMerchantID           `json:"external_merchant_id" example:"8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c" format:"uuid"`
	TerminalID         model.TerminalID                   `json:"terminal_id" swaggertype:"string" example:"4829174650293817"`
	CredentialID       model.MerchantTerminalCredentialID `json:"credential_id" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b" format:"uuid"`
	CredentialVersion  int64                              `json:"credential_version" example:"1"`
	APIKey             string                             `json:"api_key" example:"bnpl_live_example"`
	CreatedAt          time.Time                          `json:"created_at" example:"2026-08-09T12:00:00Z"`
	ExpiresAt          time.Time                          `json:"api_key_replayable_until" example:"2026-08-10T12:00:00Z"`
	Replayed           bool                               `json:"replayed" example:"false"`
}

type retiringCredentialResponse struct {
	CredentialID model.MerchantTerminalCredentialID `json:"credential_id" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b" format:"uuid"`
	Version      int64                              `json:"version" example:"1"`
	RetireAt     time.Time                          `json:"retire_at" example:"2026-08-10T12:00:00Z"`
}

type rotateResponse struct {
	ExternalMerchantID model.ExternalMerchantID           `json:"external_merchant_id" example:"8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c" format:"uuid"`
	TerminalID         model.TerminalID                   `json:"terminal_id" swaggertype:"string" example:"4829174650293817"`
	CredentialID       model.MerchantTerminalCredentialID `json:"credential_id" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b" format:"uuid"`
	CredentialVersion  int64                              `json:"credential_version" example:"2"`
	APIKey             string                             `json:"api_key" example:"bnpl_live_example"`
	ActivatedAt        time.Time                          `json:"activated_at" example:"2026-08-09T12:00:00Z"`
	Retiring           *retiringCredentialResponse        `json:"retiring_credential,omitempty"`
	ExpiresAt          time.Time                          `json:"api_key_replayable_until" example:"2026-08-10T12:00:00Z"`
	Replayed           bool                               `json:"replayed" example:"false"`
}

type retireResponse struct {
	CredentialID model.MerchantTerminalCredentialID `json:"credential_id" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b" format:"uuid"`
	Version      int64                              `json:"version" example:"1"`
	RetiredAt    time.Time                          `json:"retired_at" example:"2026-08-09T12:00:00Z"`
}

type activeCredentialResponse struct {
	CredentialID model.MerchantTerminalCredentialID `json:"credential_id" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b" format:"uuid"`
	Version      int64                              `json:"version" example:"1"`
	ActivatedAt  time.Time                          `json:"activated_at" example:"2026-08-09T12:00:00Z"`
}

type getResponse struct {
	ExternalMerchantID model.ExternalMerchantID     `json:"external_merchant_id" example:"8e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c" format:"uuid"`
	TerminalID         model.TerminalID             `json:"terminal_id" swaggertype:"string" example:"4829174650293817"`
	Status             model.MerchantTerminalStatus `json:"status" example:"active"`
	CreatedAt          time.Time                    `json:"created_at" example:"2026-08-09T12:00:00Z"`
	UpdatedAt          time.Time                    `json:"updated_at" example:"2026-08-09T12:00:00Z"`
	ActiveCredential   *activeCredentialResponse    `json:"active_credential,omitempty"`
	Retiring           *retiringCredentialResponse  `json:"retiring_credential,omitempty"`
}

// idempotencyKey reads the required Idempotency-Key header. Length limits are
// enforced by the use case.
func idempotencyKey(c *gin.Context) (string, bool) {
	key := strings.TrimSpace(c.GetHeader(header.IdempotencyKey))
	if key == "" {
		serdser.SerValidationErr(c, header.IdempotencyKey, "validation.idempotency_key_header_required")

		return "", false
	}

	return key, true
}

func authenticatedMerchantID(c *gin.Context) (model.ExternalMerchantID, bool) {
	const op = "merchantterminalrs.authenticatedMerchantID"

	workspace, ok := permission.MerchantWorkspaceFromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("%s: merchant workspace is missing", op)))

		return model.ExternalMerchantID{}, false
	}

	if !workspace.Scope.IsValid() {
		serdser.SerErr(c, cerr.Forbidden(fmt.Errorf("%s: invalid outlet scope", op)))

		return model.ExternalMerchantID{}, false
	}

	return workspace.MerchantID, true
}

func pathOutletID(c *gin.Context) (model.ExternalOutletID, bool) {
	const op = "merchantterminalrs.pathOutletID"

	raw := c.Param("external_outlet_id")
	outletID, err := model.ParseExternalOutletID(raw)
	if err != nil || outletID.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(fmt.Errorf("%s: invalid external_outlet_id", op)))

		return model.ExternalOutletID{}, false
	}

	workspace, ok := permission.MerchantWorkspaceFromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("%s: merchant workspace is missing", op)))

		return model.ExternalOutletID{}, false
	}

	// ALL_OUTLETS and SELECTED_OUTLETS may both operate on an outlet within
	// their scope; merchant-wide settings are the only ALL_OUTLETS-only surface.
	if !workspace.Scope.AllowsOutlet(outletID) {
		serdser.SerErr(c, cerr.Forbidden(fmt.Errorf("%s: outlet is outside the authorized scope", op)))

		return model.ExternalOutletID{}, false
	}

	return outletID, true
}

func toProvisionInput(c *gin.Context) (merchantterminaluc.ProvisionInput, bool) {
	merchantID, ok := authenticatedMerchantID(c)
	if !ok {
		return merchantterminaluc.ProvisionInput{}, false
	}

	outletID, ok := pathOutletID(c)
	if !ok {
		return merchantterminaluc.ProvisionInput{}, false
	}

	key, ok := idempotencyKey(c)
	if !ok {
		return merchantterminaluc.ProvisionInput{}, false
	}

	var req provisionRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return merchantterminaluc.ProvisionInput{}, false
	}

	err := model.ValidateMerchantTerminalChannel(req.Channel)
	if err != nil {
		serdser.SerValidationErr(c, "purchase_channel", "validation.terminal_channel_invalid")

		return merchantterminaluc.ProvisionInput{}, false
	}

	return merchantterminaluc.ProvisionInput{
		ExternalMerchantID: merchantID,
		ExternalOutletID:   outletID,
		Channel:            req.Channel,
		IdempotencyKey:     key,
	}, true
}

func toGetInput(c *gin.Context) (merchantterminaluc.GetInput, bool) {
	merchantID, ok := authenticatedMerchantID(c)
	if !ok {
		return merchantterminaluc.GetInput{}, false
	}

	outletID, ok := pathOutletID(c)
	if !ok {
		return merchantterminaluc.GetInput{}, false
	}

	return merchantterminaluc.GetInput{
		ExternalMerchantID: merchantID,
		ExternalOutletID:   outletID,
	}, true
}

func toGetResponse(output merchantterminaluc.GetOutput) []getResponse {
	items := make([]getResponse, 0, len(output.Items))

	for _, terminal := range output.Items {
		response := getResponse{
			ExternalMerchantID: terminal.ExternalMerchantID,
			TerminalID:         terminal.TerminalID,
			Status:             terminal.Status,
			CreatedAt:          terminal.CreatedAt,
			UpdatedAt:          terminal.UpdatedAt,
		}

		if terminal.ActiveCredential != nil {
			response.ActiveCredential = &activeCredentialResponse{
				CredentialID: terminal.ActiveCredential.CredentialID,
				Version:      terminal.ActiveCredential.Version,
				ActivatedAt:  terminal.ActiveCredential.ActivatedAt,
			}
		}

		if terminal.Retiring != nil {
			response.Retiring = &retiringCredentialResponse{
				CredentialID: terminal.Retiring.CredentialID,
				Version:      terminal.Retiring.Version,
				RetireAt:     terminal.Retiring.RetireAt,
			}
		}

		items = append(items, response)
	}

	return items
}

func toProvisionResponse(output merchantterminaluc.ProvisionOutput) provisionResponse {
	return provisionResponse{
		ExternalMerchantID: output.ExternalMerchantID,
		TerminalID:         output.TerminalID,
		CredentialID:       output.CredentialID,
		CredentialVersion:  output.CredentialVersion,
		APIKey:             output.APIKey,
		CreatedAt:          output.CreatedAt,
		ExpiresAt:          output.ExpiresAt,
		Replayed:           output.Replayed,
	}
}

func toRotateInput(c *gin.Context) (merchantterminaluc.RotateInput, bool) {
	merchantID, ok := authenticatedMerchantID(c)
	if !ok {
		return merchantterminaluc.RotateInput{}, false
	}

	outletID, ok := pathOutletID(c)
	if !ok {
		return merchantterminaluc.RotateInput{}, false
	}

	key, ok := idempotencyKey(c)
	if !ok {
		return merchantterminaluc.RotateInput{}, false
	}

	var grace *time.Duration

	// The body is optional: an empty body selects the default grace period.
	if c.Request.ContentLength != 0 {
		var req rotateRequest
		if !serdser.Bind(c, &req, binding.JSON) {
			return merchantterminaluc.RotateInput{}, false
		}

		if req.GracePeriodSeconds != nil {
			seconds := min(*req.GracePeriodSeconds, maxGraceSeconds)
			duration := time.Duration(seconds) * time.Second
			grace = &duration
		}
	}

	return merchantterminaluc.RotateInput{
		ExternalMerchantID: merchantID,
		ExternalOutletID:   outletID,
		GracePeriod:        grace,
		IdempotencyKey:     key,
	}, true
}

func toRotateResponse(output merchantterminaluc.RotateOutput) rotateResponse {
	response := rotateResponse{
		ExternalMerchantID: output.ExternalMerchantID,
		TerminalID:         output.TerminalID,
		CredentialID:       output.CredentialID,
		CredentialVersion:  output.CredentialVersion,
		APIKey:             output.APIKey,
		ActivatedAt:        output.ActivatedAt,
		ExpiresAt:          output.ExpiresAt,
		Replayed:           output.Replayed,
	}

	if output.Retiring != nil {
		response.Retiring = &retiringCredentialResponse{
			CredentialID: output.Retiring.CredentialID,
			Version:      output.Retiring.Version,
			RetireAt:     output.Retiring.RetireAt,
		}
	}

	return response
}

func toRetireInput(c *gin.Context) (merchantterminaluc.RetireInput, bool) {
	merchantID, ok := authenticatedMerchantID(c)
	if !ok {
		return merchantterminaluc.RetireInput{}, false
	}

	outletID, ok := pathOutletID(c)
	if !ok {
		return merchantterminaluc.RetireInput{}, false
	}

	credentialID, err := model.ParseMerchantTerminalCredentialID(c.Param("credential_id"))
	if err != nil || credentialID.IsZero() {
		serdser.SerValidationErr(c, "credential_id", "validation.credential_id_invalid")

		return merchantterminaluc.RetireInput{}, false
	}

	return merchantterminaluc.RetireInput{
		ExternalMerchantID: merchantID,
		ExternalOutletID:   outletID,
		CredentialID:       credentialID,
	}, true
}

func toRetireResponse(output merchantterminaluc.RetireOutput) retireResponse {
	return retireResponse{
		CredentialID: output.CredentialID,
		Version:      output.Version,
		RetiredAt:    output.RetiredAt,
	}
}
