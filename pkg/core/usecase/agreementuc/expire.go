package agreementuc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// Expire ends an active or suspended agreement whose validity window has
// ended. It fails with a conflict while the window is still open.
func (uc *UseCase) Expire(ctx context.Context, input LifecycleInput) (Output, error) {
	return uc.applyLifecycle(ctx, input, lifecycleTransition{
		op:     "agreementuc.UseCase.Expire",
		action: "expire",
		from: []model.AgreementStatus{
			model.ActiveAgreementStatus,
			model.SuspendedAgreementStatus,
		},
		to:                 model.ExpiredAgreementStatus,
		reasonCode:         model.AgreementExpiredDecisionReason,
		requireWindowEnded: true,
	})
}
