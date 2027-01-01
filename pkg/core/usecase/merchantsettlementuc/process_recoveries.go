package merchantsettlementuc

import (
	"context"
)

// ProcessRecoveries dispatches or reconciles durable recovery commands. Each
// command keeps its idempotency key across ambiguous results and lease expiry.
func (uc *UseCase) ProcessRecoveries(ctx context.Context) error {
	return uc.processRecoveries(ctx, false)
}
