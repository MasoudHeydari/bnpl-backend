package businesspartnermembershipuc

import (
	"context"
)

// RequestTermination starts the drain and captures the actual source state.
// Only an active membership loses purchase permission at this step.
func (uc *UseCase) RequestTermination(ctx context.Context, input MembershipInput) (Output, error) {
	return uc.moveTerminationRequest(ctx, input, false)
}
