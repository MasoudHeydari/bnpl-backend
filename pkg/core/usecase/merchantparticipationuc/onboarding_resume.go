package merchantparticipationuc

import (
	"context"
	"errors"
	"fmt"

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
	const op = "merchantparticipationuc.OnboardingWizardReader.ResumeAfterConsent"

	if owner.IsZero() || draftID.IsZero() || attempt == uuid.Nil ||
		masterConsent.CommandID == uuid.Nil || masterConsent.Actor.IsZero() ||
		masterConsent.Tenant.IsZero() || masterConsent.Context.IsZero() || masterConsent.MerchantProfileID.IsZero() {
		return "", cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	if sources.SelectPlans == nil || sources.EnsureMaster == nil || sources.ActivateMaster == nil ||
		sources.BindPoint == nil || sources.EnsureAnnex == nil || sources.ActivateAnnex == nil ||
		sources.ActivatePoint == nil || sources.RecordOutcome == nil {
		return "", cerr.ServiceUnavailable(fmt.Errorf("%s: continuation sources are unavailable", op))
	}

	actor := onboardingCommandActor{SubjectID: masterConsent.Actor, Tenant: masterConsent.Tenant, Context: masterConsent.Context}
	previous := ""
	for range 10 {
		at := u.clk.Now().UTC()
		facts, err := u.readApplication(ctx, owner, draftID, at)
		if err != nil {
			return "", err
		}

		if facts.Draft == nil || !facts.Draft.Sealed || facts.Profile == nil ||
			facts.Profile.ID != masterConsent.MerchantProfileID || facts.Master == nil ||
			facts.Master.ID != masterConsent.Agreement.ID {
			// The old consent cannot authorize a replacement Master.
			return "new_master_consent", nil
		}

		if err := u.applyAnnexTerms(ctx, owner, &facts, at); err != nil {
			return "", err
		}

		if facts.Review != nil && facts.Review.Status.BlocksAdvance() {
			return "review_required", nil
		}

		status := projectOnboardingWizard(facts, at)
		if facts.Review != nil &&
			(facts.Review.Status == model.RetryableOnboardingReviewStatus || facts.Review.Status == model.ApprovedRetryOnboardingReviewStatus) &&
			facts.Review.Stage != status.CurrentStage {
			if err := sources.RecordOutcome(ctx, attempt, draftID, facts.Review.Stage, nil); err != nil {
				return "", err
			}

			continue
		}

		if status.CurrentStage == previous {
			return "", cerr.Conflict(fmt.Errorf("%s: stage did not advance", op))
		}

		var wait string
		if status.CurrentStage == "eligibility_pending" {
			selected, selectErr := sources.SelectPlans(ctx, draftID, attempt, nil)
			err = selectErr
			if err == nil {
				wait = onboardingPlanWait(selected)
			}
		} else {
			wait, err = runOnboardingStage(ctx, sources, owner, actor, nil, status)
		}

		if err != nil {
			auditErr := sources.RecordOutcome(ctx, attempt, draftID, status.CurrentStage, err)
			return status.CurrentStage, errors.Join(err, auditErr)
		}

		if wait != "" {
			return wait, nil
		}

		previous = status.CurrentStage
	}

	return "", cerr.InternalError(fmt.Errorf("%s: application stage limit exceeded", op))
}
