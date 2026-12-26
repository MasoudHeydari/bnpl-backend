package merchantprofilerp

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

var _ repo.MerchantOnboardingProfileWriter = (*Repo)(nil)

// EnsurePendingOnboardingProfile preserves the one profile per external
// Merchant. It can race with the legacy flow without altering an existing row
// or aborting the current command transaction on a unique-key conflict.
func (*Repo) EnsurePendingOnboardingProfile(
	ctx context.Context,
	tx repo.Tx,
	owner model.ExternalMerchantID,
	displayName string,
	at time.Time,
) error {
	const op = "merchantprofilerp.Repo.EnsurePendingOnboardingProfile"
	const query = `
		INSERT INTO merchant_profiles (
			external_merchant_id, display_name, status, risk_tier,
			max_tenure_months, jurisdiction, created_at, updated_at
		) VALUES ($1, $2, $3, $4, 0, $5, $6, $6)
		ON CONFLICT (external_merchant_id) DO NOTHING
	`
	_, err := tx.Exec(
		ctx,
		query,
		owner,
		displayName,
		model.PendingReviewMerchantStatus,
		model.HighRiskTier,
		model.IRJurisdiction,
		at,
	)
	if err != nil {
		return fmt.Errorf("%s: insert pending profile: %w", op, err)
	}

	return nil
}
