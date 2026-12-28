package creditallocationuc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func (uc *UseCase) ListGroups(ctx context.Context) ([]model.CreditGroup, error) {
	var out []model.CreditGroup
	err := uc.tx(ctx, false, func(ctx context.Context, _ repo.Tx, q repo.CreditAllocationTxQueryer) error {
		var err error
		out, err = q.ListGroups(ctx)
		return err
	})
	return out, err
}
