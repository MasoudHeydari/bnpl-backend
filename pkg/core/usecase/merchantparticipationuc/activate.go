package merchantparticipationuc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// Activate enables the BNPL participation gate alone. It never grants any
// financing product, channel, funding model or merchant-declared terms.
func (uc *UseCase) Activate(ctx context.Context, input ActivationInput) (ReviewOutput, error) {
	return uc.changeParticipationStatus(ctx, input, model.ActiveMerchantStatus)
}
