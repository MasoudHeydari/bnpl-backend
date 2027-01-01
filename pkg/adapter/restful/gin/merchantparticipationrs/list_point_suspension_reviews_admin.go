package merchantparticipationrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/pagination"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// listPointSuspensionReviewsAdmin reads the exact review queue.
//
//	@Summary List administrative Point suspension reviews
//	@Tags Merchant Onboarding
//	@Produce json
//	@Param external_merchant_id query string false "Merchant UUID" format(uuid)
//	@Param acceptance_point_id query string false "Point UUID" format(uuid)
//	@Param sales_channel_id query string false "Exact sales channel identity"
//	@Param review_id query string false "Exact review UUID" format(uuid)
//	@Param status query string false "Review status" Enums(pending,approved,rejected)
//	@Param limit query int false "Page size" minimum(1) maximum(100)
//	@Param after_id query string false "Last review UUID" format(uuid)
//	@Param after_created_at query string false "Last review request time RFC3339Nano"
//	@Param order query string false "Keyset order" Enums(asc,desc)
//	@Param x-auth-subject-id header string true "Trusted subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Trusted tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Trusted context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Trusted permissions" example(bnpl:merchant:participations:read:any)
//	@Success 200 {object} adminPointSuspensionReviewListEnvelope
//	@Failure 400,401,403,422,500 {object} serdser.ErrorResponse
//	@Header 200,400,401,403,422,500 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 200,400,401,403,422,500 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 200,400,401,403,422,500 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Security PermissionAuth
//	@Router /api/v1/admin/merchant/acceptance-point-suspension-reviews [get]
func (rs pointLifecycleResource) listPointSuspensionReviewsAdmin(c *gin.Context) {
	auth, ok := authFromContext(c)
	if !ok {
		return
	}
	filter, ok := toAdminPointSuspensionReviewFilter(c)
	if !ok {
		return
	}
	page, ok := pagination.ParseKeyset(c)
	if !ok {
		return
	}
	c.Header("Cache-Control", "private, no-store")
	out, err := rs.drafts.AdminListPointSuspensionReviews(c.Request.Context(), auth, rs.repositories.Points, filter, page)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}
	serdser.SerKeyset(c, http.StatusOK, serdser.SuccessCodeMerchantPointGovernanceReturned, serdser.SuccessMessageMerchantPointGovernanceReturned, toAdminPointSuspensionReviewPage(out))
}
