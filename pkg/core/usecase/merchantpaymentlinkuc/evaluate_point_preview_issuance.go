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
) error {
	const op = "merchantpaymentlinkuc.UseCase.EvaluatePointPreviewIssuance"

	if !uc.pointIssuance.configured() {
		return cerr.ServiceUnavailable(fmt.Errorf("%s: preview issuance is not configured", op))
	}

	workspace, err := pointLinkIssuanceWorkspace(ctx, IssuePointLinkInput{
		Auth: auth, PointID: pointID, ExpectedActivationRevision: expectedRevision, IdempotencyKey: "preview-eval",
	})
	if err != nil {
		return err
	}

	return uc.evaluatePointPublicationCommercial(ctx, workspace, pointID, expectedRevision)
}
