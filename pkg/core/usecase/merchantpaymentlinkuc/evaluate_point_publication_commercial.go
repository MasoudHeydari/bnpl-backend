package merchantpaymentlinkuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

// EvaluatePointPublicationCommercial observes commercial publication readiness
// independently of the viewing actor's ability to issue links. Only a verified
// merchant-wide participation reader may inspect the exact owned Point. It
// uses the existing legal reference-version fence and grants no financial or
// issuance authority.
func (uc *UseCase) EvaluatePointPublicationCommercial(
	ctx context.Context,
	auth permission.AuthContext,
	pointID model.MerchantAcceptancePointID,
	expectedRevision int64,
	selection model.PointActivationPlanSelection,
) error {
	const op = "merchantpaymentlinkuc.UseCase.EvaluatePointPublicationCommercial"

	if auth.SubjectID.IsZero() {
		return cerr.Unauthorized(fmt.Errorf("%s: authenticated merchant actor is required", op))
	}

	workspace, ok := permission.MerchantWorkspaceFromContext(ctx)
	if !ok || !workspace.Scope.IsAllOutlets() || auth.TenantID.IsZero() || auth.ContextID.IsZero() ||
		!auth.HasAnyPermission(permission.MerchantParticipationsReadMerchant) {
		return cerr.Forbidden(fmt.Errorf("%s: merchant-wide participation read access is required", op))
	}

	if pointID.IsZero() || expectedRevision <= 0 {
		return cerr.InvalidArgument(fmt.Errorf("%s: point and active lifecycle revision are required", op))
	}

	if !uc.pointIssuance.configured() {
		return cerr.ServiceUnavailable(fmt.Errorf("%s: point publication policy is not configured", op))
	}

	return uc.evaluatePointPublicationCommercial(ctx, workspace, pointID, expectedRevision, selection)
}
