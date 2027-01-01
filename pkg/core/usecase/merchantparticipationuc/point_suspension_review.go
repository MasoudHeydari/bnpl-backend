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
	pointSuspensionRequestOperation = "merchant.point.suspension.review.request.v1"
	pointSuspensionResolveOperation = "merchant.point.suspension.review.resolve.v1"
)

// PointSuspensionSources keeps review governance within the existing Merchant
// profile fence. Scheduling is transaction-local, with no provider I/O.
type PointSuspensionSources struct {
	Profiles       repo.MerchantProfile
	Points         repo.MerchantAcceptancePoint
	ScheduleResume func(context.Context, repo.Tx, model.MerchantAcceptancePoint, time.Time) error
}

type RequestPointSuspensionReviewInput struct {
	CommandID            uuid.UUID
	PointID              model.MerchantAcceptancePointID
	SuspensionDecisionID model.DecisionID
	Explanation          string
	Auth                 permission.AuthContext
}

type ResolvePointSuspensionReviewInput struct {
	CommandID            uuid.UUID
	MerchantID           model.ExternalMerchantID
	PointID              model.MerchantAcceptancePointID
	SuspensionDecisionID model.DecisionID
	ReviewID             uuid.UUID
	ExpectedRevision     int64
	Resolution           model.PointSuspensionResolution
	PublicReason         string
	InternalNote         string
	Auth                 permission.AuthContext
}

// RequestPointSuspensionReview is available only to the exact owning Merchant.
func (u *OnboardingDrafts) RequestPointSuspensionReview(ctx context.Context, sources PointSuspensionSources, in RequestPointSuspensionReviewInput) (model.PointSuspensionReview, error) {
	const op = "merchantparticipationuc.OnboardingDrafts.RequestPointSuspensionReview"
	owner, err := wizardMerchantFromAuth(ctx, op, in.Auth, permission.MerchantParticipationsSubmitMerchant)
	if err != nil {
		return model.PointSuspensionReview{}, err
	}

	in.Explanation = strings.TrimSpace(in.Explanation)
	if in.CommandID == uuid.Nil || in.PointID.IsZero() || in.SuspensionDecisionID.IsZero() ||
		in.Auth.TenantID.IsZero() || in.Auth.ContextID.IsZero() || in.Explanation == "" || utf8.RuneCountInString(in.Explanation) > 500 {
		return model.PointSuspensionReview{}, cerr.InvalidArgument(model.ErrInvalidAcceptancePointTransition)
	}

	if sources.Profiles == nil || sources.Points == nil {
		return model.PointSuspensionReview{}, cerr.ServiceUnavailable(fmt.Errorf("%s: suspension sources unavailable", op))
	}

	intent := struct {
		Owner       model.ExternalMerchantID
		Point       model.MerchantAcceptancePointID
		Suspension  model.DecisionID
		Explanation string
		Actor       model.SubjectID
		Tenant      model.TenantID
		Context     model.ContextID
	}{owner, in.PointID, in.SuspensionDecisionID, in.Explanation, in.Auth.SubjectID, in.Auth.TenantID, in.Auth.ContextID}
	out, _, err := commandreceipt.RunInPool(
		ctx,
		u.pool,
		u.receipts,
		in.CommandID,
		pointSuspensionRequestOperation,
		intent,
		func(ctx context.Context, tx repo.Tx) (model.PointSuspensionReview, error) {
			profilesQ := sources.Profiles.Tx(tx)
			profile, err := profilesQ.LockByMerchantID(ctx, owner)
			if err != nil {
				return model.PointSuspensionReview{}, err
			}

			pointsQ := sources.Points.Tx(tx)
			hold, err := pointsQ.GetChannelSuspension(ctx, owner, in.SuspensionDecisionID)
			if err != nil {
				return model.PointSuspensionReview{}, err
			}

			if hold.ProfileID != profile.ID || hold.PointID != in.PointID || hold.ReleaseDecision != nil {
				return model.PointSuspensionReview{}, cerr.Conflict(model.ErrAdministrativePointSuspension)
			}

			open, err := pointsQ.HasOpenSuspensionReview(ctx, hold.DecisionID)
			if err != nil {
				return model.PointSuspensionReview{}, err
			}
			if open {
				return model.PointSuspensionReview{}, cerr.Conflict(model.ErrAdministrativePointSuspension)
			}
			review := model.PointSuspensionReview{
				ID: in.CommandID, SuspensionDecision: hold.DecisionID, Requester: in.Auth.SubjectID,
				RequesterTenant: in.Auth.TenantID, RequesterContext: in.Auth.ContextID,
				Explanation: in.Explanation, RequestedAt: u.clock.Now().UTC().Truncate(time.Microsecond),
			}
			err = pointsQ.RecordSuspensionReview(ctx, review)
			return review, err
		},
	)
	return out, err
}

