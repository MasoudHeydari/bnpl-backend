package merchantpaymentlinkuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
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

	return uc.evaluatePointPublicationCommercial(ctx, workspace, pointID, expectedRevision)
}

func (uc *UseCase) evaluatePointPublicationCommercial(
	ctx context.Context,
	workspace permission.MerchantWorkspace,
	pointID model.MerchantAcceptancePointID,
	expectedRevision int64,
) error {
	const op = "merchantpaymentlinkuc.UseCase.evaluatePointPublicationCommercial"

	var scope model.MerchantPointPaymentLinkScope
	var local agreementuc.PointLinkPublicationEvidence
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			profilesQ := uc.merchantProfile.Tx(tx)
			profile, lockErr := profilesQ.LockByMerchantID(ctx, workspace.MerchantID)
			if lockErr != nil {
				return lockErr
			}

			scope = model.MerchantPointPaymentLinkScope{
				MerchantProfileID: profile.ID, ExternalMerchantID: workspace.MerchantID, AcceptancePointID: pointID,
			}
			current, evidenceErr := lockPointIssuanceEvidence(ctx, tx, uc.pointIssuance, scope, expectedRevision)
			if evidenceErr != nil {
				return evidenceErr
			}

			local = current
			return nil
		})
	})
	if err != nil {
		return fmt.Errorf("%s: inspect current readiness: %w", op, err)
	}

	observed, err := uc.pointIssuance.ObserveProviders(ctx, scope, local.Local.Point)
	if err != nil {
		return fmt.Errorf("%s: refresh point provider facts: %w", op, err)
	}

	legal, err := uc.pointIssuance.RefreshLegal(ctx, scope, local)
	if err != nil {
		return fmt.Errorf("%s: refresh point contracting party: %w", op, err)
	}

	version, _ := observed.MerchantRevision()
	if version <= 0 || version != legal.MerchantVersion() || observed.ContractingSubject().IsZero() ||
		observed.ContractingSubject() != legal.ContractingSubject() {
		return paymentLinkCreateNotAllowedError(fmt.Errorf("%s: merchant or contracting party changed between checks", op))
	}

	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			current, lockErr := lockPointIssuanceEvidence(ctx, tx, uc.pointIssuance, scope, expectedRevision)
			if lockErr != nil {
				return lockErr
			}

			if current.Activation != local.Activation {
				return paymentLinkCreateNotAllowedError(fmt.Errorf("%s: activation evidence changed", op))
			}

			if requireErr := uc.pointIssuance.RequireLegal(ctx, tx, scope, current, legal); requireErr != nil {
				return requireErr
			}

			now := uc.clock.Now().UTC()
			return observed.ValidateCommercialPublicationFor(scope, current.Local.Point, current.Activation, now)
		})
	})
}
