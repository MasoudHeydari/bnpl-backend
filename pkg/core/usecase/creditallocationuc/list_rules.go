package creditallocationuc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func (uc *UseCase) ListRules(ctx context.Context) ([]model.CreditAllocationRule, error) {
	return uc.listRulesByScope(ctx, false)
}
