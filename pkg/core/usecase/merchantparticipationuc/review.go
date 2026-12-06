package merchantparticipationuc

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/event/merchantparticipation"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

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

	if input.RequestID.IsZero() {
		return ReviewOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: request id is required", op))
	}

	var output ReviewOutput

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			requestQ := uc.requests.Tx(tx)

			request, err := requestQ.LockByID(ctx, input.RequestID)
			if err != nil {
				return fmt.Errorf("%s: lock request: %w", op, err)
			}

			if request.Status == model.UnderReviewMerchantParticipationRequestStatus {
				output = ReviewOutput{Request: request, Replayed: true}

				return nil
			}

			now := uc.clock.Now().UTC()

			next, err := request.StartReview(reviewer, now)
			if err != nil {
				return reviewTransitionError(fmt.Errorf("%s: %w", op, err))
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
				return fmt.Errorf("%s: update request: %w", op, err)
			}

			output = ReviewOutput{Request: updated}

			return nil
		})
	})
	if err != nil {
		return ReviewOutput{}, err
	}

	return output, nil
}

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

// Reject rejects a participation request and records a denying Decision with
// the reviewer's reason codes. Reviewer notes are required. Reject is
// idempotent per command id.
func (uc *UseCase) Reject(ctx context.Context, input ReviewInput) (ReviewOutput, error) {
	const op = "merchantparticipationuc.UseCase.Reject"

	return uc.review(ctx, op, "reject", input)
}

func (uc *UseCase) review(
	ctx context.Context,
	op string,
	action string,
	input ReviewInput,
) (ReviewOutput, error) {
	reviewer, err := reviewerFromAuth(op, input.Auth)
	if err != nil {
		return ReviewOutput{}, err
	}

	if input.RequestID.IsZero() {
		return ReviewOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: request id is required", op))
	}

	if input.CommandID == uuid.Nil {
		return ReviewOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: command id is required", op))
	}

	err = model.ValidateDecisionReasonCodes(input.ReasonCodes)
	if err != nil {
		return ReviewOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: %w", op, err))
	}

	notes := strings.TrimSpace(input.Notes)
	if action == "reject" && notes == "" {
		return ReviewOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: review notes are required", op))
	}

	reasons := slices.Clone(input.ReasonCodes)
	slices.Sort(reasons)

	key := "merchant-participation:" + action + ":" + input.RequestID.String() + ":" + input.CommandID.String()

	fingerprint, err := uc.fingerprint(
		action + "|" + input.RequestID.String() + "|" + strings.Join(reasons, ",") + "|" + notes,
	)
	if err != nil {
		return ReviewOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	var output ReviewOutput

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			requestQ := uc.requests.Tx(tx)
			decisionQ := uc.decisions.Tx(tx)

			request, err := requestQ.LockByID(ctx, input.RequestID)
			if err != nil {
				return fmt.Errorf("%s: lock request: %w", op, err)
			}

			replay, found, err := findDecisionReplay(ctx, decisionQ, key, fingerprint)
			if err != nil {
				return err
			}

			if found {
				output = ReviewOutput{Request: request, Decision: &replay, Replayed: true}

				return nil
			}

			now := uc.clock.Now().UTC()

			var (
				next        model.MerchantParticipationRequest
				outcome     model.DecisionOutcome
				eventType   string
				reasonCodes []string
				profile     *model.MerchantProfile
			)

			if action == "approve" {
				next, err = request.Approve(reviewer, notes, now)
				outcome = model.ApprovedDecisionOutcome
				eventType = merchantparticipation.EventTypeApproved
				reasonCodes = append([]string{model.MerchantParticipationApprovedDecisionReason}, reasons...)
			} else {
				next, err = request.Reject(reviewer, notes, now)
				outcome = model.DeniedDecisionOutcome
				eventType = merchantparticipation.EventTypeRejected
				reasonCodes = reasons

				if len(reasonCodes) == 0 {
					reasonCodes = []string{model.MerchantParticipationRejectedDecisionReason}
				}
			}

			if err != nil {
				return reviewTransitionError(fmt.Errorf("%s: %w", op, err))
			}

			profileID := request.MerchantProfileID

			if action == "approve" {
				ensured, ensureErr := uc.ensurePendingProfile(ctx, tx, request, now)
				if ensureErr != nil {
					return fmt.Errorf("%s: %w", op, ensureErr)
				}

				profile = &ensured
				profileID = &ensured.ID
			}

			decision, err := recordDecision(ctx, decisionQ, decisionSpec{
				outcome:     outcome,
				targetID:    request.ID.UUID(),
				reasonCodes: reasonCodes,
				actorID:     reviewer.UUID(),
				key:         key,
				fingerprint: fingerprint,
				now:         now,
			})
			if err != nil {
				return fmt.Errorf("%s: %w", op, err)
			}

			updated, err := requestQ.UpdateReview(ctx, repo.UpdateMerchantParticipationRequestReviewParams{
				ID:                request.ID,
				Status:            next.Status,
				MerchantProfileID: profileID,
				ReviewNotes:       next.ReviewNotes,
				LastDecisionID:    &decision.ID,
				ReviewedBy:        &reviewer,
				ReviewedAt:        &now,
				UpdatedAt:         now,
			})
			if err != nil {
				return fmt.Errorf("%s: update request: %w", op, err)
			}

			err = uc.publishEvent(ctx, tx, eventType, updated, reasonCodes, now)
			if err != nil {
				return fmt.Errorf("%s: %w", op, err)
			}

			output = ReviewOutput{Request: updated, Decision: &decision, MerchantProfile: profile}

			return nil
		})
	})
	if err != nil {
		return ReviewOutput{}, err
	}

	return output, nil
}

// ensurePendingProfile links the merchant's existing BNPL profile unchanged, or
// creates one in pending_review with no funding, limits, or credit kinds. It
// never activates a profile and never enables credit sales.
func (uc *UseCase) ensurePendingProfile(
	ctx context.Context,
	tx repo.Tx,
	request model.MerchantParticipationRequest,
	now time.Time,
) (model.MerchantProfile, error) {
	const op = "merchantparticipationuc.UseCase.ensurePendingProfile"

	profileQ := uc.merchantProfile.Tx(tx)

	profile, err := profileQ.LockByMerchantID(ctx, request.ExternalMerchantID)
	if err == nil {
		return profile, nil
	}

	if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return model.MerchantProfile{}, fmt.Errorf("%s: lock merchant profile: %w", op, err)
	}

	displayName := parseReferenceSnapshot(request.MerchantReferenceSnapshot).TradeName
	if displayName == "" {
		displayName = request.ExternalMerchantID.String()
	}

	profile, err = profileQ.Create(
		ctx,
		request.ExternalMerchantID,
		displayName,
		model.PendingReviewMerchantStatus,
		[]model.FundingModel{},
		[]model.SettlementModel{},
		[]model.Currency{},
		model.HighRiskTier,
		0,
		model.Currency(""),
		0,
		model.IRJurisdiction,
		now,
		now,
	)
	if err != nil {
		return model.MerchantProfile{}, fmt.Errorf("%s: create pending profile: %w", op, err)
	}

	return profile, nil
}
