package merchantparticipationuc

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	merchantPointLifecycleOperation = "merchant.onboarding.point_lifecycle.merchant.v1"
	adminPointLifecycleOperation    = "merchant.onboarding.point_lifecycle.admin.v1"
)

// PointLifecycleInput is an internal command. Merchant scope is always derived
// from verified workspace. The admin path is independently authorized.
type PointLifecycleInput struct {
	CommandID        uuid.UUID
	PointID          model.MerchantAcceptancePointID
	ExpectedRevision int64
	To               model.MerchantAcceptancePointStatus
	Reason           string
	InternalNote     string
	Auth             permission.AuthContext
	// AdminMerchant is set only by the admin transport. Its presence requires
	// management permission, never merchant-scoped permission alone.
	AdminMerchant model.ExternalMerchantID
}

// PointLifecycleOutput also serves as the durable audit receipt. A resume is
// pending readiness, not a bypass of agreement or settlement revalidation.
type PointLifecycleOutput struct {
	PointID    model.MerchantAcceptancePointID     `json:"point_id"`
	MerchantID model.ExternalMerchantID            `json:"merchant_id"`
	Revision   int64                               `json:"revision"`
	From       model.MerchantAcceptancePointStatus `json:"from"`
	To         model.MerchantAcceptancePointStatus `json:"status"`
	Actor      model.SubjectID                     `json:"actor_subject_id"`
	Tenant     model.TenantID                      `json:"tenant_id"`
	Context    model.ContextID                     `json:"context_id"`
	Reason     string                              `json:"reason"`
	DecisionID model.DecisionID                    `json:"decision_id"`
	OccurredAt time.Time                           `json:"occurred_at"`
}

// TransitionPoint changes only the exact acceptance point. Merchant voluntary
// suspension is reversible; an administrative hold requires admin review.
// Neither route can directly transition a point to active.
func (u *OnboardingDrafts) TransitionPoint(
	ctx context.Context,
	sources PointSuspensionSources,
	in PointLifecycleInput,
) (PointLifecycleOutput, error) {
	const op = "merchantparticipationuc.OnboardingDrafts.TransitionPoint"

	owner, operation, err := authorizePointLifecycle(ctx, in)
	if err != nil {
		return PointLifecycleOutput{}, err
	}

	in.Reason = strings.TrimSpace(in.Reason)
	in.InternalNote = strings.TrimSpace(in.InternalNote)
	if utf8.RuneCountInString(in.InternalNote) > 500 || (operation != adminPointLifecycleOperation && in.InternalNote != "") {
		return PointLifecycleOutput{}, cerr.InvalidArgument(model.ErrInvalidAcceptancePointTransition)
	}

	if in.CommandID == uuid.Nil || in.PointID.IsZero() || in.ExpectedRevision < 0 ||
		in.Reason == "" || utf8.RuneCountInString(in.Reason) > 500 ||
		(in.To != model.SuspendedAcceptancePointStatus && in.To != model.PendingReadinessAcceptancePointStatus && in.To != model.TerminatedAcceptancePointStatus) {
		return PointLifecycleOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: point, revision, reason and valid lifecycle action are required", op))
	}

	if sources.Profiles == nil || sources.Points == nil || sources.ScheduleResume == nil {
		return PointLifecycleOutput{}, fmt.Errorf("%s: profile and point repositories required", op)
	}

	intent := struct {
		Owner        model.ExternalMerchantID
		Point        model.MerchantAcceptancePointID
		Revision     int64
		To           model.MerchantAcceptancePointStatus
		Reason       string
		InternalNote string
		Actor        model.SubjectID
		Tenant       model.TenantID
		Context      model.ContextID
	}{owner, in.PointID, in.ExpectedRevision, in.To, in.Reason, in.InternalNote, in.Auth.SubjectID, in.Auth.TenantID, in.Auth.ContextID}
	out, _, err := commandreceipt.RunInPool(
		ctx,
		u.pool,
		u.receipts,
		in.CommandID,
		operation,
		intent,
		func(ctx context.Context, tx repo.Tx) (PointLifecycleOutput, error) {
			profilesQ := sources.Profiles.Tx(tx)
			profile, err := profilesQ.LockByMerchantID(ctx, owner)
			if err != nil {
				return PointLifecycleOutput{}, err
			}

			pointsQ := sources.Points.Tx(tx)
			point, err := pointsQ.GetByID(ctx, profile.ID, in.PointID)
			if err != nil {
				return PointLifecycleOutput{}, err
			}

			if point.LifecycleRevision != in.ExpectedRevision {
				return PointLifecycleOutput{}, cerr.Conflict(model.ErrInvalidAcceptancePointTransition)
			}

			if (in.To == model.PendingReadinessAcceptancePointStatus || in.To == model.SuspendedAcceptancePointStatus) && point.ChannelSuspended {
				return PointLifecycleOutput{}, cerr.Conflict(model.ErrAdministrativePointSuspension)
			}

			if in.To == model.SuspendedAcceptancePointStatus && !point.EverActivated {
				// Pending initial applications have their own review path.
				return PointLifecycleOutput{}, cerr.Conflict(model.ErrInvalidAcceptancePointTransition)
			}

			escalation := operation == adminPointLifecycleOperation && in.To == model.SuspendedAcceptancePointStatus &&
				point.Status == model.SuspendedAcceptancePointStatus

			if in.To == model.PendingReadinessAcceptancePointStatus {
				err = u.requirePointResumeAuthority(ctx, tx, pointsQ, profile, point, operation)
				if err != nil {
					return PointLifecycleOutput{}, err
				}
			}

			now := u.clock.Now().UTC().Truncate(time.Microsecond)
			var event model.MerchantAcceptancePointTransition
			if escalation {
				// The Point was already voluntarily suspended. A new admin
				// Decision changes the channel authority, not the Point status.
				event = model.MerchantAcceptancePointTransition{
					PointID: point.ID, MerchantProfileID: profile.ID, Revision: point.LifecycleRevision,
					From: point.Status, To: point.Status, Actor: in.Auth.SubjectID,
					CommandID: in.CommandID, OccurredAt: now,
				}
			} else {
				event, err = point.NewTransition(in.To, in.Auth.SubjectID, in.CommandID, now)
				if err != nil {
					return PointLifecycleOutput{}, cerr.Conflict(err)
				}
			}

			actorType := model.MerchantDecisionActorType
			if operation == adminPointLifecycleOperation {
				actorType = model.AdminDecisionActorType
			}

			err = u.recordPointDecision(
				ctx,
				tx,
				&event,
				actorType,
				onboardingCommandActor{SubjectID: in.Auth.SubjectID, Tenant: in.Auth.TenantID, Context: in.Auth.ContextID},
				in.Reason,
				in.InternalNote,
				nil,
			)
			if err != nil {
				return PointLifecycleOutput{}, err
			}

			if !escalation {
				err = pointsQ.RecordTransition(ctx, event)
				if err != nil {
					return PointLifecycleOutput{}, err
				}
			}

			if operation == adminPointLifecycleOperation && in.To == model.SuspendedAcceptancePointStatus {
				err = pointsQ.RecordChannelSuspension(ctx, model.PointChannelSuspension{
					DecisionID: event.DecisionID, PointID: point.ID, ProfileID: profile.ID,
					MerchantID: owner, ChannelID: point.SalesChannel.ID, PointRevision: event.Revision,
					Actor: event.Actor, Tenant: event.ActorTenant, Context: event.ActorContext,
					PublicReason: event.PublicReason, InternalNote: event.InternalNote, CreatedAt: event.OccurredAt,
				})
				if err != nil {
					return PointLifecycleOutput{}, err
				}
			}

			if in.To == model.PendingReadinessAcceptancePointStatus {
				point.Status = event.To
				point.LifecycleRevision = event.Revision
				if err := sources.ScheduleResume(ctx, tx, point, now); err != nil {
					return PointLifecycleOutput{}, err
				}
			}

			return PointLifecycleOutput{
				PointID: event.PointID, MerchantID: owner, Revision: event.Revision, From: event.From, To: event.To,
				Actor: event.Actor, Tenant: in.Auth.TenantID, Context: in.Auth.ContextID,
				Reason: in.Reason, DecisionID: event.DecisionID, OccurredAt: event.OccurredAt,
			}, nil
		},
	)
	return out, err
}

