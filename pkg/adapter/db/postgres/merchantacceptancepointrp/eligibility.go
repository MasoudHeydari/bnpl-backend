package merchantacceptancepointrp

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func (q queryer[Q]) LatestEligibility(
	ctx context.Context, scope model.PointEligibilityScope,
) (model.PointEligibilityEvent, error) {
	const op = "merchantacceptancepointrp.LatestEligibility"
	const query = `SELECT status, source, revision, actor_subject_id, command_id, occurred_at
		FROM merchant_point_eligibility_history
		WHERE merchant_profile_id = $1 AND acceptance_point_id = $2
			AND financing_plan_id = $3 AND financing_plan_version_id = $4 AND channel = 'payment_link'
		ORDER BY revision DESC LIMIT 1`
	type row struct {
		Status     model.EligibilityStatus      `db:"status"`
		Source     model.PointEligibilitySource `db:"source"`
		Revision   int64                        `db:"revision"`
		Actor      model.SubjectID              `db:"actor_subject_id"`
		CommandID  uuid.UUID                    `db:"command_id"`
		OccurredAt time.Time                    `db:"occurred_at"`
	}
	value, err := postgres.QueryOne[row](
		ctx,
		q.db,
		op,
		query,
		scope.MerchantProfileID,
		scope.AcceptancePointID,
		scope.PlanID,
		scope.PlanVersionID,
	)
	if err != nil {
		return model.PointEligibilityEvent{}, err
	}

	return model.PointEligibilityEvent{
		Scope: scope, Status: value.Status, Source: value.Source, Revision: value.Revision,
		Actor: value.Actor, CommandID: value.CommandID, OccurredAt: value.OccurredAt.UTC(),
	}, nil
}

// RecordEligibility requires the caller to hold the merchant profile fence.
func (q txQueryer) RecordEligibility(ctx context.Context, event model.PointEligibilityEvent) error {
	const op = "merchantacceptancepointrp.RecordEligibility"
	const query = `INSERT INTO merchant_point_eligibility_history (
		merchant_profile_id, acceptance_point_id, financing_plan_id, financing_plan_version_id,
		channel, status, source, revision, actor_subject_id, command_id, occurred_at
	) VALUES ($1,$2,$3,$4,'payment_link',$5,$6,$7,$8,$9,$10) RETURNING revision`
	type row struct {
		Revision int64 `db:"revision"`
	}
	_, err := postgres.QueryOne[row](
		ctx,
		q.db,
		op,
		query,
		event.Scope.MerchantProfileID,
		event.Scope.AcceptancePointID,
		event.Scope.PlanID,
		event.Scope.PlanVersionID,
		event.Status,
		event.Source,
		event.Revision,
		event.Actor,
		event.CommandID,
		event.OccurredAt,
	)
	return err
}
