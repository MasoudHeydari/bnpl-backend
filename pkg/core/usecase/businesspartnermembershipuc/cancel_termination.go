package businesspartnermembershipuc

import (
	"context"
)

// CancelTermination restores only the persisted source status. It never
// clears an independent restriction or turns a suspension into activation.
func (uc *UseCase) CancelTermination(ctx context.Context, input MembershipInput) (Output, error) {
	return uc.moveTerminationRequest(ctx, input, true)
}
