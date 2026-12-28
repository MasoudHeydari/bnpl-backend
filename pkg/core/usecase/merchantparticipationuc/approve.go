package merchantparticipationuc

import (
	"context"
)

// Approve approves a participation request and records an approving Decision.
//
// Approval creates the BNPL merchant profile as pending_review when none
// exists, or links the existing profile unchanged. It never activates the
// profile, enables credit kinds, or approves eligibilities: credit sales stay
// off until a valid agreement, approved eligibility, and the local BNPL status
// gates are all in place.
//
// Approve is idempotent per command id.
func (uc *UseCase) Approve(ctx context.Context, input ReviewInput) (ReviewOutput, error) {
	const op = "merchantparticipationuc.UseCase.Approve"

	return uc.review(ctx, op, "approve", input)
}
