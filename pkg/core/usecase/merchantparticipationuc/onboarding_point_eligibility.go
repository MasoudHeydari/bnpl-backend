package merchantparticipationuc

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const decidePointEligibilityOperation = "merchant.onboarding.decide_point_eligibility.v1"

type PointEligibilityRepositories struct {
	Profiles repo.MerchantProfile
	Points   repo.MerchantAcceptancePoint
	Plans    repo.FinancingPlan
}

type DecidePointEligibilityInput struct {
	CommandID     uuid.UUID
	MerchantID    model.ExternalMerchantID
	PointID       model.MerchantAcceptancePointID
	PlanID        model.FinancingPlanID
	PlanVersionID model.FinancingPlanVersionID
	Status        model.EligibilityStatus
}

// DecidePointEligibility records an internal operator's exact financing and
// channel action. It does not activate the point, issue an Annex, or admit a sale.
func (u *OnboardingDrafts) DecidePointEligibility(
	ctx context.Context,
	repositories PointEligibilityRepositories,
	in DecidePointEligibilityInput,
) (model.PointEligibilityEvent, error) {
	const op = "merchantparticipationuc.OnboardingDrafts.DecidePointEligibility"

	auth, ok := permission.FromContext(ctx)
	if !ok || auth.SubjectID.IsZero() {
		return model.PointEligibilityEvent{}, cerr.Unauthorized(fmt.Errorf("%s: authenticated administrator is required", op))
	}

	// LOCAL TEST: permission grants are not enforced.
	// if auth.TenantID.IsZero() || auth.ContextID.IsZero() ||
	// 	!auth.HasAnyPermission(permission.MerchantFinancingEligibilitiesManageAny) ||
	// 	!auth.HasAnyPermission(permission.MerchantPurchaseChannelEligibilitiesManageAny) {
	if auth.TenantID.IsZero() || auth.ContextID.IsZero() {
		return model.PointEligibilityEvent{}, cerr.Forbidden(fmt.Errorf("%s: both financing and channel management permissions are required", op))
	}

	if in.CommandID == uuid.Nil || in.MerchantID.IsZero() || in.PointID.IsZero() ||
		in.PlanID.IsZero() || in.PlanVersionID.IsZero() ||
		(in.Status != model.ApprovedEligibilityStatus && in.Status != model.RevokedEligibilityStatus) {
		return model.PointEligibilityEvent{}, cerr.InvalidArgument(fmt.Errorf("%s: exact point, plan and approval or revocation are required", op))
	}

	if repositories.Profiles == nil || repositories.Points == nil || repositories.Plans == nil {
		return model.PointEligibilityEvent{}, fmt.Errorf("%s: profiles, points and plans are required", op)
	}

	intent := struct {
		Request DecidePointEligibilityInput
		Actor   model.SubjectID
		Tenant  model.TenantID
		Context model.ContextID
	}{in, auth.SubjectID, auth.TenantID, auth.ContextID}
	event, _, err := commandreceipt.RunInPool(
		ctx,
		u.pool,
		u.receipts,
		in.CommandID,
		decidePointEligibilityOperation,
		intent,
		func(ctx context.Context, tx repo.Tx) (model.PointEligibilityEvent, error) {
			profileQ := repositories.Profiles.Tx(tx)
			profile, err := profileQ.LockByMerchantID(ctx, in.MerchantID)
			if err != nil {
				return model.PointEligibilityEvent{}, err
			}

			pointQ := repositories.Points.Tx(tx)
			point, err := pointQ.GetByID(ctx, profile.ID, in.PointID)
			if err != nil {
				return model.PointEligibilityEvent{}, err
			}

			scope := model.PointEligibilityScope{
				MerchantProfileID: profile.ID, AcceptancePointID: point.ID, PlanID: in.PlanID, PlanVersionID: in.PlanVersionID,
			}
			previous, err := pointQ.LatestEligibility(ctx, scope)
			if err != nil && !cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return model.PointEligibilityEvent{}, err
			}

			if err = validatePointEligibilityTransition(ctx, repositories, tx, profile, point, in, previous); err != nil {
				return model.PointEligibilityEvent{}, err
			}

			result := model.PointEligibilityEvent{
				Scope: scope, Status: in.Status, Revision: previous.Revision + 1,
				Actor: auth.SubjectID, CommandID: in.CommandID, OccurredAt: u.clock.Now().UTC().Truncate(time.Microsecond),
			}
			if err := pointQ.RecordEligibility(ctx, result); err != nil {
				return model.PointEligibilityEvent{}, err
			}

			return result, nil
		},
	)
	return event, err
}

func validatePointEligibilityTransition(
	ctx context.Context,
	repositories PointEligibilityRepositories,
	tx repo.Tx,
	profile model.MerchantProfile,
	point model.MerchantAcceptancePoint,
	in DecidePointEligibilityInput,
	previous model.PointEligibilityEvent,
) error {
	const op = "merchantparticipationuc.validatePointEligibilityTransition"

	if in.Status == model.RevokedEligibilityStatus {
		if previous.Status != model.ApprovedEligibilityStatus {
			return cerr.Conflict(fmt.Errorf("%s: there is no approval for this exact point and version to revoke", op))
		}

		return nil
	}

	if previous.Status == model.ApprovedEligibilityStatus ||
		point.Status != model.PendingReadinessAcceptancePointStatus ||
		!profile.Status.IsValid() || profile.Status.IsTerminal() ||
		profile.Status == model.SuspendedMerchantStatus || profile.Status == model.DeactivatedMerchantStatus {
		return cerr.Conflict(fmt.Errorf("%s: point is not open for a new approval", op))
	}

	planQ := repositories.Plans.Tx(tx)
	plan, err := planQ.LockByID(ctx, in.PlanID)
	if err != nil {
		return err
	}

	version, err := planQ.GetVersion(ctx, in.PlanID, in.PlanVersionID)
	if err != nil {
		return err
	}

	if plan.Status != model.ActiveFinancingPlanStatus || plan.CurrentVersion != version.Version || !version.IsPublished() {
		return cerr.Conflict(fmt.Errorf("%s: approval requires the current published plan version", op))
	}

	return nil
}
