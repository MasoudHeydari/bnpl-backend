package merchantparticipationuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type AdminOnboardingReviewHistoryInput struct {
	MerchantID     model.ExternalMerchantID
	DraftID        model.MerchantOnboardingDraftID
	BeforeRevision int64
	Limit          int
}

type AdminOnboardingReviewHistoryOutput struct {
	Events             []model.OnboardingApplicationReview
	NextBeforeRevision *int64
}

// AdminReviewHistory returns actual immutable audit events only to a scoped
// operator. Pagination uses the exact application revision, never another
// Merchant's events or a secret provider payload.
func (u *OnboardingDrafts) AdminReviewHistory(ctx context.Context, in AdminOnboardingReviewHistoryInput) (AdminOnboardingReviewHistoryOutput, error) {
	const op = "merchantparticipationuc.OnboardingDrafts.AdminReviewHistory"
	auth, _ := permission.FromContext(ctx)
	if auth.SubjectID.IsZero() {
		return AdminOnboardingReviewHistoryOutput{}, cerr.Unauthorized(fmt.Errorf("%s: administrator identity required", op))
	}
	if auth.TenantID.IsZero() || auth.ContextID.IsZero() || !auth.HasAnyPermission(permission.MerchantParticipationsReadAny) {
		return AdminOnboardingReviewHistoryOutput{}, cerr.Forbidden(fmt.Errorf("%s: scoped application read permission required", op))
	}
	if in.MerchantID.IsZero() || in.DraftID.IsZero() || in.BeforeRevision < 0 {
		return AdminOnboardingReviewHistoryOutput{}, cerr.InvalidArgument(model.ErrInvalidOnboardingReview)
	}
	limit := in.Limit
	if limit <= 0 {
		limit = pagination.DefaultLimit
	}
	if limit > pagination.MaxLimit {
		limit = pagination.MaxLimit
	}
	out := AdminOnboardingReviewHistoryOutput{Events: []model.OnboardingApplicationReview{}}
	err := u.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		q := u.drafts.Conn(conn)
		draft, err := q.GetByID(ctx, in.MerchantID, in.DraftID)
		if err != nil {
			return err
		}
		if draft.ID != in.DraftID || draft.ExternalMerchant != in.MerchantID {
			return cerr.ResourceNotFound(model.ErrInvalidOnboardingReview)
		}
		rows, err := q.ListReviews(ctx, in.MerchantID, in.DraftID, in.BeforeRevision, limit+1)
		if err != nil {
			return err
		}
		if len(rows) > limit {
			rows = rows[:limit]
			revision := rows[len(rows)-1].Revision
			out.NextBeforeRevision = &revision
		}
		out.Events = append(out.Events, rows...)
		return nil
	})
	return out, err
}
