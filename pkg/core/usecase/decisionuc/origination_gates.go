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
// eligibility for the frozen plan, purchase-channel eligibility, and an
// effective merchant_cooperation agreement. Confirm uses this so a plan or
// channel that was revoked after Decision creation cannot still activate.
func (uc *UseCase) frozenOriginationGatesStillHonorable(
	ctx context.Context,
	tx repo.Tx,
	allocation model.CheckoutDecisionAllocation,
	at time.Time,
) (bool, error) {
	const op = "decisionuc.UseCase.frozenOriginationGatesStillHonorable"

	if allocation.FinancingPlanID.IsZero() {
		return false, fmt.Errorf("%s: allocation financing_plan_id is required", op)
	}

	if !allocation.PurchaseChannel.IsValid() {
		return false, fmt.Errorf("%s: allocation purchase_channel is required", op)
	}

	financingQ := uc.merchantFinancingEligibility.Tx(tx)
	channelQ := uc.merchantPurchaseChannelEligibility.Tx(tx)
	agreementQ := uc.agreement.Tx(tx)

	financing, err := financingQ.GetByMerchantAndPlan(
		ctx,
		allocation.MerchantProfileID,
		allocation.FinancingPlanID,
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return false, nil
		}

		return false, fmt.Errorf("%s: load financing eligibility: %w", op, err)
	}

	if !financing.IsApproved() {
		return false, nil
	}

	channel, err := channelQ.GetByMerchantAndChannel(
		ctx,
		allocation.MerchantProfileID,
		allocation.PurchaseChannel,
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return false, nil
		}

		return false, fmt.Errorf("%s: load channel eligibility: %w", op, err)
	}

	if !channel.IsApproved() {
		return false, nil
	}

	agreement, err := agreementQ.FindEffectiveForMerchant(
		ctx,
		allocation.MerchantProfileID,
		model.MerchantCooperationAgreementType,
		at,
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return false, nil
		}

		return false, fmt.Errorf("%s: load cooperation agreement: %w", op, err)
	}

	return agreement.IsEffectiveAt(at), nil
}
