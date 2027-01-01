package decisionuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// checkoutFinancingPlanDeps binds the transaction-scoped repositories used by
// ResolveCheckoutFinancingPlan / CurrentCheckoutWithPlan.
func (uc *UseCase) checkoutFinancingPlanDeps(tx repo.Tx) policymanagementuc.CheckoutFinancingPlanRepos {
	financingPlanQ := uc.financingPlan.Tx(tx)
	merchantFinancingEligibilityQ := uc.merchantFinancingEligibility.Tx(tx)
	merchantPurchaseChannelEligibilityQ := uc.merchantPurchaseChannelEligibility.Tx(tx)
	agreementQ := uc.agreement.Tx(tx)
	return policymanagementuc.CheckoutFinancingPlanRepos{
		Plans:             financingPlanQ,
		MerchantFinancing: merchantFinancingEligibilityQ,
		PurchaseChannels:  merchantPurchaseChannelEligibilityQ,
		Agreements:        agreementQ,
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

// resolveMerchantCooperationFreeze loads the effective merchant_cooperation
// Agreement and returns the identity snapshot frozen onto the allocation.
func (uc *UseCase) resolveMerchantCooperationFreeze(
	ctx context.Context,
	tx repo.Tx,
	merchant model.MerchantProfileID,
	at time.Time,
) (model.CheckoutAgreementFreeze, error) {
	const op = "decisionuc.UseCase.resolveMerchantCooperationFreeze"

	agreementQ := uc.agreement.Tx(tx)

	agreement, err := agreementQ.FindEffectiveForMerchant(
		ctx,
		merchant,
		model.MerchantCooperationAgreementType,
		at,
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return model.CheckoutAgreementFreeze{}, cerr.Conflict(
				fmt.Errorf("%s: merchant cooperation agreement is not effective", op),
			)
		}

		return model.CheckoutAgreementFreeze{}, fmt.Errorf("%s: load cooperation agreement: %w", op, err)
	}

	if !agreement.IsEffectiveAt(at) {
		return model.CheckoutAgreementFreeze{}, cerr.Conflict(
			fmt.Errorf("%s: merchant cooperation agreement is not effective", op),
		)
	}

	return model.CheckoutAgreementFreeze{
		AgreementID:              agreement.ID,
		AgreementTemplateID:      agreement.TemplateID,
		AgreementTemplateVersion: agreement.TemplateVersion,
	}, nil
}

func (uc *UseCase) checkoutAgreementFreeze(
	ctx context.Context,
	tx repo.Tx,
	input CreateInput,
	merchant model.MerchantProfileID,
	at time.Time,
) (model.CheckoutAgreementFreeze, error) {
	if input.pointAgreement != nil {
		return *input.pointAgreement, nil
	}

	return uc.resolveMerchantCooperationFreeze(ctx, tx, merchant, at)
}
