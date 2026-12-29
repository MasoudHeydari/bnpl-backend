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
// uses the existing legal reference-version fence for every exact plan and
// grants no financial or issuance authority. Results are aligned with the
// input selections; common remote Point facts are request-local only.
func (uc *UseCase) EvaluatePointPublicationCommercial(
	ctx context.Context,
	auth permission.AuthContext,
	pointID model.MerchantAcceptancePointID,
	expectedRevision int64,
	selections []model.PointActivationPlanSelection,
) ([]error, error) {
	const op = "merchantpaymentlinkuc.UseCase.EvaluatePointPublicationCommercial"

	if auth.SubjectID.IsZero() {
		return nil, cerr.Unauthorized(fmt.Errorf("%s: authenticated merchant actor is required", op))
	}

	workspace, ok := permission.MerchantWorkspaceFromContext(ctx)
	if !ok || !workspace.Scope.IsAllOutlets() || auth.TenantID.IsZero() || auth.ContextID.IsZero() ||
		!auth.HasAnyPermission(permission.MerchantParticipationsReadMerchant) {
		return nil, cerr.Forbidden(fmt.Errorf("%s: merchant-wide participation read access is required", op))
	}

	if pointID.IsZero() || expectedRevision <= 0 {
		return nil, cerr.InvalidArgument(fmt.Errorf("%s: point and active lifecycle revision are required", op))
	}

	if !uc.pointIssuance.configured() {
		return nil, cerr.ServiceUnavailable(fmt.Errorf("%s: point publication policy is not configured", op))
	}

	results := make([]error, len(selections))
	common := &pointPublicationObservation{}
	for i, selection := range selections {
		results[i] = uc.evaluatePointPublicationCommercial(
			ctx,
			workspace,
			pointID,
			expectedRevision,
			selection,
			common,
		)
	}

	return results, nil
}
