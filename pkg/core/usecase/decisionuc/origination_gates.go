package decisionuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// frozenOriginationGatesStillHonorable re-checks Phase 3 merchant financing
// eligibility for the frozen plan, purchase-channel eligibility, and the frozen
// merchant_cooperation agreement identity. Confirm uses this so a plan, channel,
// or agreement that changed after Decision creation cannot silently activate.
func (uc *UseCase) frozenOriginationGatesStillHonorable(
	ctx context.Context,
	tx repo.Tx,
	allocation model.CheckoutDecisionAllocation,
	version model.FinancingPlanVersion,
	at time.Time,
) (bool, string, error) {
	const op = "decisionuc.UseCase.frozenOriginationGatesStillHonorable"

	if allocation.FinancingPlanID.IsZero() {
		return false, "", fmt.Errorf("%s: allocation financing_plan_id is required", op)
	}

	if !allocation.PurchaseChannel.IsValid() {
		return false, "", fmt.Errorf("%s: allocation purchase_channel is required", op)
	}

	if allocation.AgreementID.IsZero() {
		return false, "", fmt.Errorf("%s: allocation agreement_id is required", op)
	}

	financingQ := uc.merchantFinancingEligibility.Tx(tx)
	channelQ := uc.merchantPurchaseChannelEligibility.Tx(tx)
	agreementQ := uc.agreement.Tx(tx)

	financing, err := financingQ.GetByMerchantAndPlanVersion(
		ctx,
		allocation.MerchantProfileID,
		allocation.FinancingPlanID,
		allocation.FinancingPlanVersionID,
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return false, offerInvalidReasonNewCreditRestricted, nil
		}

		return false, "", fmt.Errorf("%s: load financing eligibility: %w", op, err)
	}

	if !financing.AllowsVersion(allocation.MerchantProfileID, allocation.FinancingPlanID, allocation.FinancingPlanVersionID) {
		return false, offerInvalidReasonNewCreditRestricted, nil
	}

	channel, err := channelQ.GetByMerchantAndChannel(
		ctx,
		allocation.MerchantProfileID,
		allocation.PurchaseChannel,
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return false, offerInvalidReasonNewCreditRestricted, nil
		}

		return false, "", fmt.Errorf("%s: load channel eligibility: %w", op, err)
	}

	if !channel.IsApproved() {
		return false, offerInvalidReasonNewCreditRestricted, nil
	}

	frozen, err := agreementQ.GetByID(ctx, allocation.AgreementID)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return false, offerInvalidReasonAgreementChanged, nil
		}

		return false, "", fmt.Errorf("%s: load frozen cooperation agreement: %w", op, err)
	}

	if !frozen.IsEffectiveAt(at) {
		return false, offerInvalidReasonAgreementChanged, nil
	}

	frozenIdentity := model.CheckoutAgreementFreeze{
		AgreementID:              frozen.ID,
		AgreementTemplateID:      frozen.TemplateID,
		AgreementTemplateVersion: frozen.TemplateVersion,
	}
	if !allocation.AgreementFreeze().SameIdentityAs(frozenIdentity) {
		return false, offerInvalidReasonAgreementChanged, nil
	}

	current, err := agreementQ.FindEffectiveForMerchant(
		ctx,
		allocation.MerchantProfileID,
		model.MerchantCooperationAgreementType,
		at,
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return false, offerInvalidReasonAgreementChanged, nil
		}

		return false, "", fmt.Errorf("%s: load current cooperation agreement: %w", op, err)
	}

	currentIdentity := model.CheckoutAgreementFreeze{
		AgreementID:              current.ID,
		AgreementTemplateID:      current.TemplateID,
		AgreementTemplateVersion: current.TemplateVersion,
	}
	if !allocation.AgreementFreeze().SameIdentityAs(currentIdentity) {
		// Merchant now has a different effective agreement — Confirm must not
		// silently honor the offer under new terms.
		return false, offerInvalidReasonAgreementChanged, nil
	}

	if _, err := current.MerchantTerms(); err != nil {
		return false, "", fmt.Errorf("%s: invalid current merchant agreement snapshot: %w", op, err)
	}

	if !agreementIncludesOfferPlan(current, allocation, version) {
		return false, offerInvalidReasonAgreementChanged, nil
	}

	return true, "", nil
}

func agreementIncludesOfferPlan(agreement model.Agreement, allocation model.CheckoutDecisionAllocation, version model.FinancingPlanVersion) bool {
	_, err := agreement.RequireMerchantPlan(allocation.PurchaseChannel, allocation.Currency, version)
	return err == nil
}
