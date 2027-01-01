package merchantreferenceuc

import (
	"context"
)

// ProcessMerchantLifecycle refreshes the merchant projection and all outlets.
func (uc *UseCase) ProcessMerchantLifecycle(ctx context.Context, input LifecycleInput) error {
	input.InvalidateOutlets = true
	input.SingleOutletOnly = false
	return uc.process(ctx, input)
}
