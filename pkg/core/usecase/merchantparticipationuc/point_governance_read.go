package merchantparticipationuc

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type PointGovernanceReadInput struct {
	Auth              permission.AuthContext
	AdminMerchant     model.ExternalMerchantID
	Point             model.MerchantAcceptancePointID
	Suspension        model.DecisionID
	BeforeGeneration  int64
	BeforeRevision    int64
	BeforeRequestedAt *time.Time
	BeforeID          uuid.UUID
	Limit             int
}

type PointGovernanceReadOutput struct {
	Point                 model.MerchantAcceptancePoint
	Suspension            *model.PointChannelSuspension
	Suspensions           []model.PointChannelSuspension
	CanRequestReview      bool
	NextBeforeGeneration  *int64
	History               []repo.PointLifecycleHistoryRow
	Reviews               []model.PointSuspensionReview
	NextBeforeRevision    *int64
	NextBeforeRequestedAt *time.Time
	NextBeforeID          *uuid.UUID
}

func authorizePointGovernanceRead(ctx context.Context, in PointGovernanceReadInput) (model.ExternalMerchantID, error) {
	const op = "merchantparticipationuc.authorizePointGovernanceRead"
	if !in.AdminMerchant.IsZero() {
		if in.Auth.SubjectID.IsZero() || in.Auth.TenantID.IsZero() || in.Auth.ContextID.IsZero() ||
			!in.Auth.HasAnyPermission(permission.MerchantParticipationsReadAny) {
			return model.ExternalMerchantID{}, cerr.Forbidden(fmt.Errorf("%s: scoped administrative participation read required", op))
		}

		return in.AdminMerchant, nil
	}

	return wizardMerchantFromAuth(ctx, op, in.Auth, permission.MerchantParticipationsReadMerchant)
}

// ReadPointGovernance exposes the exact Point, its immutable lifecycle history
// and the selected channel suspension's scoped review history. The REST
// projection redacts internal notes and admin identities for Merchant callers.
func (u *OnboardingDrafts) ReadPointGovernance(ctx context.Context, sources PointSuspensionSources, in PointGovernanceReadInput) (PointGovernanceReadOutput, error) {
	const op = "merchantparticipationuc.OnboardingDrafts.ReadPointGovernance"
	out := PointGovernanceReadOutput{History: []repo.PointLifecycleHistoryRow{}, Reviews: []model.PointSuspensionReview{}, Suspensions: []model.PointChannelSuspension{}}
	owner, err := authorizePointGovernanceRead(ctx, in)
	if err != nil {
		return out, err
	}

	if in.Point.IsZero() || in.BeforeRevision < 0 || in.BeforeGeneration < 0 || (in.BeforeRequestedAt == nil) != (in.BeforeID == uuid.Nil) {
		return out, cerr.InvalidArgument(model.ErrInvalidAcceptancePointTransition)
	}

	if sources.Profiles == nil || sources.Points == nil {
		return out, cerr.ServiceUnavailable(fmt.Errorf("%s: point sources unavailable", op))
	}

	limit := in.Limit
	if limit <= 0 {
		limit = pagination.DefaultLimit
	}
	if limit > pagination.MaxLimit {
		limit = pagination.MaxLimit
	}

	err = u.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		profilesQ := sources.Profiles.Conn(conn)
		profile, err := profilesQ.GetByMerchantID(ctx, owner)
		if err != nil {
			return err
		}

		pointsQ := sources.Points.Conn(conn)
		point, err := pointsQ.GetByID(ctx, profile.ID, in.Point)
		if err != nil {
			return err
		}
		out.Point = point
		history, err := pointsQ.ListPointLifecycle(ctx, profile.ID, point.ID, in.BeforeRevision, limit+1)
		if err != nil {
			return err
		}
		if len(history) > limit {
			history = history[:limit]
			before := history[len(history)-1].Revision
			out.NextBeforeRevision = &before
		}
		out.History = append(out.History, history...)
		holds, err := pointsQ.ListChannelSuspensions(ctx, owner, point.SalesChannel.ID, in.BeforeGeneration, limit+1)
		if err != nil {
			return err
		}
		if len(holds) > limit {
			holds = holds[:limit]
			last := holds[len(holds)-1].Generation
			out.NextBeforeGeneration = &last
		}
		out.Suspensions = append(out.Suspensions, holds...)
		var hold model.PointChannelSuspension
		if in.Suspension.IsZero() {
			hold, err = pointsQ.GetLatestChannelSuspension(ctx, owner, point.SalesChannel.ID)
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return nil
			}
		} else {
			hold, err = pointsQ.GetChannelSuspension(ctx, owner, in.Suspension)
		}
		if err != nil {
			return err
		}

		if hold.ProfileID != profile.ID || hold.ChannelID != point.SalesChannel.ID {
			return cerr.ResourceNotFound(model.ErrAdministrativePointSuspension)
		}
		out.Suspension = &hold
		if hold.ReleaseDecision == nil && hold.PointID == point.ID && in.AdminMerchant.IsZero() && in.Auth.HasAnyPermission(permission.MerchantParticipationsSubmitMerchant) {
			open, openErr := pointsQ.HasOpenSuspensionReview(ctx, hold.DecisionID)
			if openErr != nil {
				return openErr
			}
			out.CanRequestReview = !open
		}
		reviews, err := pointsQ.ListSuspensionReviews(ctx, hold.DecisionID, in.BeforeRequestedAt, in.BeforeID, limit+1)
		if err != nil {
			return err
		}
		if len(reviews) > limit {
			reviews = reviews[:limit]
			last := reviews[len(reviews)-1]
			out.NextBeforeRequestedAt = &last.RequestedAt
			out.NextBeforeID = &last.ID
		}
		out.Reviews = append(out.Reviews, reviews...)
		return nil
	})
	return out, err
}

