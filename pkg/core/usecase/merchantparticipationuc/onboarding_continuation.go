package merchantparticipationuc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// OnboardingContinuationSources are the local repositories needed to resolve
// exact retained consent and claim work. Network calls are separate from them.
type OnboardingContinuationSources struct {
	Queue      repo.OnboardingContinuation
	Agreements repo.Agreement
	Profiles   repo.MerchantProfile
	Drafts     repo.MerchantOnboardingDraft
	Points     repo.MerchantAcceptancePoint
}

// OnboardingContinuationJob owns the durable queue lifecycle and resolves
// consent-scoped work before invoking any externally authorized stage.
type OnboardingContinuationJob struct {
	pool        repo.Pool
	clk         clock.Clock
	application *OnboardingDrafts
	sources     OnboardingContinuationSources
}

func NewOnboardingContinuationJob(
	pool repo.Pool,
	clk clock.Clock,
	application *OnboardingDrafts,
	sources OnboardingContinuationSources,
) (*OnboardingContinuationJob, error) {
	const op = "merchantparticipationuc.NewOnboardingContinuationJob"

	if pool == nil || clk == nil || application == nil || sources.Queue == nil ||
		sources.Agreements == nil || sources.Profiles == nil || sources.Drafts == nil || sources.Points == nil {
		return nil, cerr.ServiceUnavailable(fmt.Errorf("%s: continuation repositories are unavailable", op))
	}

	return &OnboardingContinuationJob{pool: pool, clk: clk, application: application, sources: sources}, nil
}

const onboardingContinuationLease = 2 * time.Minute
const onboardingContinuationBatch = 16

// OnboardingContinuationWork carries the exact retained authority and lease fence.
type OnboardingContinuationWork struct {
	Owner   model.ExternalMerchantID
	Draft   model.MerchantOnboardingDraftID
	Master  model.MerchantOnboardingConsent
	Attempt uuid.UUID
	Fence   repo.OnboardingApplicationFence
}

// Process claims and resumes durable onboarding work. Each claim is
// committed before network I/O and each stage is fenced independently.
func (j *OnboardingContinuationJob) Process(ctx context.Context, resume func(context.Context, OnboardingContinuationWork) (string, error)) error {
	const op = "merchantparticipationuc.OnboardingContinuationJob.Process"

	if resume == nil {
		return cerr.ServiceUnavailable(fmt.Errorf("%s: continuation resume unavailable", op))
	}

	var failures error
	for range onboardingContinuationBatch {
		if ctx.Err() != nil {
			return errors.Join(failures, ctx.Err())
		}

		var claims []repo.OnboardingContinuationClaim
		now := j.clk.Now().UTC()
		err := j.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				var claimErr error
				claims, claimErr = j.sources.Queue.ClaimContinuations(
					ctx,
					tx,
					now,
					now.Add(onboardingContinuationLease),
					1,
				)
				return claimErr
			})
		})
		if err != nil {
			return errors.Join(failures, fmt.Errorf("%s: claim due work: %w", op, err))
		}

		if len(claims) == 0 {
			break
		}

		claim := claims[0]
		wait, runErr := j.resume(ctx, claim, resume)
		disposition := onboardingContinuationDisposition(wait, runErr)
		now = j.clk.Now().UTC()
		retry := now.Add(onboardingContinuationBackoff(claim.Generation))
		finishErr := j.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				return j.sources.Queue.FinishContinuationDisposition(
					ctx,
					tx,
					claim,
					now,
					retry,
					disposition,
				)
			})
		})
		if runErr != nil || finishErr != nil {
			failures = errors.Join(failures, runErr, finishErr)
		}
	}

	return failures
}

func onboardingContinuationDisposition(wait string, runErr error) repo.OnboardingContinuationDisposition {
	switch wait {
	case "review_required":
		return repo.OnboardingContinuationWaitingReview
	case "rejected":
		return repo.OnboardingContinuationRejected
	case "new_master_consent", "stale":
		return repo.OnboardingContinuationStale
	}

	if runErr != nil {
		return repo.OnboardingContinuationReady
	}

	switch wait {
	case "complete":
		return repo.OnboardingContinuationCompleted
	case "master_consent", "annex_consent", "draft_submission":
		return repo.OnboardingContinuationWaitingConsent
	case "plan_selection":
		return repo.OnboardingContinuationWaitingPlanSelection
	case "no_eligible_plan", "eligibility_approval", "prerequisites":
		return repo.OnboardingContinuationWaitingPrerequisites
	default:
		// Unknown outputs are never treated as successful completion.
		return repo.OnboardingContinuationReady
	}
}

func onboardingContinuationBackoff(generation int64) time.Duration {
	if generation < 1 {
		generation = 1
	}

	return min(5*time.Minute, 10*time.Second*time.Duration(1<<uint(min(generation-1, int64(5)))))
}

type onboardingContinuationResolution struct {
	work       OnboardingContinuationWork
	staleCause error
}

