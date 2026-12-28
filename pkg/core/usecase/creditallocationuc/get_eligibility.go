package creditallocationuc

import (
	"context"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// EligibilityOutput is an administrative view, of the entry and its current membership.
type EligibilityOutput struct {
	Entry      model.CreditEligibilityEntry `json:"entry"`
	Membership *model.CreditGroupMembership `json:"membership"`
}

func (uc *UseCase) GetEligibility(ctx context.Context, id uuid.UUID) (EligibilityOutput, error) {
	var out EligibilityOutput
	err := uc.tx(ctx, false, func(ctx context.Context, _ repo.Tx, q repo.CreditAllocationTxQueryer) error {
		var err error
		out.Entry, err = q.GetEligibility(ctx, id)
		if err != nil {
			return err
		}
		membership, err := q.GetMembership(ctx, id)
		if err == nil {
			out.Membership = &membership
		} else if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return err
		}
		return nil
	})
	return out, err
}
