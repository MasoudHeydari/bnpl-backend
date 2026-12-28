package creditallocationuc

import (
	"context"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func (uc *UseCase) ListEligibility(ctx context.Context, group *string, after *uuid.UUID, limit int) ([]model.CreditEligibilityEntry, error) {
	if limit < 1 || limit > 500 {
		return nil, invalidInput("limit")
	}
	if group != nil && !groupCodePattern.MatchString(*group) {
		return nil, invalidInput("group_code")
	}
	var out []model.CreditEligibilityEntry
	err := uc.tx(ctx, false, func(ctx context.Context, _ repo.Tx, q repo.CreditAllocationTxQueryer) error {
		var err error
		out, err = q.ListEligibility(ctx, group, after, limit)
		return err
	})
	return out, err
}
