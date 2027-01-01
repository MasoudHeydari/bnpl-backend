package merchantparticipationuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const onboardingApplicationDecisionPolicyID = "merchant-onboarding-review"

// recordApplicationReviewDecision preserves independent application governance.
// Technical retry/clearing events are not new eligibility Decisions.
func (u *OnboardingDrafts) recordApplicationReviewDecision(
	ctx context.Context,
	tx repo.Tx,
	event *model.OnboardingApplicationReview,
	prior model.OnboardingApplicationReview,
) error {
	const op = "merchantparticipationuc.OnboardingDrafts.recordApplicationReviewDecision"

	outcome, governed := event.DecisionOutcome()
	if !governed {
		return nil
	}

	var actorID *uuid.UUID
	if event.ActorType == model.AdminDecisionActorType {
		id := event.Actor.UUID()
		actorID = &id
	}

	decisionsQ := u.decisions.Tx(tx)
	decision, err := decisionsQ.Create(
		ctx,
		model.EligibilityDecisionType,
		model.MerchantOnboardingDraftDecisionTargetType,
		event.DraftID.UUID(),
		outcome,
		[]string{event.ReasonCode},
		onboardingApplicationDecisionPolicyID,
		"1",
		model.IRJurisdiction,
		event.ActorType,
		actorID,
		prior.DecisionID,
		nil,
		nil,
		event.OccurredAt,
		event.OccurredAt,
		"",
		"",
	)
	if err != nil {
		return fmt.Errorf("%s: persist application decision: %w", op, err)
	}

	event.DecisionID = &decision.ID
	return nil
}
