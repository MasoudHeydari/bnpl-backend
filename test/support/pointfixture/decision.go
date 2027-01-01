package pointfixture

import (
	"context"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/decisionrp"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// WithDecision creates the real audit envelope inside the fixture transaction;
// it does not bypass or duplicate the repository's lifecycle evidence guard.
func WithDecision(ctx context.Context, tx repo.Tx, event model.MerchantAcceptancePointTransition) (model.MerchantAcceptancePointTransition, error) {
	kind, outcome, reason := event.DecisionClassification()
	event.ActorType = model.AdminDecisionActorType
	event.ActorTenant = model.TenantID(uuid.New())
	event.ActorContext = model.ContextID(uuid.New())
	event.ReasonCode = reason
	event.PublicReason = "isolated lifecycle exercise"
	actor := event.Actor.UUID()
	actorID := &actor
	if event.To == model.ActiveAcceptancePointStatus {
		event.ActorType = model.SystemDecisionActorType
		event.PublicReason = ""
		actorID = nil
	}

	q := decisionrp.New().Tx(tx)
	decision, err := q.Create(
		ctx,
		kind,
		model.MerchantAcceptancePointDecisionTargetType,
		event.PointID.UUID(),
		outcome,
		[]string{reason},
		"merchant-acceptance-point-lifecycle",
		"1",
		model.IRJurisdiction,
		event.ActorType,
		actorID,
		nil,
		nil,
		nil,
		event.OccurredAt,
		event.OccurredAt,
		"",
		"",
	)
	if err != nil {
		return event, err
	}

	event.DecisionID = decision.ID
	return event, nil
}
