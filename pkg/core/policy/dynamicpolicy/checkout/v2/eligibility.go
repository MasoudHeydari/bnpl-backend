package v2

import (
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
)

// EvaluateEligibility gates a checkout request against customer/merchant/
// outlet status, jurisdiction, currency support, merchant amount and
// tenure limits, and credit-limit status.
//
// Financing limits are inherited from MerchantProfile; outlets do not carry
// financial overrides. An outlet is always required.
func (p policyV2) EvaluateEligibility(input checkout.EligibilityInput) checkout.EligibilityResult {
	result := checkout.EligibilityResult{
		Outcome:      model.DeniedDecisionOutcome,
		Jurisdiction: input.CustomerProfile.Jurisdiction,
	}

	if !input.CustomerProfile.IsActive() {
		return denyEligibility(result, model.CustomerProfileNotActiveDecisionReason)
	}

	if input.MerchantProfile.Status != model.ActiveMerchantStatus {
		return denyEligibility(result, model.MerchantProfileNotActiveDecisionReason)
	}

	if input.MerchantOutlet == nil {
		return denyEligibility(result, model.MerchantOutletRequiredDecisionReason)
	}

	outlet := input.MerchantOutlet

	if outlet.ExternalMerchantID != input.MerchantProfile.ExternalMerchantID {
		return denyEligibility(result, model.MerchantOutletDoesNotBelongToMerchantDecisionReason)
	}

	if outlet.Status != model.ActiveOutletStatus {
		return denyEligibility(result, model.MerchantOutletNotActiveDecisionReason)
	}

	if outlet.Jurisdiction != "" && outlet.Jurisdiction != input.CustomerProfile.Jurisdiction {
		return denyEligibility(result, model.JurisdictionMismatchDecisionReason)
	}

	if input.MerchantProfile.Jurisdiction != "" &&
		input.MerchantProfile.Jurisdiction != input.CustomerProfile.Jurisdiction {
		return denyEligibility(result, model.JurisdictionMismatchDecisionReason)
	}

	if !supportsCurrency(input.MerchantProfile.Currencies, input.Currency) {
		return denyEligibility(result, model.CurrencyNotSupportedDecisionReason)
	}

	maxTenureMonths := input.MerchantProfile.MaxTenureMonths
	if maxTenureMonths > 0 && uint(p.Terms().InstallmentCount) > maxTenureMonths {
		return denyEligibility(result, model.InstallmentCountNotSupportedDecisionReason)
	}

	if reasonCode, ok := checkMerchantMaxAmount(
		input.MerchantProfile.MaxAmountMinor,
		input.MerchantProfile.Currency,
		input.Currency,
		input.RequestedAmountMinor,
	); !ok {
		return denyEligibility(result, reasonCode)
	}

	if !input.HasCreditAccount {
		return denyEligibility(result, model.CreditLimitMissingDecisionReason)
	}

	if input.CreditAccount.Status != model.ActiveCreditAccountStatus {
		return denyEligibility(result, model.CreditLimitNotActiveDecisionReason)
	}

	if input.CreditAccount.Currency != input.Currency {
		return denyEligibility(result, model.CurrencyNotSupportedDecisionReason)
	}

	if input.CreditAccount.ExpiresAt != nil && !input.CreditAccount.ExpiresAt.After(input.Now) {
		return denyEligibility(result, model.CreditLimitExpiredDecisionReason)
	}

	result.Outcome = model.ApprovedDecisionOutcome

	return result
}

func denyEligibility(result checkout.EligibilityResult, reasonCode string) checkout.EligibilityResult {
	result.Outcome = model.DeniedDecisionOutcome
	result.ReasonCodes = []string{reasonCode}

	return result
}

func checkMerchantMaxAmount(
	maxAmountMinor uint64,
	limitCurrency model.Currency,
	currency model.Currency,
	requestedAmountMinor uint64,
) (string, bool) {
	if maxAmountMinor == 0 {
		return "", true
	}

	if limitCurrency != currency {
		return model.MerchantAmountCurrencyMismatchDecisionReason, false
	}

	if requestedAmountMinor > maxAmountMinor {
		return model.RequestedAmountExceedsMerchantLimitDecisionReason, false
	}

	return "", true
}

func supportsCurrency(currencies []model.Currency, currency model.Currency) bool {
	for _, supported := range currencies {
		if supported == currency {
			return true
		}
	}

	return false
}