func authorizePointLifecycle(ctx context.Context, in PointLifecycleInput) (model.ExternalMerchantID, string, error) {
	const op = "merchantparticipationuc.authorizePointLifecycle"

	if in.Auth.SubjectID.IsZero() {
		return model.ExternalMerchantID{}, "", cerr.Unauthorized(fmt.Errorf("%s: authenticated subject required", op))
	}

	if in.Auth.TenantID.IsZero() || in.Auth.ContextID.IsZero() {
		return model.ExternalMerchantID{}, "", cerr.Forbidden(fmt.Errorf("%s: verified tenant and context required", op))
	}

	if !in.AdminMerchant.IsZero() {
		if !in.Auth.HasAnyPermission(permission.MerchantParticipationsManageAny) {
			return model.ExternalMerchantID{}, "", cerr.Forbidden(fmt.Errorf("%s: administrative participation permission required", op))
		}

		return in.AdminMerchant, adminPointLifecycleOperation, nil
	}

	owner, err := wizardMerchantFromAuth(ctx, op, in.Auth, permission.MerchantParticipationsSubmitMerchant)
	return owner, merchantPointLifecycleOperation, err
}

func (u *OnboardingDrafts) requirePointResumeAuthority(
	ctx context.Context,
	tx repo.Tx,
	pointsQ repo.MerchantAcceptancePointTxQueryer,
	profile model.MerchantProfile,
	point model.MerchantAcceptancePoint,
	operation string,
) error {
	const op = "merchantparticipationuc.OnboardingDrafts.requirePointResumeAuthority"

	if point.Status != model.SuspendedAcceptancePointStatus || !profile.Status.IsValid() ||
		profile.Status.IsTerminal() || profile.Status == model.SuspendedMerchantStatus || profile.Status == model.DeactivatedMerchantStatus {
		return cerr.Conflict(model.ErrInvalidAcceptancePointTransition)
	}

	if operation == adminPointLifecycleOperation {
		return nil
	}

	command, err := pointsQ.LifecycleCommand(ctx, profile.ID, point.ID, point.LifecycleRevision)
	if err != nil {
		return err
	}

	receipt, err := u.receipts.Get(ctx, tx, command)
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return cerr.Forbidden(fmt.Errorf("%s: suspension requires administrative review", op))
	}

	if err != nil {
		return err
	}

	if receipt.ID != command || receipt.Operation != merchantPointLifecycleOperation {
		return cerr.Forbidden(fmt.Errorf("%s: suspension requires administrative review", op))
	}

	return nil
}
