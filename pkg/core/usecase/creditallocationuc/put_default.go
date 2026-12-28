package creditallocationuc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// DefaultInput switches the public risk assessment path on or off. It has no
// amount field: the future risk algorithm owns the approved amount.
type DefaultInput struct {
	CreditKind model.CreditKind `json:"credit_kind"`
	Currency   model.Currency   `json:"currency"`
	Enabled    *bool            `json:"enabled"`
}

func (uc *UseCase) PutDefault(ctx context.Context, input DefaultInput, actor string) (model.CreditAllocationRule, error) {
	if input.Enabled == nil {
		return model.CreditAllocationRule{}, invalidInput("enabled")
	}
	strategy := model.DisabledCreditAllocationStrategy
	if *input.Enabled {
		strategy = model.RiskBasedCreditAllocationStrategy
	}
	// validateRule rejects risk_based until a real assessor is registered.
	return uc.putRule(ctx, RuleInput{Scope: model.DefaultCreditAllocationScope, CreditKind: input.CreditKind, Currency: input.Currency, Strategy: strategy}, actor)
}
