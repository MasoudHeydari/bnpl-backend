package merchantparticipationuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const pointLifecycleDecisionPolicyID = "merchant-acceptance-point-lifecycle"

// recordPointDecision persists the common immutable Decision envelope first.
// The caller persists the specialized lifecycle outcome in the same transaction.
func (u *OnboardingDrafts) recordPointDecision(
	ctx context.Context,
	tx repo.Tx,
	event *model.MerchantAcceptancePointTransition,
	actorType model.DecisionActorType,
	actor onboardingCommandActor,
	publicReason string,
	internalNote string,
	priorDecision *model.DecisionID,
) error {
	const op = "merchantparticipationuc.OnboardingDrafts.recordPointDecision"

	kind, outcome, code := event.DecisionClassification()
	if code == "" || actor.SubjectID.IsZero() || actor.Tenant.IsZero() || actor.Context.IsZero() || actor.SubjectID != event.Actor {
		return model.ErrInvalidAcceptancePointTransition
	}

	var actorID *uuid.UUID
	if actorType != model.SystemDecisionActorType {
		id := actor.SubjectID.UUID()
		actorID = &id
	}

	decisionQ := u.decisions.Tx(tx)
	decision, err := decisionQ.Create(
		ctx,
		kind,
		model.MerchantAcceptancePointDecisionTargetType,
		event.PointID.UUID(),
		outcome,
		[]string{code},
		pointLifecycleDecisionPolicyID,
		"1",
		model.IRJurisdiction,
		actorType,
		actorID,
		priorDecision,
		nil,
		nil,
		event.OccurredAt,
		event.OccurredAt,
		"",
		"",
	)
	if err != nil {
		return fmt.Errorf("%s: persist lifecycle decision: %w", op, err)
	}

	event.DecisionID = decision.ID
	event.ActorType = actorType
	event.ActorTenant = actor.Tenant
	event.ActorContext = actor.Context
	event.ReasonCode = code
	event.PublicReason = publicReason
	event.InternalNote = internalNote

	return nil
}
