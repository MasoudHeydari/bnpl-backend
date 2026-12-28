package merchantonboardingdraftrp

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ListWizardCandidates reads a bounded keyset page with the same exact MVCC
// projection as the individual wizard. No network calls or provisioning occur.
func ListWizardCandidates(ctx context.Context, conn repo.Conn, filter repo.OnboardingWizardListFilter, page pagination.KeysetRequest, at time.Time) ([]repo.OnboardingWizardListCandidate, error) {
	return listWizardCandidates(ctx, postgres.MustConn(conn), filter, page, at)
}

func listWizardCandidates[Q postgres.Queryer](ctx context.Context, q Q, filter repo.OnboardingWizardListFilter, page pagination.KeysetRequest, at time.Time) ([]repo.OnboardingWizardListCandidate, error) {
	const op = "merchantonboardingdraftrp.ListWizardCandidates"
	page.Normalize()
	if err := page.Validate(); err != nil {
		return nil, err
	}
	var afterID *uuid.UUID
	var afterAt *time.Time
	if page.HasAfter() {
		id, err := uuid.Parse(page.AfterID)
		if err != nil {
			return nil, err
		}
		stamp, err := time.Parse(time.RFC3339Nano, page.AfterCreatedAt)
		if err != nil {
			return nil, err
		}
		afterID, afterAt = &id, &stamp
	}
	// Only the validated order selects one of these fixed SQL operators.
	comparison := "<"
	if page.Order == pagination.OrderAsc {
		comparison = ">"
	}
	order := page.Order.SQL()
	query := `WITH candidates AS (
        SELECT id, external_merchant_id, created_at FROM merchant_onboarding_drafts
        WHERE ($1::uuid IS NULL OR external_merchant_id = $1)
          AND ($2::boolean IS NULL OR (sealed_at IS NOT NULL) = $2)
          AND ($3::timestamptz IS NULL OR (created_at,id) ` + comparison + ` ($3,$4::uuid))
        ORDER BY created_at ` + order + `, id ` + order + ` LIMIT $5
    ) SELECT c.id, c.external_merchant_id, c.created_at, w.snapshot FROM candidates c
    CROSS JOIN LATERAL (WITH input AS (SELECT c.external_merchant_id AS merchant_id, $6::timestamptz AS at, c.id AS draft_id)` + wizardSnapshotCTEs + `) w
    ORDER BY c.created_at ` + order + `, c.id ` + order
	type row struct {
		ID         model.MerchantOnboardingDraftID `db:"id"`
		MerchantID model.ExternalMerchantID        `db:"external_merchant_id"`
		CreatedAt  time.Time                       `db:"created_at"`
		Snapshot   []byte                          `db:"snapshot"`
	}
	rows, err := postgres.QueryAll[row](ctx, q, op, query, postgres.Nullable(filter.MerchantID), postgres.Nullable(filter.Sealed), postgres.Nullable(afterAt), postgres.Nullable(afterID), page.Limit+1, at)
	if err != nil {
		return nil, err
	}
	out := make([]repo.OnboardingWizardListCandidate, 0, len(rows))
	for _, r := range rows {
		var snapshot repo.OnboardingWizardSnapshot
		if err := json.Unmarshal(r.Snapshot, &snapshot); err != nil {
			return nil, fmt.Errorf("%s: decode application snapshot: %w", op, err)
		}
		if snapshot.Review != nil {
			snapshot.Review.OccurredAt = snapshot.Review.OccurredAt.UTC()
		}
		out = append(out, repo.OnboardingWizardListCandidate{MerchantID: r.MerchantID, DraftID: r.ID, CreatedAt: r.CreatedAt.UTC(), Snapshot: snapshot})
	}
	return out, nil
}
