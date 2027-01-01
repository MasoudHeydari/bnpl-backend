package collectionpayment

import paymentlimitsv1 "github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/paymentlimits/v1"

// ValidateNewPaymentLimits checks new admission only. Get/replay/accounting
// must still process existing immutable snapshots without applying new limits.
func (p Plan) ValidateNewPaymentLimits() error {
	if err := paymentlimitsv1.ValidateAmount(p.Currency, p.TotalMinor); err != nil {
		return err
	}

	if err := paymentlimitsv1.ValidateItemCount(len(p.Items)); err != nil {
		return err
	}

	components, allocations := 0, 0
	for _, item := range p.Items {
		components += len(item.Components)
		if err := paymentlimitsv1.ValidateComponentCounts(len(item.Components), components); err != nil {
			return err
		}

		for _, component := range item.Components {
			allocations += len(component.Allocations)
			if err := paymentlimitsv1.ValidateAllocationCounts(len(component.Allocations), allocations); err != nil {
				return err
			}
		}
	}

	return nil
}
