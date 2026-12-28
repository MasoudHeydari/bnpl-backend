package merchantparticipationuc

import (
	"context"
)

// Reject rejects a participation request and records a denying Decision with
// the reviewer's reason codes. Reviewer notes are required. Reject is
// idempotent per command id.
func (uc *UseCase) Reject(ctx context.Context, input ReviewInput) (ReviewOutput, error) {
	const op = "merchantparticipationuc.UseCase.Reject"

	return uc.review(ctx, op, "reject", input)
}
