package decisionuc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// checkoutFinancingPlanDeps binds the transaction-scoped repositories used by
// ResolveCheckoutFinancingPlan / CurrentCheckoutWithPlan.
func (uc *UseCase) checkoutFinancingPlanDeps(tx repo.Tx) policymanagementuc.CheckoutFinancingPlanRepos {
	return policymanagementuc.CheckoutFinancingPlanRepos{
		Plans:             uc.financingPlan.Tx(tx),
		MerchantFinancing: uc.merchantFinancingEligibility.Tx(tx),
		PurchaseChannels:  uc.merchantPurchaseChannelEligibility.Tx(tx),
		Agreements:        uc.agreement.Tx(tx),
	}
}

// resolveCheckoutFinancingPlan selects the ordered Financing Plan for a fresh
// Decision and returns the bound checkout policy plus freeze. Technical errors
// fail closed; business ineligibility of every candidate surfaces as
// policymanagementuc.ErrNoEligibleCheckoutFinancingPlan.
func (uc *UseCase) resolveCheckoutFinancingPlan(
	ctx context.Context,
	tx repo.Tx,
	kind model.CreditKind,
	currency model.Currency,
	amount uint64,
	owner model.CreditOwnerID,
	merchant model.MerchantProfileID,
	channel model.PurchaseChannel,
) (checkout.Policy, policymanagementuc.CheckoutFinancingPlanResolution, error) {
	return uc.managedRuntime.CurrentCheckoutWithPlan(
		ctx,
		tx,
		kind,
		currency,
		amount,
		owner,
		merchant,
		channel,
		uc.checkoutFinancingPlanDeps(tx),
	)
}
