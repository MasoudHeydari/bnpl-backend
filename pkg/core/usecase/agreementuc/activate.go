package agreementuc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// Activate cuts over to an already accepted agreement once its window opens.
func (uc *UseCase) Activate(ctx context.Context, input LifecycleInput) (Output, error) {
	return uc.applyLifecycle(ctx, input, lifecycleTransition{
		op:                "agreementuc.UseCase.Activate",
		action:            "activate",
		from:              []model.AgreementStatus{model.PendingAcceptanceAgreementStatus},
		to:                model.ActiveAgreementStatus,
		reasonCode:        model.AgreementActivatedDecisionReason,
		requireAcceptance: true,
	})
}
