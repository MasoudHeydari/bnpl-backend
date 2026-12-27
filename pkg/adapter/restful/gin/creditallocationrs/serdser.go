package creditallocationrs

import (
	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/creditallocationuc"
)

type eligibilityRequest struct {
	NationalCode string  `json:"national_code"`
	GroupCode    *string `json:"group_code"`
}

func toEligibilityInput(in eligibilityRequest) creditallocationuc.EligibilityInput {
	return creditallocationuc.EligibilityInput{
		NationalCode: in.NationalCode,
		GroupCode:    in.GroupCode,
	}
}

type ruleRequest struct {
	Scope            model.CreditAllocationScope    `json:"scope" binding:"required" enums:"group,individual"`
	GroupCode        *string                        `json:"group_code"`
	EligibilityID    *uuid.UUID                     `json:"eligibility_id"`
	CreditKind       model.CreditKind               `json:"credit_kind" binding:"required" enums:"pay_in_installments,pay_next_month"`
	Currency         model.Currency                 `json:"currency" binding:"required" enums:"IRR"`
	Strategy         model.CreditAllocationStrategy `json:"strategy" binding:"required" enums:"disabled,fixed_limit,deny,inherit"`
	FixedAmountMinor uint64                         `json:"fixed_amount_minor"`
}

func toRuleInput(in ruleRequest) creditallocationuc.RuleInput {
	return creditallocationuc.RuleInput{
		Scope:            in.Scope,
		GroupCode:        in.GroupCode,
		EligibilityID:    in.EligibilityID,
		CreditKind:       in.CreditKind,
		Currency:         in.Currency,
		Strategy:         in.Strategy,
		FixedAmountMinor: in.FixedAmountMinor,
	}
}

type defaultRequest struct {
	CreditKind model.CreditKind `json:"credit_kind" binding:"required" enums:"pay_in_installments,pay_next_month"`
	Currency   model.Currency   `json:"currency" binding:"required" enums:"IRR"`
	Enabled    *bool            `json:"enabled" binding:"required"`
}

func toDefaultInput(in defaultRequest) creditallocationuc.DefaultInput {
	return creditallocationuc.DefaultInput{
		CreditKind: in.CreditKind,
		Currency:   in.Currency,
		Enabled:    in.Enabled,
	}
}
