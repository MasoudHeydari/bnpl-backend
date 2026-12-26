package merchantparticipationrs

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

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

type pointEligibilityEnvelope struct {
	Data pointEligibilityResponse        `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// decideEligibility approves or revokes Payment Link eligibility for one exact point and plan version.
//
//	@Summary Decide point eligibility (Development only)
//	@Description Requires both financing and purchase channel management permissions. Does not activate the point or authorize a sale.
//	@Tags Merchant Onboarding Development
//	@Accept json
//	@Produce json
//	@Param Idempotency-Key header string true "Stable command UUID" format(uuid)
//	@Param request body pointEligibilityRequest true "Exact point and plan version"
//	@Param x-auth-subject-id header string true "Trusted subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Trusted tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Trusted context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Trusted financing and channel management permissions" example(bnpl:merchant:financingeligibilities:manage:any,bnpl:merchant:purchasechanneleligibilities:manage:any)
//	@Success 200 {object} pointEligibilityEnvelope
//	@Failure 400 {object} serdser.ErrorResponse
//	@Failure 401 {object} serdser.ErrorResponse
//	@Failure 403 {object} serdser.ErrorResponse
//	@Failure 404 {object} serdser.ErrorResponse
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
//	@Header 404 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 404 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 404 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 409 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 409 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 409 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Header 500 {string} X-Trace-Id "Returned by the trace middleware"
//	@Header 500 {string} X-Request-Id "Returned by the trace middleware"
//	@Header 500 {string} X-Correlation-Id "Returned by the trace middleware"
//	@Security PermissionAuth
//	@Router /api/v1/admin/merchant/onboarding-points/eligibility [post]
func (rs developmentPointResource) decideEligibility(c *gin.Context) {
	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return
	}

	var in pointEligibilityRequest
	if !serdser.Bind(c, &in, binding.JSON) {
		return
	}

	decision, err := rs.drafts.DecidePointEligibility(
		c.Request.Context(),
		merchantparticipationuc.PointEligibilityRepositories{
			Profiles: rs.repositories.Profiles, Points: rs.repositories.Points, Plans: rs.repositories.Plans,
		},
		merchantparticipationuc.DecidePointEligibilityInput{
			CommandID: command, MerchantID: in.MerchantID, PointID: in.PointID,
			PlanID: in.PlanID, PlanVersionID: in.PlanVersionID, Status: in.Status,
		},
	)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeMerchantPointEligibilityDecided,
		serdser.SuccessMessageMerchantPointEligibilityDecided,
		pointEligibilityResponse{
			PointID: decision.Scope.AcceptancePointID, PlanVersionID: decision.Scope.PlanVersionID,
			Channel: model.PaymentLinkPurchaseChannel, Status: decision.Status, Revision: decision.Revision,
		},
	)
}
