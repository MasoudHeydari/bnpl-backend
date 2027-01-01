package merchantparticipationuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// Suspend disables new participation, without altering existing obligations,
// accepted agreements, or eligibility history.
func (uc *UseCase) Suspend(ctx context.Context, input ActivationInput) (ReviewOutput, error) {
	if !input.OutletID.IsZero() {
		return ReviewOutput{}, cerr.InvalidArgument(fmt.Errorf("suspension does not accept an outlet"))
	}

	return uc.changeParticipationStatus(ctx, input, model.SuspendedMerchantStatus)
}
