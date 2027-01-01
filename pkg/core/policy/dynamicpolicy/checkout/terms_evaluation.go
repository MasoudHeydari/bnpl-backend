package checkout

// EvaluateTerms applies the chosen policy to the same eligibility and
// financing facts for an advisory preview, a Decision, or a revalidation.
func EvaluateTerms(policy Policy, input EligibilityInput) (EligibilityResult, FinancingResult) {
	eligibility := policy.EvaluateEligibility(input)
	financing := policy.EvaluateFinancing(FinancingInput{
		RequestedAmountMinor: input.RequestedAmountMinor,
		CreditAccount:        input.CreditAccount,
		Eligibility:          eligibility,
	})

	return eligibility, financing
}
