package merchantparticipationuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// StartReviewInput picks a request up for review.
type StartReviewInput struct {
	// CommandID is retained across retries of this command.
	CommandID uuid.UUID

	// Auth is the trusted gateway authentication context of the reviewer.
	Auth permission.AuthContext

	// RequestID identifies the request.
	RequestID model.MerchantParticipationRequestID
}

// StartReview moves a submitted request to under_review.
//
// Starting a review that is already under way is idempotent and returns the
// request unchanged. It records no Decision.
func (uc *UseCase) StartReview(ctx context.Context, input StartReviewInput) (ReviewOutput, error) {
	const op = "merchantparticipationuc.UseCase.StartReview"

	reviewer, err := reviewerFromAuth(op, input.Auth)
	if err != nil {
		return ReviewOutput{}, err
	}

	if input.RequestID.IsZero() || input.CommandID == uuid.Nil {
		return ReviewOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: request id and command id are required", op))
	}

	operation := "merchant_participation.review.v1"
	intent := reviewIntent{Actor: reviewer, Tenant: input.Auth.TenantID, Context: input.Auth.ContextID, RequestID: input.RequestID}
	replay, found, err := commandreceipt.Read[ReviewOutput](
		ctx,
		uc.pool,
		uc.commandReceipts,
		input.CommandID,
		operation,
		intent,
	)
	if err != nil {
		return ReviewOutput{}, err
	}

	if found {
		replay.Replayed = true
		return replay, nil
	}

	var snapshot referenceSnapshot
	if true {
		snapshot, err = uc.currentReviewReference(ctx, input.RequestID)
		if err != nil {
			return ReviewOutput{}, err
		}
	}

	output, replayed, err := commandreceipt.RunInPool(
		ctx,
		uc.pool,
		uc.commandReceipts,
		input.CommandID,
		operation,
		intent,
		func(ctx context.Context, tx repo.Tx) (ReviewOutput, error) {
			requestQ := uc.requests.Tx(tx)

			request, err := requestQ.LockByID(ctx, input.RequestID)
			if err != nil {
				return ReviewOutput{}, fmt.Errorf("%s: lock request: %w", op, err)
			}

			if snapshot.ExternalMerchantID != request.ExternalMerchantID {
				return ReviewOutput{}, fmt.Errorf("%s: prepared reference no longer belongs to request", op)
			}

			if request.MerchantProfileID != nil {
				merchantProfileQ := uc.merchantProfile.Tx(tx)
				if _, err := merchantProfileQ.LockByID(ctx, *request.MerchantProfileID); err != nil {
					return ReviewOutput{}, err
				}
			}

			versionsQ := uc.versions.Tx(tx)
			if err := snapshot.requireCurrent(ctx, versionsQ); err != nil {
				return ReviewOutput{}, err
			}

			now := uc.clock.Now().UTC()

			next, err := request.StartReview(reviewer, now)
			if err != nil {
				return ReviewOutput{}, reviewTransitionError(fmt.Errorf("%s: %w", op, err))
			}

			updated, err := requestQ.UpdateReview(ctx, repo.UpdateMerchantParticipationRequestReviewParams{
				ID:                request.ID,
				Status:            next.Status,
				MerchantProfileID: request.MerchantProfileID,
				ReviewNotes:       next.ReviewNotes,
				LastDecisionID:    request.LastDecisionID,
				ReviewedBy:        &reviewer,
				ReviewedAt:        &now,
				UpdatedAt:         now,
			})
			if err != nil {
				return ReviewOutput{}, fmt.Errorf("%s: update request: %w", op, err)
			}

			return ReviewOutput{Request: updated}, nil
		},
	)
	output.Replayed = replayed
	return output, err
}
