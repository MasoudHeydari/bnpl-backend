package merchantreferenceuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
)

// ProcessParticipationLifecycle refreshes merchant + outlet projections after a
// Merchant participation wake-up. Participation itself is BNPL-owned: the event
// is only a refresh trigger, no participation snapshot is read or fenced, and no
// BNPL accounts are created.
func (uc *UseCase) ProcessParticipationLifecycle(ctx context.Context, input LifecycleInput) error {
	if input.RequestID.IsZero() {
		return fmt.Errorf("merchantreferenceuc.ProcessParticipationLifecycle: missing request ID: %w", merchant.ErrBlocked)
	}

	input.InvalidateOutlets = true
	input.SingleOutletOnly = false
	return uc.process(ctx, input)
}
