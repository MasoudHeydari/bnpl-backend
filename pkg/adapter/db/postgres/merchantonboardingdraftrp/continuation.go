package merchantonboardingdraftrp

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

var _ repo.OnboardingContinuation = (*Repo)(nil)

func (*Repo) ClaimContinuations(ctx context.Context, tx repo.Tx, now, until time.Time, limit int) ([]repo.OnboardingContinuationClaim, error) {
	return ClaimContinuations(
		ctx,
		tx,
		now,
		until,
		limit,
	)
}

func (*Repo) RequireContinuationClaim(ctx context.Context, tx repo.Tx, claim repo.OnboardingContinuationClaim, now time.Time) error {
	return RequireContinuationClaim(ctx, tx, claim, now)
}

func (*Repo) FinishContinuationDisposition(ctx context.Context, tx repo.Tx, claim repo.OnboardingContinuationClaim, now, retryAt time.Time, disposition repo.OnboardingContinuationDisposition) error {
	return FinishContinuationDisposition(
		ctx,
		tx,
		claim,
		now,
		retryAt,
		disposition,
	)
}

// ClaimContinuations reserves a bounded ordered batch before external work.
// Moving the due time on claim prevents failures from starving healthy consent.
func ClaimContinuations(ctx context.Context, tx repo.Tx, now, until time.Time, limit int) ([]repo.OnboardingContinuationClaim, error) {
	const op = "merchantonboardingdraftrp.ClaimContinuations"

	if now.IsZero() || !until.After(now) || limit < 1 {
		return nil, cerr.InvalidArgument(fmt.Errorf("%s: invalid claim bounds", op))
	}

	const query = `WITH due AS (
        SELECT consent_command_id, draft_id FROM merchant_onboarding_continuations
        WHERE completed_at IS NULL AND disposition IN ('ready', 'waiting_prerequisites') AND next_attempt_at <= $1
        ORDER BY next_attempt_at, consent_command_id, draft_id LIMIT $3 FOR UPDATE SKIP LOCKED
    ), claimed AS (
        UPDATE merchant_onboarding_continuations q
        SET generation = q.generation + 1, next_attempt_at = $2, disposition = 'ready'
        FROM due WHERE q.consent_command_id = due.consent_command_id AND q.draft_id = due.draft_id
        RETURNING q.consent_command_id, q.draft_id, q.generation, q.next_attempt_at AS claim_until
    )
    SELECT c.consent_command_id, c.draft_id, c.generation, c.claim_until, a.agreement_id, a.merchant_profile_id
    FROM claimed c JOIN merchant_onboarding_consents a ON a.command_id = c.consent_command_id`
	return postgres.QueryAll[repo.OnboardingContinuationClaim](
		ctx, postgres.MustTx(tx), op, query, now.UTC(), until.UTC(), limit,
	)
}

// RequireContinuationClaim protects each business transition against an expired
// or replaced lease. The owning Merchant and Application locks are held first.
func RequireContinuationClaim(ctx context.Context, tx repo.Tx, claim repo.OnboardingContinuationClaim, now time.Time) error {
	const op = "merchantonboardingdraftrp.RequireContinuationClaim"

	const query = `SELECT consent_command_id FROM merchant_onboarding_continuations
        WHERE consent_command_id = $1 AND draft_id = $2 AND generation = $3 AND next_attempt_at = $4
        AND next_attempt_at > $5 AND completed_at IS NULL AND disposition='ready' FOR UPDATE`
	_, err := postgres.QueryOne[struct {
		ID uuid.UUID `db:"consent_command_id"`
	}](
		ctx,
		postgres.MustTx(tx),
		op,
		query,
		claim.ConsentCommandID,
		claim.DraftID,
		claim.Generation,
		claim.ClaimUntil.UTC(),
		now.UTC(),
	)
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return cerr.Conflict(fmt.Errorf("%s: continuation lease is not current", op))
	}

	return err
}

// FinishContinuation settles only the exact still-live claim. A later claim
// cannot be overwritten by a stale worker's success or retry.
func FinishContinuation(ctx context.Context, tx repo.Tx, claim repo.OnboardingContinuationClaim, now, retryAt time.Time, complete bool) error {
	disposition := repo.OnboardingContinuationReady
	if complete {
		disposition = repo.OnboardingContinuationCompleted
	}
	return FinishContinuationDisposition(
		ctx,
		tx,
		claim,
		now,
		retryAt,
		disposition,
	)
}

