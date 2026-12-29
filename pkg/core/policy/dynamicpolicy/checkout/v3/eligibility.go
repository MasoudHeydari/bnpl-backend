package v3

import (
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
)

// EvaluateEligibility gates a checkout request against customer/merchant/
// selling-point status, jurisdiction, currency support, merchant amount and
// tenure limits, and credit-limit status.
//
// Financing limits are inherited from MerchantProfile; outlets do not carry
// financial overrides. The trusted caller identifies exactly one selling point.
func (p policyV3) EvaluateEligibility(input checkout.EligibilityInput) checkout.EligibilityResult {
	result := checkout.EligibilityResult{
		Outcome:      model.DeniedDecisionOutcome,
		Jurisdiction: input.CustomerProfile.Jurisdiction,
	}

	if !input.CustomerProfile.IsActive() {
		return denyEligibility(result, model.CustomerProfileNotActiveDecisionReason)
	}

	if !input.MerchantProfileAllowsCheckout() {
		return denyEligibility(result, model.MerchantProfileNotActiveDecisionReason)
	}

	if reason := input.SellingPointDenialReason(); reason != "" {
		return denyEligibility(result, reason)
	}

	if input.MerchantProfile.Jurisdiction != "" &&
		input.MerchantProfile.Jurisdiction != input.CustomerProfile.Jurisdiction {
		return denyEligibility(result, model.JurisdictionMismatchDecisionReason)
	}

	if !input.SupportsSellingPointCurrency() {
		return denyEligibility(result, model.CurrencyNotSupportedDecisionReason)
	}

	if input.AcceptancePoint != nil {
		if input.PointMaxPurchaseAmountMinor == 0 || input.RequestedAmountMinor > input.PointMaxPurchaseAmountMinor {
			return denyEligibility(result, model.RequestedAmountExceedsMerchantLimitDecisionReason)
		}

		if input.PointMaxRepaymentTenureMonths == 0 || p.Terms().ExceedsMerchantTenure(input.PointMaxRepaymentTenureMonths) {
			return denyEligibility(result, model.InstallmentCountNotSupportedDecisionReason)
		}
	} else {
		maxTenureMonths := input.MerchantProfile.MaxTenureMonths
		if maxTenureMonths > 0 && p.Terms().ExceedsMerchantTenure(maxTenureMonths) {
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
