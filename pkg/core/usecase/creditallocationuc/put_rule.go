package creditallocationuc

import (
	"context"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// RuleInput describes desired configuration, not a direct account mutation.
type RuleInput struct {
	Scope            model.CreditAllocationScope    `json:"scope" binding:"required" enums:"group,individual"`
	GroupCode        *string                        `json:"group_code"`
	EligibilityID    *uuid.UUID                     `json:"eligibility_id"`
	CreditKind       model.CreditKind               `json:"credit_kind" binding:"required" enums:"pay_in_installments,pay_next_month"`
	Currency         model.Currency                 `json:"currency" binding:"required" enums:"IRR"`
	Strategy         model.CreditAllocationStrategy `json:"strategy" binding:"required" enums:"disabled,fixed_limit,deny,inherit"`
	FixedAmountMinor uint64                         `json:"fixed_amount_minor"`
}

// PutRule appends an immutable version if the desired configuration changed.
// This endpoint is limited to named scopes; default configuration has its
// own command, which never accepts a caller-supplied credit amount.
func (uc *UseCase) PutRule(ctx context.Context, input RuleInput, actor string) (model.CreditAllocationRule, error) {
	if input.Scope == model.DefaultCreditAllocationScope {
		return model.CreditAllocationRule{}, invalidInput("scope")
	}
	return uc.putRule(ctx, input, actor)
}