func FinishContinuationDisposition(ctx context.Context, tx repo.Tx, claim repo.OnboardingContinuationClaim, now, retryAt time.Time, disposition repo.OnboardingContinuationDisposition) error {
	const op = "merchantonboardingdraftrp.FinishContinuationDisposition"

	if !disposition.IsValid() || disposition.IsRunnable() && !retryAt.After(now) {
		return cerr.InvalidArgument(fmt.Errorf("%s: invalid disposition or retry schedule", op))
	}

	const query = `UPDATE merchant_onboarding_continuations
        SET completed_at = CASE WHEN $6 THEN $5 ELSE NULL END,
            next_attempt_at = CASE WHEN $7 THEN $8 ELSE next_attempt_at END,
            disposition = $9
        WHERE consent_command_id = $1 AND draft_id=$2 AND generation = $3 AND next_attempt_at = $4
        AND next_attempt_at > $5 AND completed_at IS NULL AND disposition='ready'`
	queryer := postgres.MustTx(tx)
	affected, err := queryer.Exec(
		ctx,
		query,
		claim.ConsentCommandID,
		claim.DraftID,
		claim.Generation,
		claim.ClaimUntil.UTC(),
		now.UTC(),
		disposition.IsTerminal(),
		disposition.IsRunnable(),
		retryAt.UTC(),
		disposition,
	)
	if err != nil {
		return fmt.Errorf("%s: %w", op, postgres.MapError(err))
	}

	if affected != 1 {
		return cerr.Conflict(fmt.Errorf("%s: continuation lease is not current", op))
	}

	return nil
}

// ScheduleReviewContinuation is called inside the locked application review
// transaction. It reuses immutable existing Master consent, never signs a
// document, and fences earlier work only for the exact reviewed application.
func ScheduleReviewContinuation(ctx context.Context, tx repo.Tx, event model.OnboardingApplicationReview, facts repo.OnboardingWizardSnapshot) error {
	const op = "merchantonboardingdraftrp.ScheduleReviewContinuation"

	if facts.Draft == nil || facts.Draft.ID != event.DraftID || facts.Profile == nil ||
		event.MerchantID.IsZero() || event.DraftID.IsZero() {
		return cerr.Conflict(model.ErrInvalidOnboardingReview)
	}

	queryer := postgres.MustTx(tx)
	disposition := repo.OnboardingContinuationStale
	if event.Status == model.RejectedOnboardingReviewStatus {
		disposition = repo.OnboardingContinuationRejected
	} else if event.Status != model.ApprovedRetryOnboardingReviewStatus {
		return cerr.Conflict(model.ErrInvalidOnboardingReview)
	}

	return scheduleApplicationContinuation(ctx, queryer, event.MerchantID, event.DraftID, facts, event.OccurredAt, disposition)
}

