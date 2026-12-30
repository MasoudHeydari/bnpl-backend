package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantonboardingdraftrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

const onboardingContinuationLease = 2 * time.Minute
const onboardingContinuationBatch = 16

type onboardingContinuationScope struct {
	Owner  model.ExternalMerchantID
	Draft  model.MerchantOnboardingDraftID
	Master model.MerchantOnboardingConsent
}

// ProcessMerchantOnboardingContinuations is the runtime job. Each claim is
// committed before network I/O and each stage is fenced independently.
func (a *App) ProcessMerchantOnboardingContinuations(ctx context.Context) error {
	const op = "bootstrap.App.ProcessMerchantOnboardingContinuations"

	var failures error
	for range onboardingContinuationBatch {
		if ctx.Err() != nil {
			return errors.Join(failures, ctx.Err())
		}

		var claims []repo.OnboardingContinuationClaim
		now := a.Infrastructure.Clock.Now().UTC()
		err := a.Pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				var claimErr error
				claims, claimErr = merchantonboardingdraftrp.ClaimContinuations(
					ctx, tx, now, now.Add(onboardingContinuationLease), 1,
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
		wait, runErr := a.resumeOnboardingContinuation(ctx, claim)
		disposition := onboardingContinuationDisposition(wait, runErr)
		now = a.Infrastructure.Clock.Now().UTC()
		retry := now.Add(onboardingContinuationBackoff(claim.Generation))
		finishErr := a.Pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				return merchantonboardingdraftrp.FinishContinuationDisposition(ctx, tx, claim, now, retry, disposition)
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

// resolveOnboardingContinuation derives the exact application from the
// persisted consent and bound agreement. No external identifiers come from
// a caller or current browser session.
func (a *App) resolveOnboardingContinuation(ctx context.Context, claim repo.OnboardingContinuationClaim) (onboardingContinuationScope, error) {
	var out onboardingContinuationScope
	err := a.Pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			agreementQ := a.Repos.Agreement.Tx(tx)
			agreement, err := agreementQ.GetByID(ctx, claim.AgreementID)
			if err != nil {
				return err
			}

			if agreement.MerchantProfileID == nil || *agreement.MerchantProfileID != claim.MerchantProfileID ||
				!agreement.AgreementType.IsMerchantOnboardingV1() {
				return cerr.Conflict(model.ErrPointTermsConsentRequired)
			}

			consent, err := agreementQ.GetMerchantOnboardingConsent(ctx, agreement.ID)
			if err != nil {
				return err
			}

			if consent.CommandID != claim.ConsentCommandID || consent.MerchantProfileID != claim.MerchantProfileID {
				return cerr.Conflict(model.ErrPointTermsConsentRequired)
			}

			profileQ := a.Repos.MerchantProfile.Tx(tx)
			profile, err := profileQ.GetByID(ctx, claim.MerchantProfileID)
			if err != nil {
				return err
			}

			out.Owner = profile.ExternalMerchantID
			draftsQ := merchantonboardingdraftrp.New().Tx(tx)
			draft, err := draftsQ.GetByID(ctx, out.Owner, claim.DraftID)
			if err != nil {
				return err
			}

			if draft.SealedAt == nil || draft.Submission == nil || draft.ID != claim.DraftID ||
				draft.Submission.DraftID != draft.ID || draft.Submission.Revision != draft.Revision {
				return cerr.Conflict(model.ErrOnboardingDraftChanged)
			}

			out.Draft = draft.ID
			if agreement.AgreementType == model.MerchantMasterAgreementType {
				out.Master = consent
				return nil
			}

			if agreement.AcceptancePointID == nil || agreement.MasterAgreementID == nil {
				return cerr.Conflict(model.ErrPointTermsConsentRequired)
			}

			pointQ := merchantacceptancepointrp.New().Tx(tx)
			point, err := pointQ.GetByID(ctx, claim.MerchantProfileID, *agreement.AcceptancePointID)
			if err != nil {
				return err
			}

			if draft.Submission.Channel.ID != point.SalesChannel.ID ||
				draft.Submission.Channel.DestinationRevision != point.SalesChannel.DestinationRevision ||
				draft.Submission.Channel.Kind != point.SalesChannel.Kind {
				return cerr.Conflict(model.ErrOnboardingDraftChanged)
			}

			out.Master, err = agreementQ.GetMerchantOnboardingConsent(ctx, *agreement.MasterAgreementID)
			return err
		})
	})
	return out, err
}

