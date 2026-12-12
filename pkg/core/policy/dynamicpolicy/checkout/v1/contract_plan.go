package v1

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
)

// BuildContractPlan returns v1 activation economics. V1 requires upfront plus
// first principal plus any first-installment customer financing fee to be
// collected before activation; only the remaining financed principal becomes
// active exposure/receivable afterwards.
//
// The first-installment fee is platform revenue: it is part of the customer's
// initial payment but never of merchant-entitlement cash, credit exposure, or
// the FC receivable.
func (p policyV1) BuildContractPlan(input checkout.ContractPlanInput) (checkout.ContractPlan, error) {
	const op = "v1.policyV1.BuildContractPlan"

	if input.FinancedAmountMinor == 0 {
		return checkout.ContractPlan{}, fmt.Errorf("%s: financed amount must be positive", op)
	}

	if input.FirstInstallmentPrincipalAmountMinor > input.FinancedAmountMinor {
		return checkout.ContractPlan{}, fmt.Errorf("%s: first installment principal exceeds financed amount", op)
	}

	entitlementCash, err := model.AddAmountMinor(input.UpfrontAmountMinor, input.FirstInstallmentPrincipalAmountMinor)
	if err != nil {
		return checkout.ContractPlan{}, fmt.Errorf("%s: entitlement cash: %w", op, err)
	}

	initialPayment, err := model.AddAmountMinor(entitlementCash, input.FirstInstallmentBaseFeeAmountMinor)
	if err != nil {
		return checkout.ContractPlan{}, fmt.Errorf("%s: initial payment: %w", op, err)
	}

	if initialPayment != input.FirstInstallmentTotalAmountMinor {
		return checkout.ContractPlan{}, fmt.Errorf(
			"%s: first installment total does not equal upfront plus first principal plus first fee",
			op,
		)
	}

	remainingPrincipal, err := model.SubtractAmountMinor(input.FinancedAmountMinor, input.FirstInstallmentPrincipalAmountMinor)
	if err != nil {
		return checkout.ContractPlan{}, fmt.Errorf("%s: remaining principal: %w", op, err)
	}

	return checkout.ContractPlan{
		ActivationMode:                   p.Terms().ActivationMode,
		ScheduleAnchor:                   p.Terms().ScheduleAnchor,
		InitialPaymentRequired:           true,
		InitialPaymentAmountMinor:        initialPayment,
		InitialPaymentFeeAmountMinor:     input.FirstInstallmentBaseFeeAmountMinor,
		ActiveExposureAmountMinor:        remainingPrincipal,
		CollectedCashAmountMinor:         entitlementCash,
		ReceivableAmountMinor:            remainingPrincipal,
		FirstInstallmentPaidOnActivation: true,
	}, nil
}
