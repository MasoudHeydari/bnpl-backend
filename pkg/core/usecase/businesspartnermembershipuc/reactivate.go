package businesspartnermembershipuc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// Reactivate clears the membership suspension only.
//
// It deliberately does not read or modify customer restrictions: collections
// and other credit usage restrictions keep blocking new credit through their
// own guard after the membership is active again.
func (uc *UseCase) Reactivate(ctx context.Context, input MembershipInput) (Output, error) {
	return uc.applyDecidedTransition(ctx, input, decidedTransition{
		op:     "businesspartnermembershipuc.UseCase.Reactivate",
		action: "reactivate",
		from: []model.BusinessPartnerMembershipStatus{
			model.SuspendedBusinessPartnerMembershipStatus,
		},
		to:           model.ActiveBusinessPartnerMembershipStatus,
		decisionType: model.RestrictionDecisionType,
		outcome:      model.UnrestrictedDecisionOutcome,
		reasonCode:   model.MembershipReactivatedDecisionReason,
	})
}
