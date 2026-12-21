package merchantparticipationrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"

	"github.com/parstis/bnpl-backend/internal/buildprofile"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

const onboardingDraftPath = "/merchant/onboarding-draft"

// RegisterDevelopmentOnboarding exposes only private draft progress; it
// grants no participation, contractual or checkout authority.
func RegisterDevelopmentOnboarding(router *gin.RouterGroup, drafts *merchantparticipationuc.OnboardingDrafts) {
	if !buildprofile.IsDevelopment() || drafts == nil {
		return
	}

	rs := developmentOnboardingResource{drafts: drafts}
	auth := middleware.AuthContext()
	group := router.Group(onboardingDraftPath,
		auth.RequireAny(permission.MerchantParticipationsSubmitMerchant),
		auth.RequireMerchantWorkspace(),
		auth.RequireAllMerchantOutlets(),
	)
	group.POST("", rs.open)
	group.GET("", rs.read)
	group.PUT("/channel", rs.selectChannel)
	group.POST("/seal", rs.seal)
}

type developmentOnboardingResource struct {
	drafts *merchantparticipationuc.OnboardingDrafts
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

type onboardingDraftEnvelope struct {
	Data onboardingDraftResponse         `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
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

// open serves the trusted Development workspace.
//
//	@Summary Open or resume the private Merchant draft (Development only)
//	@Description Requires bnpl:merchant:participations:submit:merchant and a verified merchant-wide workspace. Does not approve participation or enable sales.
//	@Tags Merchant Onboarding Development
//	@Produce json
//	@Param x-auth-subject-id header string true "Trusted subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Trusted tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Trusted context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Trusted permissions" example(bnpl:merchant:participations:submit:merchant)
//	@Param Idempotency-Key header string true "Stable command UUID" format(uuid)
//	@Success 200 {object} onboardingDraftEnvelope
//	@Failure 400 {object} serdser.ErrorResponse
//	@Failure 401 {object} serdser.ErrorResponse
//	@Failure 403 {object} serdser.ErrorResponse
//	@Failure 409 {object} serdser.ErrorResponse
//	@Failure 500 {object} serdser.ErrorResponse
//	@Header 200 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 200 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 200 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 400 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 400 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 400 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 401 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 401 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 401 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 403 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 403 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 403 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 409 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 409 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 409 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 500 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 500 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 500 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Security PermissionAuth
//	@Router /api/v1/merchant/onboarding-draft [post]
func (rs developmentOnboardingResource) open(c *gin.Context) {
	auth, ok := authFromContext(c)
	if !ok {
		return
	}

	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return
	}

	draft, err := rs.drafts.Open(c.Request.Context(), auth, command)
	sendOnboardingDraft(c, draft, err)
}

// read serves the trusted Development workspace.
//
//	@Summary Read the current private Merchant draft (Development only)
//	@Description Requires bnpl:merchant:participations:submit:merchant and a verified merchant-wide workspace. Does not approve participation or enable sales.
//	@Tags Merchant Onboarding Development
//	@Produce json
//	@Param x-auth-subject-id header string true "Trusted subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Trusted tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Trusted context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Trusted permissions" example(bnpl:merchant:participations:submit:merchant)
//	@Success 200 {object} onboardingDraftEnvelope
//	@Failure 401 {object} serdser.ErrorResponse
//	@Failure 403 {object} serdser.ErrorResponse
//	@Failure 404 {object} serdser.ErrorResponse
//	@Failure 500 {object} serdser.ErrorResponse
//	@Header 200 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 200 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 200 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 401 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 401 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 401 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 403 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 403 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 403 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 404 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 404 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 404 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 500 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 500 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 500 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Security PermissionAuth
//	@Router /api/v1/merchant/onboarding-draft [get]
func (rs developmentOnboardingResource) read(c *gin.Context) {
	auth, ok := authFromContext(c)
	if !ok {
		return
	}

	draft, err := rs.drafts.Read(c.Request.Context(), auth)
	sendOnboardingDraft(c, draft, err)
}

// selectChannel serves the trusted Development workspace.
//
//	@Summary Select an authoritative sales channel (Development only)
//	@Description Requires bnpl:merchant:participations:submit:merchant and a verified merchant-wide workspace. Does not approve participation or enable sales.
//	@Tags Merchant Onboarding Development
//	@Produce json
//	@Param x-auth-subject-id header string true "Trusted subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Trusted tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Trusted context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Trusted permissions" example(bnpl:merchant:participations:submit:merchant)
//	@Param Idempotency-Key header string true "Stable command UUID" format(uuid)
//	@Accept json
//	@Param request body onboardingChannelRequest true "Draft intent"
//	@Success 200 {object} onboardingDraftEnvelope
//	@Failure 400 {object} serdser.ErrorResponse
//	@Failure 401 {object} serdser.ErrorResponse
//	@Failure 403 {object} serdser.ErrorResponse
//	@Failure 404 {object} serdser.ErrorResponse
//	@Failure 409 {object} serdser.ErrorResponse
//	@Failure 500 {object} serdser.ErrorResponse
//	@Failure 503 {object} serdser.ErrorResponse
//	@Header 200 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 200 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 200 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 400 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 400 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 400 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 401 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 401 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 401 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 403 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 403 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 403 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 404 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 404 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 404 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 409 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 409 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 409 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 500 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 500 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 500 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 503 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 503 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 503 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Security PermissionAuth
//	@Router /api/v1/merchant/onboarding-draft/channel [put]
func (rs developmentOnboardingResource) selectChannel(c *gin.Context) {
	auth, ok := authFromContext(c)
	if !ok {
		return
	}

	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return
	}

	var input onboardingChannelRequest
	if !serdser.Bind(c, &input, binding.JSON) {
		return
	}

	draft, err := rs.drafts.SelectChannel(c.Request.Context(), merchantparticipationuc.SelectOnboardingDraftChannel{
		Auth: auth, CommandID: command, DraftID: input.DraftID, ExpectedRevision: input.ExpectedRevision, ChannelID: input.ChannelID,
	})
	sendOnboardingDraft(c, draft, err)
}

// seal serves the trusted Development workspace.
//
//	@Summary Seal the exact Merchant draft revision (Development only)
//	@Description Requires bnpl:merchant:participations:submit:merchant and a verified merchant-wide workspace. Ensures the Merchant has a BNPL profile, creating it as pending_review only if missing. A fresh key for the exact sealed revision can resume profile creation. Does not approve participation or enable sales.
//	@Tags Merchant Onboarding Development
//	@Produce json
//	@Param x-auth-subject-id header string true "Trusted subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Trusted tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Trusted context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Trusted permissions" example(bnpl:merchant:participations:submit:merchant)
//	@Param Idempotency-Key header string true "Stable command UUID" format(uuid)
//	@Accept json
//	@Param request body onboardingDraftRevision true "Draft intent"
//	@Success 200 {object} onboardingDraftEnvelope
//	@Failure 400 {object} serdser.ErrorResponse
//	@Failure 401 {object} serdser.ErrorResponse
//	@Failure 403 {object} serdser.ErrorResponse
//	@Failure 404 {object} serdser.ErrorResponse
//	@Failure 409 {object} serdser.ErrorResponse
//	@Failure 500 {object} serdser.ErrorResponse
//	@Failure 503 {object} serdser.ErrorResponse
//	@Header 200 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 200 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 200 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 400 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 400 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 400 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 401 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 401 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 401 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 403 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 403 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 403 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 404 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 404 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 404 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 409 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 409 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 409 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 500 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 500 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 500 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 503 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 503 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 503 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Security PermissionAuth
//	@Router /api/v1/merchant/onboarding-draft/seal [post]
func (rs developmentOnboardingResource) seal(c *gin.Context) {
	auth, ok := authFromContext(c)
	if !ok {
		return
	}

	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return
	}

	var input onboardingDraftRevision
	if !serdser.Bind(c, &input, binding.JSON) {
		return
	}

	draft, err := rs.drafts.SealInitial(c.Request.Context(), merchantparticipationuc.SealOnboardingDraft{
		Auth: auth, CommandID: command, DraftID: input.DraftID, ExpectedRevision: input.ExpectedRevision,
	})
	sendOnboardingDraft(c, draft, err)
}
