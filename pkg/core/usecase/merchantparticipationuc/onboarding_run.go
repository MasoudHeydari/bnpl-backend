package merchantparticipationuc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

// onboardingApplicationRun carries either the verified HTTP actor or the
// retained Master consent for an exact Application. The public entrypoints
// independently validate those authorities before constructing this input.
type onboardingApplicationRun struct {
	owner   model.ExternalMerchantID
	draft   model.MerchantOnboardingDraftID
	attempt uuid.UUID
	actor   onboardingCommandActor
	auth    *permission.AuthContext
	master  *model.MerchantOnboardingConsent
}

// runApplication is the shared deterministic stage loop. Actual financial,
// legal and commercial mutations remain with the separately authorized sources.
func (u *OnboardingWizardReader) runApplication(
	ctx context.Context,
	sources OnboardingAdvanceSources,
	in onboardingApplicationRun,
) (OnboardingAdvanceOutput, error) {
	const op = "merchantparticipationuc.OnboardingWizardReader.runApplication"

	out := OnboardingAdvanceOutput{PerformedStages: []string{}}
	if (in.auth == nil) == (in.master == nil) {
		return out, cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	if sources.SelectPlans == nil || in.auth != nil && sources.EnsureMaster == nil || sources.ActivateMaster == nil ||
		sources.BindPoint == nil || sources.EnsureAnnex == nil || sources.ActivateAnnex == nil ||
		sources.ActivatePoint == nil || sources.RecordOutcome == nil {
		return out, cerr.ServiceUnavailable(fmt.Errorf("%s: required application steps are unavailable", op))
	}

	previous := ""
	for range 10 {
		at := u.clk.Now().UTC()
		facts, err := u.readApplication(ctx, in.owner, in.draft, at)
		if err != nil {
			return out, err
		}

		if in.master != nil {
			if facts.Draft == nil || !facts.Draft.Sealed || facts.Profile == nil ||
				facts.Profile.ID != in.master.MerchantProfileID || facts.Master == nil ||
				facts.Master.ID != in.master.Agreement.ID {
				// Retained consent cannot authorize a replacement Master.
				out.WaitingFor = "new_master_consent"
				return out, nil
			}

			// A durable review hold/rejection stops the worker before any
			// remote Annex term evaluation; the HTTP read still projects status.
			if wait := onboardingReviewWait(facts.Review); wait != "" {
				out.WaitingFor = wait
				return out, nil
			}
		}

		if err := u.applyAnnexTerms(ctx, in.owner, &facts, at); err != nil {
			return out, err
		}

		status := projectOnboardingWizard(facts, at)
		retrying := facts.Review != nil &&
			(facts.Review.Status == model.RetryableOnboardingReviewStatus || facts.Review.Status == model.ApprovedRetryOnboardingReviewStatus)
		if retrying && facts.Review.Stage != status.CurrentStage {
			if err := sources.RecordOutcome(
				ctx,
				in.attempt,
				in.draft,
				facts.Review.Stage,
				nil,
			); err != nil {
				return out, err
			}

			// Re-read cleared review before any new command.
			continue
		}

		if wait := onboardingReviewWait(facts.Review); wait != "" {
			out.WaitingFor = wait
			return out, nil
		}

		if previous == status.CurrentStage {
			return out, cerr.Conflict(fmt.Errorf("%s: stage did not advance", op))
		}

		var wait string
		if status.CurrentStage == "eligibility_pending" {
			var selection OnboardingPlanSelectionOutput
			selection, err = sources.SelectPlans(ctx, in.draft, in.attempt, nil)
			out.AvailablePlans = selection.Available
			if err == nil {
				wait = onboardingPlanWait(selection)
			}
		} else if in.master != nil && status.CurrentStage == "master_issuance_pending" {
			// Retained Master consent confers no authority to issue a new
			// document, even if the projection no longer shows the old digest.
			err = cerr.Conflict(model.ErrPointTermsConsentRequired)
		} else {
			wait, err = runOnboardingStage(
				ctx,
				sources,
				in.owner,
				in.actor,
				in.auth,
				status,
			)
		}

		if err != nil {
			return u.recordRunFailure(
				ctx,
				sources,
				in,
				out,
				status.CurrentStage,
				err,
			)
		}

		if wait != "" {
			if in.master != nil && wait == "review_required" {
				// A default stage wait is not a durable operator decision.
				wait = "prerequisites"
			}
			out.WaitingFor = wait
			return out, nil
		}

		if in.auth != nil && retrying && facts.Review.Stage == status.CurrentStage {
			// The HTTP attempt records successful progress immediately. The
			// worker resolves the retry from the next durable stage snapshot.
			if err := sources.RecordOutcome(
				ctx,
				in.attempt,
				in.draft,
				status.CurrentStage,
				nil,
			); err != nil {
				return out, err
			}
		}

		out.PerformedStages = append(out.PerformedStages, status.CurrentStage)
		previous = status.CurrentStage
	}

	return out, cerr.InternalError(fmt.Errorf("%s: application stage limit exceeded", op))
}

func onboardingReviewWait(review *model.OnboardingApplicationReview) string {
	if review == nil {
		return ""
	}

	if review.Status == model.RejectedOnboardingReviewStatus {
		return "rejected"
	}

	if review.Status.BlocksAdvance() {
		return "review_required"
	}

	return ""
}

func (u *OnboardingWizardReader) recordRunFailure(
	ctx context.Context,
	sources OnboardingAdvanceSources,
	in onboardingApplicationRun,
	out OnboardingAdvanceOutput,
	stage string,
	cause error,
) (OnboardingAdvanceOutput, error) {
	const op = "merchantparticipationuc.OnboardingWizardReader.recordRunFailure"

	if in.auth != nil {
		// A cancelled HTTP response does not discard the attempt's audit.
		auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		auditErr := sources.RecordOutcome(
			auditCtx,
			in.attempt,
			in.draft,
			stage,
			cause,
		)
		return out, fmt.Errorf("%s: %s: %w", op, stage, errors.Join(cause, auditErr))
	}

	// A worker outcome remains subject to its current lease and application
	// fence. Only a persisted manual review/rejection can park the work.
	auditErr := sources.RecordOutcome(
		ctx,
		in.attempt,
		in.draft,
		stage,
		cause,
	)
	out.WaitingFor = stage
	if state, _ := onboardingOutcomeClassification(cause); auditErr == nil && state == model.RequiredOnboardingReviewStatus {
		current, readErr := u.readApplication(ctx, in.owner, in.draft, u.clk.Now().UTC())
		if readErr != nil {
			return out, errors.Join(cause, readErr)
		}
		if wait := onboardingReviewWait(current.Review); wait != "" {
			out.WaitingFor = wait
		}
	}

	return out, errors.Join(cause, auditErr)
}
