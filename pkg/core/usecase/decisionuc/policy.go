package decisionuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func (uc *UseCase) resolveCheckoutPolicyRef(ctx context.Context, tx repo.Tx, ref policy.Ref) (checkout.Policy, error) {
	const op = "decisionuc.UseCase.resolveCheckoutPolicyRef"

	selected, err := uc.managedRuntime.HistoricalCheckout(ctx, tx, uc.checkoutPolicies, ref)
	if err != nil {
		return nil, fmt.Errorf("%s: resolve persisted policy %s: %w", op, ref, err)
	}

	return selected, nil
}
