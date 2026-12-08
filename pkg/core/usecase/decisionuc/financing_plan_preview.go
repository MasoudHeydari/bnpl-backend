package decisionuc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CheckoutFinancingPreviewInput supplies the authoritative purchase context
// already resolved by the caller. Preview neither creates a decision nor
// reserves credit.
type CheckoutFinancingPreviewInput struct {
	Kind       model.CreditKind
	Currency   model.Currency
	Amount     uint64
	OwnerID    model.CreditOwnerID
	MerchantID model.MerchantProfileID
	Channel    model.PurchaseChannel
}

// PreviewCheckoutFinancingPolicy selects the same managed policy and eligible
// financing plan as a new Decision. Historical offers are not re-evaluated
// through this method.
func (uc *UseCase) PreviewCheckoutFinancingPolicy(
	ctx context.Context,
	tx repo.Tx,
	input CheckoutFinancingPreviewInput,
) (checkout.Policy, error) {
	err := uc.managedRuntime.FenceMembership(ctx, tx)
	if err != nil {
		return nil, err
	}

	selected, _, err := uc.resolveCheckoutFinancingPlan(
		ctx,
		tx,
		input.Kind,
		input.Currency,
		input.Amount,
		input.OwnerID,
		input.MerchantID,
		input.Channel,
	)

	return selected, err
}