func (a *App) resumeOnboardingContinuation(ctx context.Context, claim repo.OnboardingContinuationClaim) (string, error) {
	const op = "bootstrap.App.resumeOnboardingContinuation"

	drafts := a.UseCases.DevelopmentOnboardingDrafts
	agreements := a.UseCases.MerchantAgreement
	if drafts == nil || agreements == nil || a.UseCases.Agreement == nil {
		return "", cerr.ServiceUnavailable(fmt.Errorf("%s: onboarding services unavailable", op))
	}

	scope, err := a.resolveOnboardingContinuation(ctx, claim)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeConflict) || cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return "stale", err
		}
		return "", err
	}

	points := merchantacceptancepointrp.New()
	annex := agreementuc.PointAnnexDraftSources{Points: points, Plans: a.Repos.FinancingPlan, Policies: a.UseCases.DevelopmentPointAnnexPolicies}
	fence := func(ctx context.Context, tx repo.Tx) error {
		if err := drafts.RequireApplicationAdvance(ctx, tx, scope.Owner, scope.Draft); err != nil {
			return err
		}

		return merchantonboardingdraftrp.RequireContinuationClaim(ctx, tx, claim, a.Infrastructure.Clock.Now().UTC())
	}

	reader, err := merchantparticipationuc.NewOnboardingWizardReader(a.Pool, a.Infrastructure.Clock, merchantonboardingdraftrp.ReadWizardSnapshot)
	if err != nil {
		return "", err
	}

	reader.UseAnnexTermsEvaluator(func(ctx context.Context, inputs []agreementuc.EnsureOnboardingAnnexInput) (map[model.AgreementID]bool, map[model.FinancingPlanVersionID]bool, error) {
		return agreements.ReadContinuationAnnexReusability(ctx, annex, inputs, fence)
	})
	plans := a.onboardingPlanSources()
	plans.Fence = fence
	review := merchantparticipationuc.OnboardingReviewSources{Profiles: a.Repos.MerchantProfile, ReadSnapshot: merchantonboardingdraftrp.ReadWizardSnapshotTx}
	sources := merchantparticipationuc.OnboardingAdvanceSources{
		EnsureMaster: func(context.Context, agreementuc.EnsureOnboardingMasterInput) (agreementuc.Output, error) {
			return agreementuc.Output{}, cerr.Conflict(model.ErrPointTermsConsentRequired)
		},
		ActivateMaster: func(ctx context.Context, owner model.ExternalMerchantID, id model.AgreementID) (agreementuc.Output, error) {
			return agreements.ResumeAcceptedOnboardingMaster(ctx, owner, id, fence)
		},
		BindPoint: func(ctx context.Context, id model.MerchantOnboardingDraftID, revision int64) (model.MerchantAcceptancePoint, error) {
			return drafts.ResumeOnboardingPointBinding(
				ctx, a.Repos.MerchantProfile, points, a.UseCases.Agreement.RequireGoverningOnboardingMaster,
				id, revision, fence, scope.Owner, scope.Master,
			)
		},
		SelectPlans: func(ctx context.Context, id model.MerchantOnboardingDraftID, key uuid.UUID, versions []model.FinancingPlanVersionID) (merchantparticipationuc.OnboardingPlanSelectionOutput, error) {
			if len(versions) != 0 {
				return merchantparticipationuc.OnboardingPlanSelectionOutput{}, cerr.Conflict(model.ErrPointTermsConsentRequired)
			}

			return drafts.ResumeSingletonOnboardingPlan(ctx, plans, id, scope.Owner, scope.Master, key)
		},
		EnsureAnnex: func(ctx context.Context, in agreementuc.EnsureOnboardingAnnexInput) (agreementuc.Output, error) {
			in.Fence = fence
			return agreements.ResumeOnboardingAnnexIssuance(ctx, annex, in, scope.Master)
		},
		ActivateAnnex: func(ctx context.Context, owner model.ExternalMerchantID, id model.AgreementID) (agreementuc.Output, error) {
			return agreements.ResumeAcceptedOnboardingAnnex(ctx, annex, owner, id, fence)
		},
		ActivatePoint: func(ctx context.Context, in merchantparticipationuc.AutoActivatePointInput) (merchantparticipationuc.AutoActivatePointOutput, error) {
			in.ApplicationFence = fence
			return a.ResumeAcceptedMerchantPoint(ctx, in, scope.Owner, scope.Master)
		},
		RecordOutcome: func(ctx context.Context, attempt uuid.UUID, id model.MerchantOnboardingDraftID, stage string, cause error) error {
			return drafts.RecordContinuationOutcome(ctx, review, attempt, id, stage, cause, scope.Owner, scope.Master, fence)
		},
	}

	attempt := uuid.NewSHA1(claim.ConsentCommandID, []byte(fmt.Sprintf("bnpl:onboarding:continue:%s:%d", claim.DraftID, claim.Generation)))
	return reader.ResumeAfterConsent(ctx, sources, scope.Owner, scope.Draft, scope.Master, attempt)
}
