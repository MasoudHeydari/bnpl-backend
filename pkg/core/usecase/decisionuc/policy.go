package decisionuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func (uc *UseCase) resolveCheckoutDecisionPolicy(ctx context.Context, tx repo.Tx, decision model.Decision) (checkout.Policy, error) {
	const op = "decisionuc.UseCase.resolveCheckoutDecisionPolicy"

	selected, err := uc.managedRuntime.HistoricalCheckoutForDecision(ctx, tx, uc.checkoutPolicies, decision)
	if err != nil {
		return nil, fmt.Errorf(
			"%s: resolve persisted policy %s/%s: %w",
			op,
			decision.PolicyID,
			decision.PolicyVersion,
			err,
		)
	}

	return selected, nil
}
