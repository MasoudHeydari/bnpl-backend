package merchantsettlementuc

import (
	"context"
)

// ReconcileRecoveries observes previously claimed recovery operations without
// dispatching new financial recovery instructions.
func (uc *UseCase) ReconcileRecoveries(ctx context.Context) error {
	return uc.processRecoveries(ctx, true)
}
