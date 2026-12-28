package merchantparticipationuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// AdminListOnboardingInput filters the local application queue. Status is a
// projection of the durable draft/Point state, not an operator decision.
type AdminListOnboardingInput struct {
	MerchantID *model.ExternalMerchantID
	Stage      string
	Status     string
	Page       pagination.KeysetRequest
}

type AdminOnboardingApplication struct {
	MerchantID model.ExternalMerchantID
	DraftID    model.MerchantOnboardingDraftID
	CreatedAt  time.Time
	Status     string
	Wizard     OnboardingWizardStatus
}

type AdminListOnboardingOutput struct {
	Applications []AdminOnboardingApplication
	Keyset       pagination.KeysetMeta
}

// AdminListApplications uses the same stage and document permission projection
// as the exact read. Filtering scans a bounded keyset page (not all Merchants);
// a short or empty filtered page may carry a next cursor for further results.
func (u *OnboardingWizardReader) AdminListApplications(ctx context.Context, auth permission.AuthContext, in AdminListOnboardingInput,
	read func(context.Context, repo.Conn, repo.OnboardingWizardListFilter, pagination.KeysetRequest, time.Time) ([]repo.OnboardingWizardListCandidate, error),
) (AdminListOnboardingOutput, error) {
	const op = "merchantparticipationuc.OnboardingWizardReader.AdminListApplications"
	if auth.SubjectID.IsZero() {
		return AdminListOnboardingOutput{}, cerr.Unauthorized(fmt.Errorf("%s: authenticated operator required", op))
	}
	if auth.TenantID.IsZero() || auth.ContextID.IsZero() || !auth.HasAnyPermission(permission.MerchantParticipationsReadAny) {
		return AdminListOnboardingOutput{}, cerr.Forbidden(fmt.Errorf("%s: scoped application read permission required", op))
	}
	if read == nil {
		return AdminListOnboardingOutput{}, cerr.ServiceUnavailable(fmt.Errorf("%s: application list source is required", op))
	}
	if in.MerchantID != nil && in.MerchantID.IsZero() {
		return AdminListOnboardingOutput{}, cerr.InvalidArgument(model.ErrInvalidOnboardingDraft)
	}
	if !validOnboardingStageFilter(in.Stage) {
		return AdminListOnboardingOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: invalid stage filter", op))
	}
	filter := repo.OnboardingWizardListFilter{MerchantID: in.MerchantID}
	switch in.Status {
	case "":
	case "draft":
		sealed := false
		filter.Sealed = &sealed
	case "submitted", "complete", "blocked", "review_required", "retryable", "rejected", "retry_approved":
		sealed := true
		filter.Sealed = &sealed
	default:
		return AdminListOnboardingOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: invalid status filter", op))
	}
	page := in.Page
	page.Normalize()
	if err := page.Validate(); err != nil || page.AfterDueAt != "" {
		return AdminListOnboardingOutput{}, cerr.InvalidArgument(pagination.ErrInvalidKeyset)
	}
	at := u.clk.Now().UTC()
	var rows []repo.OnboardingWizardListCandidate
	err := u.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		var readErr error
		rows, readErr = read(ctx, conn, filter, page, at)
		return readErr
	})
	if err != nil {
		return AdminListOnboardingOutput{}, fmt.Errorf("%s: load application queue: %w", op, err)
	}
	out := AdminListOnboardingOutput{Applications: []AdminOnboardingApplication{}, Keyset: pagination.KeysetMeta{PaginationType: "keyset", Limit: page.Limit, HasNext: len(rows) > page.Limit}}
	if out.Keyset.HasNext {
		rows = rows[:page.Limit]
	}
	for _, row := range rows {
		if row.Snapshot.Draft == nil || row.Snapshot.Draft.ID != row.DraftID || row.MerchantID.IsZero() || row.CreatedAt.IsZero() {
			return AdminListOnboardingOutput{}, cerr.InternalError(fmt.Errorf("%s: corrupt application projection", op))
		}
		wizard := projectAdminOnboarding(row.Snapshot, at, auth)
		status := onboardingApplicationStatus(wizard)
		if (in.Stage != "" && wizard.CurrentStage != in.Stage) || (in.Status != "" && in.Status != status) {
			continue
		}
		out.Applications = append(out.Applications, AdminOnboardingApplication{MerchantID: row.MerchantID, DraftID: row.DraftID, CreatedAt: row.CreatedAt, Status: status, Wizard: wizard})
	}
	if out.Keyset.HasNext && len(rows) > 0 {
		last := rows[len(rows)-1]
		id, stamp := last.DraftID.String(), last.CreatedAt.UTC().Format(time.RFC3339Nano)
		out.Keyset.NextAfterID = &id
		out.Keyset.NextAfterCreatedAt = &stamp
	}
	return out, nil
}

func onboardingApplicationStatus(wizard OnboardingWizardStatus) string {
	if wizard.Review != nil {
		switch wizard.Review.Status {
		case model.RequiredOnboardingReviewStatus, model.RetryableOnboardingReviewStatus, model.RejectedOnboardingReviewStatus, model.ApprovedRetryOnboardingReviewStatus:
			return string(wizard.Review.Status)
		}
	}
	if wizard.Draft != nil && !wizard.Draft.Sealed {
		return "draft"
	}
	if wizard.CurrentStage == "merchant_profile_blocked" || wizard.CurrentStage == "acceptance_point_blocked" {
		return "blocked"
	}
	if wizard.OnboardingComplete {
		return "complete"
	}
	return "submitted"
}

func validOnboardingStageFilter(stage string) bool {
	switch stage {
	case "", "select_sales_channel", "seal_draft", "profile_pending", "merchant_profile_blocked", "master_issuance_pending", "master_acceptance", "master_activation_pending", "acceptance_point_pending", "acceptance_point_blocked", "eligibility_pending", "annex_issuance_pending", "annex_acceptance", "annex_activation_pending", "point_activation_pending", "payment_link_pending", "onboarding_complete":
		return true
	default:
		return false
	}
}
