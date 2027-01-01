package merchantparticipationuc

import (
	"context"
	"errors"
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
	onboardingReviewOutcomeOperation  = "merchant.onboarding.review.outcome.v1"
	onboardingReviewDecisionOperation = "merchant.onboarding.review.decision.v1"
)

// OnboardingReviewSources uses the same durable wizard projection under the
// Merchant lock. Neither review nor error recording calls a remote provider.
type OnboardingReviewSources struct {
	Profiles         repo.MerchantProfile
	ReadSnapshot     func(context.Context, repo.Tx, model.ExternalMerchantID, time.Time, model.MerchantOnboardingDraftID) (repo.OnboardingWizardSnapshot, error)
	ScheduleDecision func(context.Context, repo.Tx, model.OnboardingApplicationReview, repo.OnboardingWizardSnapshot) error
}

type ReviewOnboardingApplicationInput struct {
	CommandID        uuid.UUID
	MerchantID       model.ExternalMerchantID
	DraftID          model.MerchantOnboardingDraftID
	ExpectedRevision int64
	Action           string
	Reason           string
}

// ReviewApplication approves retrying the usual prerequisite checks, rejects
// only the exact application, or explicitly marks an exception for retry. It
// never activates an agreement, signs on behalf of a merchant, grants credit,
// changes a Point's lifecycle, or changes any existing financial obligation.
func (u *OnboardingDrafts) ReviewApplication(ctx context.Context, sources OnboardingReviewSources, in ReviewOnboardingApplicationInput) (model.OnboardingApplicationReview, error) {
	const op = "merchantparticipationuc.OnboardingDrafts.ReviewApplication"
	auth, _ := permission.FromContext(ctx)
	if auth.SubjectID.IsZero() {
		return model.OnboardingApplicationReview{}, cerr.Unauthorized(fmt.Errorf("%s: administrator identity required", op))
	}
	if auth.TenantID.IsZero() || auth.ContextID.IsZero() || !auth.HasAnyPermission(permission.MerchantParticipationsManageAny) {
		return model.OnboardingApplicationReview{}, cerr.Forbidden(fmt.Errorf("%s: scoped application management required", op))
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if in.CommandID == uuid.Nil || in.MerchantID.IsZero() || in.DraftID.IsZero() || in.ExpectedRevision < 1 || in.Reason == "" || utf8.RuneCountInString(in.Reason) > 500 {
		return model.OnboardingApplicationReview{}, cerr.InvalidArgument(model.ErrInvalidOnboardingReview)
	}
	if sources.Profiles == nil || sources.ReadSnapshot == nil || sources.ScheduleDecision == nil {
		return model.OnboardingApplicationReview{}, cerr.ServiceUnavailable(fmt.Errorf("%s: review sources are unavailable", op))
	}
	to := model.ApprovedRetryOnboardingReviewStatus
	code := "RETRY_APPROVED"
	switch in.Action {
	case "approve":
		code = "REVIEW_APPROVED"
	case "retry":
	case "reject":
		to = model.RejectedOnboardingReviewStatus
		code = "APPLICATION_REJECTED"
	default:
		return model.OnboardingApplicationReview{}, cerr.InvalidArgument(model.ErrInvalidOnboardingReview)
	}
	intent := struct {
		Input   ReviewOnboardingApplicationInput
		Actor   model.SubjectID
		Tenant  model.TenantID
		Context model.ContextID
	}{in, auth.SubjectID, auth.TenantID, auth.ContextID}
	out, _, err := commandreceipt.RunInPool(
		ctx,
		u.pool,
		u.receipts,
		in.CommandID,
		onboardingReviewDecisionOperation,
		intent,
		func(ctx context.Context, tx repo.Tx) (model.OnboardingApplicationReview, error) {
			facts, prior, err := u.lockApplicationReview(ctx, tx, sources, in.MerchantID, in.DraftID)
			if err != nil {
				return model.OnboardingApplicationReview{}, err
			}
			local := projectOnboardingWizard(facts, u.clock.Now().UTC())
			if prior.Revision != in.ExpectedRevision || (to == model.RejectedOnboardingReviewStatus && local.CurrentStage != prior.Stage) || local.OnboardingComplete || !prior.Status.AllowsTransition(to, model.AdminDecisionActorType) {
				return model.OnboardingApplicationReview{}, cerr.Conflict(model.ErrInvalidOnboardingReview)
			}
			event := model.OnboardingApplicationReview{DraftID: in.DraftID, MerchantID: in.MerchantID, Revision: prior.Revision + 1, Stage: prior.Stage, Status: to, ReasonCode: code, Reason: in.Reason, ActorType: model.AdminDecisionActorType, Actor: auth.SubjectID, Tenant: auth.TenantID, Context: auth.ContextID, CommandID: in.CommandID, OccurredAt: u.clock.Now().UTC().Truncate(time.Microsecond)}
			if err := u.recordApplicationReviewDecision(ctx, tx, &event, prior); err != nil {
				return model.OnboardingApplicationReview{}, err
			}

			draftsQ := u.drafts.Tx(tx)
			if err := draftsQ.AppendReview(ctx, event); err != nil {
				return model.OnboardingApplicationReview{}, err
			}
			if err := sources.ScheduleDecision(ctx, tx, event, facts); err != nil {
				return model.OnboardingApplicationReview{}, err
			}
			return event, nil
		},
	)
	return out, err
}

// RequireApplicationAdvance executes under the caller's exact Merchant lock in
// each automatic stage mutation. Operator review/rejection is therefore ordered
// against that write, not just against a stale preflight read.
func (u *OnboardingDrafts) RequireApplicationAdvance(ctx context.Context, tx repo.Tx, owner model.ExternalMerchantID, id model.MerchantOnboardingDraftID) error {
	draftsQ := u.drafts.Tx(tx)
	draft, err := draftsQ.GetByID(ctx, owner, id)
	if err != nil {
		return err
	}
	if draft.SealedAt == nil || draft.ExternalMerchant != owner || draft.ID != id {
		return cerr.Conflict(model.ErrInvalidOnboardingReview)
	}
	review, err := draftsQ.LatestReview(ctx, owner, id)
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if review.Status.BlocksAdvance() {
		return cerr.Conflict(model.ErrInvalidOnboardingReview)
	}
	return nil
}

// RecordAdvanceOutcome stores only classified public error codes, never raw
// provider/SQL diagnostics. A stale failure cannot overwrite a completed stage
// or an operator decision. Success resolves an outstanding retry record for
// the same stage, while individual command receipts retain the actual result.
type onboardingOutcomeReceipt struct {
	Event *model.OnboardingApplicationReview
}

func (u *OnboardingDrafts) RecordAdvanceOutcome(ctx context.Context, sources OnboardingReviewSources, attempt uuid.UUID, id model.MerchantOnboardingDraftID, stage string, cause error) error {
	const op = "merchantparticipationuc.OnboardingDrafts.RecordAdvanceOutcome"
	auth, _ := permission.FromContext(ctx)
	owner, err := wizardMerchantFromAuth(ctx, op, auth, permission.MerchantParticipationsSubmitMerchant)
	if err != nil {
		return err
	}
	if auth.TenantID.IsZero() || auth.ContextID.IsZero() {
		return cerr.Forbidden(fmt.Errorf("%s: scoped identity required", op))
	}
	return u.recordAdvanceOutcome(ctx, sources, attempt, id, stage, cause, owner,
		onboardingCommandActor{SubjectID: auth.SubjectID, Tenant: auth.TenantID, Context: auth.ContextID}, nil)
}

// RecordContinuationOutcome records a system attempt without a synthetic
// user context, using the durable consent actor and a current worker fence.
func (u *OnboardingDrafts) RecordContinuationOutcome(
	ctx context.Context, sources OnboardingReviewSources, attempt uuid.UUID, id model.MerchantOnboardingDraftID,
	stage string, cause error, owner model.ExternalMerchantID, consent model.MerchantOnboardingConsent, fence repo.OnboardingApplicationFence,
) error {
	if fence == nil || owner.IsZero() || consent.CommandID == uuid.Nil || consent.Actor.IsZero() ||
		consent.Tenant.IsZero() || consent.Context.IsZero() {
		return cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	return u.recordAdvanceOutcome(ctx, sources, attempt, id, stage, cause, owner,
		onboardingCommandActor{SubjectID: consent.Actor, Tenant: consent.Tenant, Context: consent.Context}, fence)
}

func (u *OnboardingDrafts) recordAdvanceOutcome(
	ctx context.Context, sources OnboardingReviewSources, attempt uuid.UUID, id model.MerchantOnboardingDraftID,
	stage string, cause error, owner model.ExternalMerchantID, auth onboardingCommandActor, fence repo.OnboardingApplicationFence,
) error {
	const op = "merchantparticipationuc.OnboardingDrafts.recordAdvanceOutcome"
	if attempt == uuid.Nil || id.IsZero() || stage == "" || !validOnboardingStageFilter(stage) {
		return cerr.InvalidArgument(model.ErrInvalidOnboardingReview)
	}
	if sources.Profiles == nil || sources.ReadSnapshot == nil {
		return cerr.ServiceUnavailable(fmt.Errorf("%s: review sources are unavailable", op))
	}
	to, code := onboardingOutcomeClassification(cause)
	commandID := uuid.NewSHA1(attempt, []byte(stage+":"+string(to)))
	intent := struct {
		Owner   model.ExternalMerchantID
		Draft   model.MerchantOnboardingDraftID
		Stage   string
		Status  model.OnboardingReviewStatus
		Code    string
		Actor   model.SubjectID
		Tenant  model.TenantID
		Context model.ContextID
	}{owner, id, stage, to, code, auth.SubjectID, auth.Tenant, auth.Context}
	_, _, err := commandreceipt.RunInPool(ctx, u.pool, u.receipts, commandID, onboardingReviewOutcomeOperation, intent, func(ctx context.Context, tx repo.Tx) (onboardingOutcomeReceipt, error) {
		facts, prior, err := u.lockApplicationReview(ctx, tx, sources, owner, id)
		if err != nil {
			return onboardingOutcomeReceipt{}, err
		}
		if fence != nil {
			if err := fence(ctx, tx); err != nil {
				return onboardingOutcomeReceipt{}, err
			}
		}

		current := projectOnboardingWizard(facts, u.clock.Now().UTC())
		if !prior.Status.AllowsTransition(to, model.SystemDecisionActorType) {
			return onboardingOutcomeReceipt{}, nil
		}
		if cause == nil {
			if prior.Stage != stage || current.CurrentStage == stage {
				return onboardingOutcomeReceipt{}, nil
			}
		} else if current.CurrentStage != stage {
			return onboardingOutcomeReceipt{}, nil
		}
		event := model.OnboardingApplicationReview{DraftID: id, MerchantID: owner, Revision: prior.Revision + 1, Stage: stage, Status: to, ReasonCode: code, ActorType: model.SystemDecisionActorType, Actor: auth.SubjectID, Tenant: auth.Tenant, Context: auth.Context, CommandID: commandID, OccurredAt: u.clock.Now().UTC().Truncate(time.Microsecond)}
		if err := u.recordApplicationReviewDecision(ctx, tx, &event, prior); err != nil {
			return onboardingOutcomeReceipt{}, err
		}

		draftsQ := u.drafts.Tx(tx)
		if err := draftsQ.AppendReview(ctx, event); err != nil {
			return onboardingOutcomeReceipt{}, err
		}
		return onboardingOutcomeReceipt{Event: &event}, nil
	})
	return err
}

func (u *OnboardingDrafts) lockApplicationReview(ctx context.Context, tx repo.Tx, sources OnboardingReviewSources, owner model.ExternalMerchantID, id model.MerchantOnboardingDraftID) (repo.OnboardingWizardSnapshot, model.OnboardingApplicationReview, error) {
	profilesQ := sources.Profiles.Tx(tx)
	profile, err := profilesQ.LockByMerchantID(ctx, owner)
	if err != nil {
		return repo.OnboardingWizardSnapshot{}, model.OnboardingApplicationReview{}, err
	}
	if profile.ExternalMerchantID != owner || profile.ID.IsZero() {
		return repo.OnboardingWizardSnapshot{}, model.OnboardingApplicationReview{}, cerr.ResourceNotFound(model.ErrInvalidOnboardingReview)
	}
	draftsQ := u.drafts.Tx(tx)
	draft, err := draftsQ.GetByID(ctx, owner, id)
	if err != nil {
		return repo.OnboardingWizardSnapshot{}, model.OnboardingApplicationReview{}, err
	}
	if draft.SealedAt == nil || draft.ID != id || draft.ExternalMerchant != owner {
		return repo.OnboardingWizardSnapshot{}, model.OnboardingApplicationReview{}, cerr.Conflict(model.ErrInvalidOnboardingReview)
	}
	facts, err := sources.ReadSnapshot(ctx, tx, owner, u.clock.Now().UTC(), id)
	if err != nil {
		return repo.OnboardingWizardSnapshot{}, model.OnboardingApplicationReview{}, err
	}
	if facts.Draft == nil || facts.Draft.ID != id || facts.Profile == nil || facts.Profile.ID != profile.ID {
		return repo.OnboardingWizardSnapshot{}, model.OnboardingApplicationReview{}, cerr.Conflict(model.ErrInvalidOnboardingReview)
	}
	var prior model.OnboardingApplicationReview
	if facts.Review != nil {
		prior = *facts.Review
	}
	return facts, prior, nil
}

func onboardingOutcomeClassification(cause error) (model.OnboardingReviewStatus, string) {
	if cause == nil {
		return model.ResolvedOnboardingReviewStatus, "STAGE_COMPLETED"
	}
	// Preserve interruption and adapter-proven concurrency semantics even
	// when wrapped or joined with another application error. The scheduler
	// will retry under its current durable claim and revalidate the authority.
	if errors.Is(cause, context.DeadlineExceeded) || errors.Is(cause, context.Canceled) {
		return model.RetryableOnboardingReviewStatus, "ATTEMPT_INTERRUPTED"
	}

	if cerr.IsRetryableConflict(cause) {
		return model.RetryableOnboardingReviewStatus, string(cerr.CodeConflict)
	}

	var appErr *cerr.Error
	if errors.As(cause, &appErr) {
		switch appErr.Code {
		case cerr.CodeServiceUnavailable, cerr.CodeExternalServiceUnavailable, cerr.CodePDFRendererUnavailable, cerr.CodeIdempotencyConflict, cerr.CodeTooManyRequests, cerr.CodeInternalError:
			return model.RetryableOnboardingReviewStatus, string(appErr.Code)
		case cerr.CodeUnauthorized, cerr.CodeForbidden:
			return model.RequiredOnboardingReviewStatus, string(appErr.Code)
		default:
			return model.RequiredOnboardingReviewStatus, string(appErr.Code)
		}
	}
	return model.RequiredOnboardingReviewStatus, "INTERNAL_ERROR"
}