// onboardingLookupMissing recognizes only an unambiguous missing result from
// an exact scoped lookup. A joined failure with independent error evidence, an
// interrupted query or a transient conflict does not prove permanent absence.
func onboardingLookupMissing(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || cerr.IsRetryableConflict(err) {
		return false
	}

	found := false
	for err != nil {
		if appErr, ok := err.(*cerr.Error); ok {
			if appErr.Code != cerr.CodeResourceNotFound {
				return false
			}

			found = true
		}

		if joined, ok := err.(interface{ Unwrap() []error }); ok {
			causes := joined.Unwrap()
			if len(causes) != 1 {
				return false
			}

			err = causes[0]
			continue
		}

		err = errors.Unwrap(err)
	}

	return found
}

// resolveOnboardingContinuation derives the exact application from the
// persisted consent and bound agreement. No external identifiers come from
// a caller or current browser session.
func (j *OnboardingContinuationJob) resolveOnboardingContinuation(ctx context.Context, claim repo.OnboardingContinuationClaim) (onboardingContinuationResolution, error) {
	var out onboardingContinuationResolution
	stale := func(cause error) error {
		out.staleCause = cause
		return nil
	}
	lookupFailure := func(cause error) error {
		if onboardingLookupMissing(cause) {
			return stale(cause)
		}

		return cause
	}
	err := j.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			agreementQ := j.sources.Agreements.Tx(tx)
			agreement, err := agreementQ.GetByID(ctx, claim.AgreementID)
			if err != nil {
				return lookupFailure(err)
			}

			if agreement.MerchantProfileID == nil || *agreement.MerchantProfileID != claim.MerchantProfileID ||
				!agreement.AgreementType.IsMerchantOnboardingV1() {
				return stale(cerr.Conflict(model.ErrPointTermsConsentRequired))
			}

			consent, err := agreementQ.GetMerchantOnboardingConsent(ctx, agreement.ID)
			if err != nil {
				return lookupFailure(err)
			}

			if consent.CommandID != claim.ConsentCommandID || consent.MerchantProfileID != claim.MerchantProfileID {
				return stale(cerr.Conflict(model.ErrPointTermsConsentRequired))
			}

			profileQ := j.sources.Profiles.Tx(tx)
			profile, err := profileQ.GetByID(ctx, claim.MerchantProfileID)
			if err != nil {
				return lookupFailure(err)
			}

			out.work.Owner = profile.ExternalMerchantID
			draftsQ := j.sources.Drafts.Tx(tx)
			draft, err := draftsQ.GetByID(ctx, out.work.Owner, claim.DraftID)
			if err != nil {
				return lookupFailure(err)
			}

			if draft.SealedAt == nil || draft.Submission == nil || draft.ID != claim.DraftID ||
				draft.Submission.DraftID != draft.ID || draft.Submission.Revision != draft.Revision {
				return stale(cerr.Conflict(model.ErrOnboardingDraftChanged))
			}

			out.work.Draft = draft.ID
			if agreement.AgreementType == model.MerchantMasterAgreementType {
				out.work.Master = consent
				return nil
			}

			if agreement.OnboardingOriginDraftID == nil || agreement.OnboardingOriginDraftRevision == nil ||
				*agreement.OnboardingOriginDraftID != draft.ID || *agreement.OnboardingOriginDraftRevision != draft.Revision {
				return stale(cerr.Conflict(model.ErrOnboardingDraftChanged))
			}

			if agreement.AcceptancePointID == nil || agreement.MasterAgreementID == nil {
				return stale(cerr.Conflict(model.ErrPointTermsConsentRequired))
			}

			pointQ := j.sources.Points.Tx(tx)
			point, err := pointQ.GetByID(ctx, claim.MerchantProfileID, *agreement.AcceptancePointID)
			if err != nil {
				return lookupFailure(err)
			}

			if draft.Submission.Channel.ID != point.SalesChannel.ID ||
				draft.Submission.Channel.DestinationRevision != point.SalesChannel.DestinationRevision ||
				draft.Submission.Channel.Kind != point.SalesChannel.Kind {
				return stale(cerr.Conflict(model.ErrOnboardingDraftChanged))
			}

			out.work.Master, err = agreementQ.GetMerchantOnboardingConsent(ctx, *agreement.MasterAgreementID)
			return lookupFailure(err)
		})
	})
	return out, err
}

// resume supplies only the scoped and fenced retained-consent authority to
// the stage wiring. The claim is never a request session or a new consent.
func (j *OnboardingContinuationJob) resume(
	ctx context.Context,
	claim repo.OnboardingContinuationClaim,
	resume func(context.Context, OnboardingContinuationWork) (string, error),
) (string, error) {
	resolution, err := j.resolveOnboardingContinuation(ctx, claim)
	if err != nil {
		return "", err
	}

	// A stale candidate is terminal only after the exact read transaction
	// completed successfully. A failure at query, rollback or COMMIT cannot
	// permanently discard the retained authority.
	if resolution.staleCause != nil {
		return "stale", resolution.staleCause
	}

	scope := resolution.work
	scope.Fence = func(ctx context.Context, tx repo.Tx) error {
		if err := j.application.RequireApplicationAdvance(ctx, tx, scope.Owner, scope.Draft); err != nil {
			return err
		}

		return j.sources.Queue.RequireContinuationClaim(ctx, tx, claim, j.clk.Now().UTC())
	}
	scope.Attempt = uuid.NewSHA1(claim.ConsentCommandID, []byte(fmt.Sprintf("bnpl:onboarding:continue:%s:%d", claim.DraftID, claim.Generation)))
	return resume(ctx, scope)
}
