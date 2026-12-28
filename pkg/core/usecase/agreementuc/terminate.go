package agreementuc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// Terminate ends a draft, pending, active, or suspended agreement. Termination
// is final; the stored document and acceptances stay readable.
func (uc *UseCase) Terminate(ctx context.Context, input LifecycleInput) (Output, error) {
	return uc.applyLifecycle(ctx, input, lifecycleTransition{
		op:     "agreementuc.UseCase.Terminate",
		action: "terminate",
		from: []model.AgreementStatus{
			model.DraftAgreementStatus,
			model.PendingAcceptanceAgreementStatus,
			model.ActiveAgreementStatus,
			model.SuspendedAgreementStatus,
		},
		to:         model.TerminatedAgreementStatus,
		reasonCode: model.AgreementTerminatedDecisionReason,
	})
}
