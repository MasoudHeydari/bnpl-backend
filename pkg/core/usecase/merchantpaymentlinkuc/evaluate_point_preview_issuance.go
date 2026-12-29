package merchantpaymentlinkuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

// EvaluatePointPreviewIssuance applies the same publication policy as
// IssuePointLink without creating a link or authorizing a purchase. It retains
// the existing issuance-specific authorization boundary.
func (uc *UseCase) EvaluatePointPreviewIssuance(
	ctx context.Context,
	auth permission.AuthContext,
	pointID model.MerchantAcceptancePointID,
	expectedRevision int64,
	selection model.PointActivationPlanSelection,
) error {
	const op = "merchantpaymentlinkuc.UseCase.EvaluatePointPreviewIssuance"

	if !uc.pointIssuance.configured() || uc.pointIssuance.LockEvidenceForPlans == nil || uc.pointIssuance.RefreshLegalForPlans == nil || uc.pointIssuance.RequireLegalForPlans == nil {
		return cerr.ServiceUnavailable(fmt.Errorf("%s: preview issuance is not configured", op))
	}

	if !selection.IsValid() {
		return cerr.InvalidArgument(fmt.Errorf("%s: exact plan is required", op))
	}

	workspace, err := pointLinkIssuanceWorkspace(ctx, IssuePointLinkInput{
		Auth: auth, PointID: pointID, ExpectedActivationRevision: expectedRevision, IdempotencyKey: "preview-eval",
	})
	if err != nil {
		return err
	}

	results, err := uc.evaluatePointPublicationPlans(ctx, workspace, pointID, expectedRevision, []model.PointActivationPlanSelection{selection})
	if err != nil {
		return err
	}

	return results[0]
}
