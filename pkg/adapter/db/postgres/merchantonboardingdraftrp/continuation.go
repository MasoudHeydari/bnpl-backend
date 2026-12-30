package merchantonboardingdraftrp

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ClaimContinuations reserves a bounded ordered batch before external work.
// Moving the due time on claim prevents failures from starving healthy consent.
func ClaimContinuations(ctx context.Context, tx repo.Tx, now, until time.Time, limit int) ([]repo.OnboardingContinuationClaim, error) {
	const op = "merchantonboardingdraftrp.ClaimContinuations"

	if now.IsZero() || !until.After(now) || limit < 1 {
		return nil, cerr.InvalidArgument(fmt.Errorf("%s: invalid claim bounds", op))
	}

	const query = `WITH due AS (
        SELECT consent_command_id FROM merchant_onboarding_continuations
        WHERE completed_at IS NULL AND next_attempt_at <= $1
        ORDER BY next_attempt_at, consent_command_id LIMIT $3 FOR UPDATE SKIP LOCKED
    ), claimed AS (
        UPDATE merchant_onboarding_continuations q
        SET generation = q.generation + 1, next_attempt_at = $2
        FROM due WHERE q.consent_command_id = due.consent_command_id
        RETURNING q.consent_command_id, q.generation, q.next_attempt_at AS claim_until
    )
    SELECT c.consent_command_id, c.generation, c.claim_until, a.agreement_id, a.merchant_profile_id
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
        WHERE consent_command_id = $1 AND generation = $2 AND next_attempt_at = $3
        AND next_attempt_at > $4 AND completed_at IS NULL FOR UPDATE`
	_, err := postgres.QueryOne[struct {
		ID uuid.UUID `db:"consent_command_id"`
	}](
		ctx, postgres.MustTx(tx), op, query, claim.ConsentCommandID, claim.Generation, claim.ClaimUntil.UTC(), now.UTC(),
	)
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return cerr.Conflict(fmt.Errorf("%s: continuation lease is not current", op))
	}

	return err
}

// FinishContinuation settles only the exact still-live claim. A later claim
// cannot be overwritten by a stale worker's success or retry.
func FinishContinuation(ctx context.Context, tx repo.Tx, claim repo.OnboardingContinuationClaim, now, retryAt time.Time, complete bool) error {
	const op = "merchantonboardingdraftrp.FinishContinuation"

	if !complete && !retryAt.After(now) {
		return cerr.InvalidArgument(fmt.Errorf("%s: invalid retry schedule", op))
	}

	const query = `UPDATE merchant_onboarding_continuations
        SET completed_at = CASE WHEN $5 THEN $4 ELSE NULL END,
            next_attempt_at = CASE WHEN $5 THEN next_attempt_at ELSE $6 END
        WHERE consent_command_id = $1 AND generation = $2 AND next_attempt_at = $3
        AND next_attempt_at > $4 AND completed_at IS NULL`
	queryer := postgres.MustTx(tx)
	affected, err := queryer.Exec(
		ctx, query, claim.ConsentCommandID, claim.Generation, claim.ClaimUntil.UTC(), now.UTC(), complete, retryAt.UTC(),
	)
	if err != nil {
		return fmt.Errorf("%s: %w", op, postgres.MapError(err))
	}

	if affected != 1 {
		return cerr.Conflict(fmt.Errorf("%s: continuation lease is not current", op))
	}

	return nil
}