// ResolvePointSuspensionReview is an independent admin decision on one open
// request. A successful review clears the exact hold and returns a nonterminal
// point to pending readiness, never directly to active.
func (u *OnboardingDrafts) ResolvePointSuspensionReview(ctx context.Context, sources PointSuspensionSources, in ResolvePointSuspensionReviewInput) (model.PointSuspensionReview, error) {
	const op = "merchantparticipationuc.OnboardingDrafts.ResolvePointSuspensionReview"
	if in.Auth.SubjectID.IsZero() || in.Auth.TenantID.IsZero() || in.Auth.ContextID.IsZero() ||
		!in.Auth.HasAnyPermission(permission.MerchantParticipationsManageAny) {
		return model.PointSuspensionReview{}, cerr.Forbidden(fmt.Errorf("%s: administrative participation permission required", op))
	}

	in.PublicReason = strings.TrimSpace(in.PublicReason)
	in.InternalNote = strings.TrimSpace(in.InternalNote)
	if in.CommandID == uuid.Nil || in.MerchantID.IsZero() || in.PointID.IsZero() || in.SuspensionDecisionID.IsZero() ||
		in.ReviewID == uuid.Nil || in.ExpectedRevision < 1 || !in.Resolution.IsValid() ||
		in.PublicReason == "" || utf8.RuneCountInString(in.PublicReason) > 500 || utf8.RuneCountInString(in.InternalNote) > 500 {
		return model.PointSuspensionReview{}, cerr.InvalidArgument(model.ErrInvalidAcceptancePointTransition)
	}

	if sources.Profiles == nil || sources.Points == nil || sources.ScheduleResume == nil {
		return model.PointSuspensionReview{}, cerr.ServiceUnavailable(fmt.Errorf("%s: suspension sources unavailable", op))
	}

	intent := struct {
		Merchant     model.ExternalMerchantID
		Point        model.MerchantAcceptancePointID
		Suspension   model.DecisionID
		Review       uuid.UUID
		Revision     int64
		Resolution   model.PointSuspensionResolution
		PublicReason string
		InternalNote string
		Actor        model.SubjectID
		Tenant       model.TenantID
		Context      model.ContextID
	}{in.MerchantID, in.PointID, in.SuspensionDecisionID, in.ReviewID, in.ExpectedRevision, in.Resolution,
		in.PublicReason, in.InternalNote, in.Auth.SubjectID, in.Auth.TenantID, in.Auth.ContextID}
	out, _, err := commandreceipt.RunInPool(
		ctx,
		u.pool,
		u.receipts,
		in.CommandID,
		pointSuspensionResolveOperation,
		intent,
		func(ctx context.Context, tx repo.Tx) (model.PointSuspensionReview, error) {
			profilesQ := sources.Profiles.Tx(tx)
			profile, err := profilesQ.LockByMerchantID(ctx, in.MerchantID)
			if err != nil {
				return model.PointSuspensionReview{}, err
			}

			pointsQ := sources.Points.Tx(tx)
			hold, err := pointsQ.GetChannelSuspension(ctx, in.MerchantID, in.SuspensionDecisionID)
			if err != nil {
				return model.PointSuspensionReview{}, err
			}

			if hold.ProfileID != profile.ID || hold.PointID != in.PointID || hold.ReleaseDecision != nil {
				return model.PointSuspensionReview{}, cerr.Conflict(model.ErrAdministrativePointSuspension)
			}

			point, err := pointsQ.GetByID(ctx, profile.ID, in.PointID)
			if err != nil {
				return model.PointSuspensionReview{}, err
			}

			if point.LifecycleRevision != in.ExpectedRevision ||
				(point.Status != model.SuspendedAcceptancePointStatus && point.Status != model.TerminatedAcceptancePointStatus) {
				return model.PointSuspensionReview{}, cerr.Conflict(model.ErrInvalidAcceptancePointTransition)
			}

			review, err := pointsQ.GetSuspensionReview(ctx, hold.DecisionID, in.ReviewID)
			if err != nil {
				return model.PointSuspensionReview{}, err
			}

			if review.ResolutionDecision != nil {
				return model.PointSuspensionReview{}, cerr.Conflict(model.ErrAdministrativePointSuspension)
			}

			now := u.clock.Now().UTC().Truncate(time.Microsecond)
			decisionID, event, err := u.recordSuspensionReviewDecision(ctx, tx, point, hold, in, now)
			if err != nil {
				return model.PointSuspensionReview{}, err
			}

			review.ResolutionDecision = &decisionID
			review.Resolution = &in.Resolution
			review.Reviewer = &in.Auth.SubjectID
			review.ReviewerTenant = &in.Auth.TenantID
			review.ReviewerContext = &in.Auth.ContextID
			review.PublicReason = &in.PublicReason
			review.InternalNote = &in.InternalNote
			review.ResolvedAt = &now
			if err := pointsQ.ResolveSuspensionReview(ctx, review); err != nil {
				return model.PointSuspensionReview{}, err
			}

			if in.Resolution == model.ApprovedPointSuspensionReview {
				if err := pointsQ.ReleaseChannelSuspension(ctx, hold.DecisionID, decisionID, now); err != nil {
					return model.PointSuspensionReview{}, err
				}

				// Termination remains terminal. Clearing the channel hold
				// permits a later legitimate application, never resurrection.
				if event != nil {
					if err := pointsQ.RecordTransition(ctx, *event); err != nil {
						return model.PointSuspensionReview{}, err
					}

					point.Status = event.To
					point.LifecycleRevision = event.Revision
					point.ChannelSuspended = false
					if err := sources.ScheduleResume(ctx, tx, point, now); err != nil {
						return model.PointSuspensionReview{}, err
					}
				}
			}

			return review, nil
		},
	)
	return out, err
}

