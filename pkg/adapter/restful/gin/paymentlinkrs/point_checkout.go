package paymentlinkrs

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
)

// PointBuyerCheckout connects the same hosted routes to the disjoint set of
// explicitly published Point sessions. The default registration has no Point
// backend and preserves all Outlet behavior.
type PointBuyerCheckout interface {
	Create(context.Context, checkoutsessionuc.PointCheckoutFromLinkInput) (checkoutsessionuc.CreateFromPaymentLinkOutput, error)
	Get(context.Context, PointBuyerSession) (checkoutsessionuc.GetPaymentLinkSessionOutput, error)
	Inspect(context.Context, PointBuyerSession) (checkoutsessionuc.GetPaymentLinkSessionOutput, error)
	Select(context.Context, PointBuyerSession, model.FinancingPlanVersionID, int) (checkoutsessionuc.SelectSelectionOutput, error)
	Confirm(context.Context, PointBuyerSession, int, uuid.UUID) (checkoutsessionuc.ConfirmOutput, error)
	Cancel(context.Context, PointBuyerSession) (checkoutsessionuc.CancelOutput, error)
}

// findPointSession first classifies the exact Point request. An accepted Point
// never falls back to Outlet handling if a subsequent operation fails.
func (rs *resource) findPointSession(
	c *gin.Context,
	inspectOnly bool,
) (PointBuyerSession, checkoutsessionuc.GetPaymentLinkSessionOutput, bool) {
	const op = "paymentlinkrs.resource.findPointSession"
	if rs.pointCheckout == nil {
		return PointBuyerSession{}, checkoutsessionuc.GetPaymentLinkSessionOutput{}, false
	}

	input, ok := toPointBuyerSession(c, op)
	if !ok {
		return PointBuyerSession{}, checkoutsessionuc.GetPaymentLinkSessionOutput{}, true
	}

	read := rs.pointCheckout.Get
	if inspectOnly {
		read = rs.pointCheckout.Inspect
	}
	output, err := read(c.Request.Context(), input)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return PointBuyerSession{}, checkoutsessionuc.GetPaymentLinkSessionOutput{}, false
		}

		serdser.SerErr(c, err)

		return PointBuyerSession{}, checkoutsessionuc.GetPaymentLinkSessionOutput{}, true
	}

	input.ConfirmationObservation = output.PointConfirmationObservation
	return input, output, true
}
