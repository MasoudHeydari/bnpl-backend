package merchantreferenceuc

import (
	"context"
)

// ProcessOutletLifecycle refreshes one outlet projection.
func (uc *UseCase) ProcessOutletLifecycle(ctx context.Context, input LifecycleInput) error {
	input.InvalidateOutlets = false
	input.SingleOutletOnly = true
	return uc.process(ctx, input)
}
