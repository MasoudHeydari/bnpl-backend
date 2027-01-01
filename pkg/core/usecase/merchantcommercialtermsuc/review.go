package merchantcommercialtermsuc

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ReviewInput identifies an immutable proposal, never a new set of profile terms.
type ReviewInput struct {
	Auth              permission.AuthContext
	CommandID         uuid.UUID
	MerchantProfileID model.MerchantProfileID
	ProposalID        model.DecisionID
	Approve           bool
	Reason            string
}

// Review records the independent checker's decision and provisions approved
// terms in the same transaction. Rejection never changes the profile.
func (uc *UseCase) Review(ctx context.Context, input ReviewInput) (Output, error) {
	const op = "merchantcommercialtermsuc.UseCase.Review"

	checker, err := requireActor(ctx, input.Auth, permission.MerchantCommercialTermsReviewAny)
	if err != nil {
		return Output{}, err
	}

	intent := reviewIntent{
		Actor: checker, ProfileID: input.MerchantProfileID, ProposalID: input.ProposalID,
		Approve: input.Approve, Reason: strings.TrimSpace(input.Reason),
	}
	if input.CommandID == uuid.Nil || intent.ProfileID.IsZero() || intent.ProposalID.IsZero() || !validReason(intent.Reason) {
		return Output{}, cerr.InvalidArgument(fmt.Errorf("%s: command, merchant profile, proposal and reason are required", op))
	}

	out, replayed, err := commandreceipt.RunInPool(
		ctx,
		uc.pool,
		uc.receipts,
		input.CommandID,
		reviewOperation,
		intent,
		func(ctx context.Context, tx repo.Tx) (Output, error) {
			return uc.reviewTx(ctx, tx, input.CommandID, intent)
		},
	)
	out.Replayed = replayed

	return out, err
}
