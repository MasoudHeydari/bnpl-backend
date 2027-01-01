package merchantparticipationuc

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type PointPlanLifecycleInput struct {
	CommandID        uuid.UUID
	PointID          model.MerchantAcceptancePointID
	PlanID           model.FinancingPlanID
	ExpectedRevision int64
	Blocked          bool
	Reason           string
	Auth             permission.AuthContext
	AdminMerchant    model.ExternalMerchantID
}

type PointPlanLifecycleOutput struct {
	PointID model.MerchantAcceptancePointID
	PlanID  model.FinancingPlanID
	State   model.PointPlanControlState
}

// TransitionPointPlan changes only the caller's own control axis. Clearing a
// pause is not approval to sell: live plan, consent and financial admission
// remain separate mandatory checks and the Point security revision is unchanged.
func (u *OnboardingDrafts) TransitionPointPlan(ctx context.Context, sources PointEligibilityRepositories, in PointPlanLifecycleInput) (PointPlanLifecycleOutput, error) {
	const op = "merchantparticipationuc.OnboardingDrafts.TransitionPointPlan"
	owner, _, err := authorizePointLifecycle(ctx, PointLifecycleInput{Auth: in.Auth, AdminMerchant: in.AdminMerchant})
	if err != nil {
		return PointPlanLifecycleOutput{}, err
	}

	in.Reason = strings.TrimSpace(in.Reason)
	if in.CommandID == uuid.Nil || in.PointID.IsZero() || in.PlanID.IsZero() || in.ExpectedRevision < 0 || in.Reason == "" || utf8.RuneCountInString(in.Reason) > 500 {
		return PointPlanLifecycleOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: exact plan, reason and expected revision required", op))
	}

	if sources.Profiles == nil || sources.Points == nil {
		return PointPlanLifecycleOutput{}, fmt.Errorf("%s: profile and point repositories required", op)
	}

	axis := model.PointPlanMerchantControl
	if !in.AdminMerchant.IsZero() {
		axis = model.PointPlanAdminControl
	}

	intent := struct {
		Owner    model.ExternalMerchantID
		Point    model.MerchantAcceptancePointID
		Plan     model.FinancingPlanID
		Revision int64
		Axis     model.PointPlanControlAxis
		Blocked  bool
		Reason   string
		Actor    model.SubjectID
		Tenant   model.TenantID
		Context  model.ContextID
	}{owner, in.PointID, in.PlanID, in.ExpectedRevision, axis, in.Blocked, in.Reason, in.Auth.SubjectID, in.Auth.TenantID, in.Auth.ContextID}
	out, _, err := commandreceipt.RunInPool(ctx, u.pool, u.receipts, in.CommandID, "merchant.point.plan_control.v1", intent, func(ctx context.Context, tx repo.Tx) (PointPlanLifecycleOutput, error) {
		profileQ := sources.Profiles.Tx(tx)
		profile, err := profileQ.LockByMerchantID(ctx, owner)
		if err != nil {
			return PointPlanLifecycleOutput{}, err
		}

		pointQ := sources.Points.Tx(tx)
		point, err := pointQ.GetByID(ctx, profile.ID, in.PointID)
		if err != nil {
			return PointPlanLifecycleOutput{}, err
		}

		if profile.ExternalMerchantID != owner || point.MerchantProfileID != profile.ID || point.Status == model.TerminatedAcceptancePointStatus {
			return PointPlanLifecycleOutput{}, cerr.Conflict(model.ErrInvalidAcceptancePointTransition)
		}

		known, err := pointQ.HasPlanEligibility(ctx, profile.ID, point.ID, in.PlanID)
		if err != nil {
			return PointPlanLifecycleOutput{}, err
		}

		if !known {
			return PointPlanLifecycleOutput{}, cerr.ResourceNotFound(model.ErrPointTermsNotCovered)
		}

		state, err := pointQ.PlanControl(ctx, profile.ID, point.ID, in.PlanID)
		if err != nil {
			return PointPlanLifecycleOutput{}, err
		}

		next, err := state.WithControl(axis, in.Blocked, in.ExpectedRevision)
		if err != nil {
			return PointPlanLifecycleOutput{}, cerr.Conflict(err)
		}

		if next != state {
			event := model.PointPlanControlEvent{
				MerchantProfileID: profile.ID, PointID: point.ID, PlanID: in.PlanID, Revision: next.Revision,
				Axis: axis, Blocked: in.Blocked, Actor: in.Auth.SubjectID, Tenant: in.Auth.TenantID, Context: in.Auth.ContextID,
				Reason: in.Reason, CommandID: in.CommandID, OccurredAt: u.clock.Now().UTC(),
			}
			if err := pointQ.RecordPlanControl(ctx, event); err != nil {
				return PointPlanLifecycleOutput{}, err
			}
		}

		return PointPlanLifecycleOutput{PointID: point.ID, PlanID: in.PlanID, State: next}, nil
	})
	return out, err
}