// AdminListPointSuspensionReviews returns the existing governance queue with
// exact-identity filters and the project's stable keyset pagination.
func (u *OnboardingDrafts) AdminListPointSuspensionReviews(ctx context.Context, auth permission.AuthContext, points repo.MerchantAcceptancePoint, filter repo.PointSuspensionReviewFilter, page pagination.KeysetRequest) (pagination.KeysetPage[repo.PointSuspensionReviewRow], error) {
	const op = "merchantparticipationuc.OnboardingDrafts.AdminListPointSuspensionReviews"
	var out pagination.KeysetPage[repo.PointSuspensionReviewRow]
	if auth.SubjectID.IsZero() || auth.TenantID.IsZero() || auth.ContextID.IsZero() || !auth.HasAnyPermission(permission.MerchantParticipationsReadAny) {
		return out, cerr.Forbidden(fmt.Errorf("%s: administrative participation read required", op))
	}
	if points == nil {
		return out, cerr.ServiceUnavailable(fmt.Errorf("%s: point source unavailable", op))
	}
	switch filter.Status {
	case "", "pending", "approved", "rejected":
	default:
		return out, cerr.InvalidArgument(model.ErrInvalidAcceptancePointTransition)
	}
	page.Normalize()
	if err := page.Validate(); err != nil || page.AfterDueAt != "" {
		return out, cerr.InvalidArgument(pagination.ErrInvalidKeyset)
	}
	var rows []repo.PointSuspensionReviewRow
	err := u.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		var readErr error
		pointsQ := points.Conn(conn)
		rows, readErr = pointsQ.ListAdminSuspensionReviews(ctx, filter, page)
		return readErr
	})
	if err != nil {
		return out, err
	}
	out.Meta = pagination.KeysetMeta{PaginationType: "keyset", Limit: page.Limit, HasNext: len(rows) > page.Limit}
	if out.Meta.HasNext {
		rows = rows[:page.Limit]
		last := rows[len(rows)-1]
		id, stamp := last.ID.String(), last.RequestedAt.UTC().Format(time.RFC3339Nano)
		out.Meta.NextAfterID, out.Meta.NextAfterCreatedAt = &id, &stamp
	}
	out.Data = append([]repo.PointSuspensionReviewRow{}, rows...)
	return out, nil
}
