package merchantparticipationuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// AdminGetApplication returns the existing locally durable wizard projection
// for an exact application, not the unrelated outlet participation workflow.
// This diagnostic read neither contacts external providers nor grants the
// operator permission to act as the merchant.
func (u *OnboardingWizardReader) AdminGetApplication(
	ctx context.Context,
	auth permission.AuthContext,
	owner model.ExternalMerchantID,
	draftID model.MerchantOnboardingDraftID,
) (OnboardingWizardStatus, error) {
	const op = "merchantparticipationuc.OnboardingWizardReader.AdminGetApplication"

	if auth.SubjectID.IsZero() {
		return OnboardingWizardStatus{}, cerr.Unauthorized(fmt.Errorf("%s: authenticated operator required", op))
	}

	if auth.TenantID.IsZero() || auth.ContextID.IsZero() || !auth.HasAnyPermission(permission.MerchantParticipationsReadAny) {
		return OnboardingWizardStatus{}, cerr.Forbidden(fmt.Errorf("%s: scoped application read permission required", op))
	}

	if owner.IsZero() || draftID.IsZero() {
		return OnboardingWizardStatus{}, cerr.InvalidArgument(model.ErrInvalidOnboardingDraft)
	}

	at := u.clk.Now().UTC()
	facts, err := u.readApplication(ctx, owner, draftID, at)
	if err != nil {
		return OnboardingWizardStatus{}, err
	}

	return projectAdminOnboarding(facts, at, auth), nil
}

func projectAdminOnboarding(facts repo.OnboardingWizardSnapshot, at time.Time, auth permission.AuthContext) OnboardingWizardStatus {
	out := projectOnboardingWizard(facts, at)
	out.AdminReview = facts.Review
	out.NextActions = []string{}
	out.AgreementDocumentsAccess = "available"
	if !auth.HasAnyPermission(permission.AgreementsReadAny) {
		out.AgreementDocumentsAccess = "restricted"
		out.Master = nil
		for i := range out.Points {
			out.Points[i].Annexes = []OnboardingWizardDocument{}
		}
	}

	return out
}