func (u *OnboardingDrafts) recordSuspensionReviewDecision(
	ctx context.Context,
	tx repo.Tx,
	point model.MerchantAcceptancePoint,
	hold model.PointChannelSuspension,
	in ResolvePointSuspensionReviewInput,
	now time.Time,
) (model.DecisionID, *model.MerchantAcceptancePointTransition, error) {
	if in.Resolution == model.ApprovedPointSuspensionReview {
		var event model.MerchantAcceptancePointTransition
		var err error
		if point.Status == model.TerminatedAcceptancePointStatus {
			event = model.MerchantAcceptancePointTransition{
				PointID: point.ID, MerchantProfileID: point.MerchantProfileID, Revision: point.LifecycleRevision,
				From: point.Status, To: model.PendingReadinessAcceptancePointStatus,
				Actor: in.Auth.SubjectID, CommandID: in.CommandID, OccurredAt: now,
			}
		} else {
			event, err = point.NewTransition(model.PendingReadinessAcceptancePointStatus, in.Auth.SubjectID, in.CommandID, now)
			if err != nil {
				return model.DecisionID{}, nil, cerr.Conflict(err)
			}
		}

		err = u.recordPointDecision(
			ctx,
			tx,
			&event,
			model.AdminDecisionActorType,
			onboardingCommandActor{SubjectID: in.Auth.SubjectID, Tenant: in.Auth.TenantID, Context: in.Auth.ContextID},
			in.PublicReason,
			in.InternalNote,
			&hold.DecisionID,
		)
		if err != nil {
			return model.DecisionID{}, nil, err
		}

		if point.Status == model.TerminatedAcceptancePointStatus {
			return event.DecisionID, nil, nil
		}

		return event.DecisionID, &event, nil
	}

	actor := in.Auth.SubjectID.UUID()
	decisionsQ := u.decisions.Tx(tx)
	decision, err := decisionsQ.Create(
		ctx,
		model.EligibilityDecisionType,
		model.MerchantAcceptancePointDecisionTargetType,
		point.ID.UUID(),
		model.DeniedDecisionOutcome,
		[]string{"POINT_RESUMPTION_REJECTED"},
		pointLifecycleDecisionPolicyID,
		"1",
		model.IRJurisdiction,
		model.AdminDecisionActorType,
		&actor,
		&hold.DecisionID,
		nil,
		nil,
		now,
		now,
		"",
		"",
	)
	return decision.ID, nil, err
}
