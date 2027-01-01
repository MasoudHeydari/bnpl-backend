package merchantparticipationuc

import (
	"context"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ResumeAfterConsent advances an exact application from existing immutable
// consent evidence. Sources are composed only by the durable worker and fence
// every mutation against the claimed work and exact Application. There is no
// request session, synthetic permission, new consent or link publication.
func (u *OnboardingWizardReader) ResumeAfterConsent(
	ctx context.Context,
	sources OnboardingAdvanceSources,
	owner model.ExternalMerchantID,
	draftID model.MerchantOnboardingDraftID,
	masterConsent model.MerchantOnboardingConsent,
	attempt uuid.UUID,
) (string, error) {
	if owner.IsZero() || draftID.IsZero() || attempt == uuid.Nil ||
		masterConsent.CommandID == uuid.Nil || masterConsent.Actor.IsZero() ||
		masterConsent.Tenant.IsZero() || masterConsent.Context.IsZero() || masterConsent.MerchantProfileID.IsZero() {
		return "", cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	out, err := u.runApplication(
		ctx,
		sources,
		onboardingApplicationRun{
			owner: owner, draft: draftID, attempt: attempt,
			actor:  onboardingCommandActor{SubjectID: masterConsent.Actor, Tenant: masterConsent.Tenant, Context: masterConsent.Context},
			master: &masterConsent,
		},
	)
	return out.WaitingFor, err
}
