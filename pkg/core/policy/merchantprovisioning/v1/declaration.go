package v1

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// declarationIssues returns stable field-level issues, without clamping terms.
func declarationIssues(d model.MerchantSelfDeclaration) []model.MerchantParticipationIssue {
	issues := make([]model.MerchantParticipationIssue, 0, 3)

	switch {
	case d.MaxAmountMinor == 0:
		issues = append(issues, model.MerchantParticipationIssue{
			Field:   "max_amount_minor",
			Code:    "required",
			Message: "Maximum purchase amount is required.",
		})

	case d.MaxAmountMinor > platformMaxAmountMinor:
		issues = append(issues, model.MerchantParticipationIssue{
			Field:   "max_amount_minor",
			Code:    "max_amount_exceeded",
			Message: fmt.Sprintf("Maximum supported amount is %d IRR.", platformMaxAmountMinor),
		})
	}

	switch d.Currency {
	case "":
		issues = append(issues, model.MerchantParticipationIssue{
			Field:   "currency",
			Code:    "required",
			Message: "Purchase currency is required.",
		})

	case model.IRRCurrency:
		// Supported by this policy version.

	default:
		issues = append(issues, model.MerchantParticipationIssue{
			Field:   "currency",
			Code:    "unsupported_currency",
			Message: "Only IRR is supported.",
		})
	}

	switch {
	case d.MaxTenureMonths == 0:
		issues = append(issues, model.MerchantParticipationIssue{
			Field:   "max_tenure_months",
			Code:    "required",
			Message: "Maximum repayment tenure is required.",
		})

	case d.MaxTenureMonths > platformMaxTenureMonths:
		issues = append(issues, model.MerchantParticipationIssue{
			Field:   "max_tenure_months",
			Code:    "max_tenure_exceeded",
			Message: fmt.Sprintf("Maximum supported tenure is %d months.", platformMaxTenureMonths),
		})
	}

	return issues
}