// scheduleApplicationContinuation reuses existing scoped queue generations for
// approved application review or approved Point reactivation.
func scheduleApplicationContinuation(
	ctx context.Context,
	queryer *postgres.Tx,
	owner model.ExternalMerchantID,
	draftID model.MerchantOnboardingDraftID,
	facts repo.OnboardingWizardSnapshot,
	at time.Time,
	disposition repo.OnboardingContinuationDisposition,
) error {
	const op = "merchantonboardingdraftrp.scheduleApplicationContinuation"
	// Invalidate earlier pending work, including claims with outstanding
	// provider reads. The final stage fence checks this generation under the
	// same Merchant lock before any authoritative write.
	const fence = `UPDATE merchant_onboarding_continuations
        SET generation=generation+1, disposition=$2, completed_at=$3
        WHERE draft_id=$1 AND completed_at IS NULL`
	if _, err := queryer.Exec(
		ctx,
		fence,
		draftID,
		disposition,
		at,
	); err != nil {
		return fmt.Errorf("%s: fence previous work: %w", op, postgres.MapError(err))
	}

	if disposition == repo.OnboardingContinuationRejected || facts.Master == nil || !facts.Master.Acknowledged {
		return nil
	}

	// Current Wizard evidence identifies the exact governing Master. Its
	// immutable consent can resume an independently reviewed sibling
	// application without ever targeting the Master's original issuance draft.
	const wake = `INSERT INTO merchant_onboarding_continuations (consent_command_id,draft_id,next_attempt_at)
        SELECT c.command_id,d.id,$4
        FROM merchant_onboarding_consents c
        JOIN agreements a ON a.id=c.agreement_id AND a.merchant_profile_id=c.merchant_profile_id
            AND a.agreement_type='merchant_master' AND a.document_sha256=c.document_sha256
            AND a.template_id=c.template_id AND a.template_version=c.template_version
        JOIN merchant_profiles p ON p.id=c.merchant_profile_id
        JOIN merchant_onboarding_drafts d ON d.external_merchant_id=p.external_merchant_id AND d.sealed_at IS NOT NULL
        WHERE c.agreement_id=$1 AND c.merchant_profile_id=$2 AND d.id=$3 AND p.external_merchant_id=$5
        ON CONFLICT(consent_command_id,draft_id) DO UPDATE SET
            generation=merchant_onboarding_continuations.generation+1,
            next_attempt_at=EXCLUDED.next_attempt_at, completed_at=NULL, disposition='ready'`
	affected, err := queryer.Exec(
		ctx,
		wake,
		facts.Master.ID,
		facts.Profile.ID,
		draftID,
		at,
		owner,
	)
	if err != nil {
		return fmt.Errorf("%s: wake application: %w", op, postgres.MapError(err))
	}
	if affected != 1 {
		return cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	return nil
}

// SchedulePointResumeContinuation selects the actual activation's immutable
// Annex origin (or a single unambiguous exact sealed application). It never
// chooses the latest unrelated Merchant draft or manufactures acceptance.
func SchedulePointResumeContinuation(ctx context.Context, tx repo.Tx, point model.MerchantAcceptancePoint, at time.Time) error {
	const op = "merchantonboardingdraftrp.SchedulePointResumeContinuation"
	queryer := postgres.MustTx(tx)
	type origin struct {
		ID model.MerchantOnboardingDraftID `db:"id"`
	}
	const query = `WITH latest AS (
        SELECT activation_evidence FROM merchant_acceptance_point_lifecycle
        WHERE acceptance_point_id=$1 AND to_status='active' ORDER BY revision DESC LIMIT 1
    ) SELECT DISTINCT d.id FROM latest
      CROSS JOIN LATERAL jsonb_array_elements(latest.activation_evidence->'plans') proof
      JOIN agreements a ON a.id::text=proof #>> '{annex,ID}' AND a.acceptance_point_id=$1
      JOIN merchant_onboarding_drafts d ON d.id=a.onboarding_origin_draft_id
          AND d.revision=a.onboarding_origin_draft_revision AND d.sealed_at IS NOT NULL
      WHERE d.external_merchant_id=$2 AND d.selected_channel_id=$3
        AND d.submission_snapshot #>> '{Channel,DestinationRevision}'=$4
      LIMIT 2`
	origins, err := postgres.QueryAll[origin](
		ctx,
		queryer,
		op,
		query,
		point.ID,
		point.SalesChannel.ExternalMerchantID,
		point.SalesChannel.ID,
		point.SalesChannel.DestinationRevision,
	)
	if err != nil {
		return err
	}

	var draftID model.MerchantOnboardingDraftID
	switch len(origins) {
	case 1:
		draftID = origins[0].ID

	case 0:
		draftsQ := New().Tx(tx)
		draft, err := draftsQ.GetSealedByChannel(ctx, point.SalesChannel.ExternalMerchantID, point.SalesChannel.ID, point.SalesChannel.DestinationRevision)
		if cerr.IsCode(err, cerr.CodeConflict) || cerr.IsCode(err, cerr.CodeResourceNotFound) {
			// No exact application authority: preserve pending readiness.
			return nil
		}

		if err != nil {
			return err
		}

		draftID = draft.ID

	default:
		return nil
	}

	facts, err := ReadWizardSnapshotTx(ctx, tx, point.SalesChannel.ExternalMerchantID, at, draftID)
	if err != nil {
		return err
	}

	if facts.Draft == nil || facts.Draft.ID != draftID || facts.Profile == nil ||
		facts.Profile.ID != point.MerchantProfileID || facts.Review != nil && facts.Review.Status.BlocksAdvance() {
		return nil
	}

	selected := false
	for _, candidate := range facts.Points {
		if candidate.Selected && candidate.ID == point.ID {
			selected = true
			break
		}
	}
	if !selected {
		return nil
	}

	return scheduleApplicationContinuation(
		ctx,
		queryer,
		point.SalesChannel.ExternalMerchantID,
		draftID,
		facts,
		at,
		repo.OnboardingContinuationStale,
	)
}
