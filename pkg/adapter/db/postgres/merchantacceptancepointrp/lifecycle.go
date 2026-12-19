package merchantacceptancepointrp

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func (q txQueryer) RecordTransition(ctx context.Context, event model.MerchantAcceptancePointTransition) error {
	const op = "merchantacceptancepointrp.RecordTransition"
	const query = `INSERT INTO merchant_acceptance_point_lifecycle (
		acceptance_point_id, merchant_profile_id, revision, from_status, to_status,
		actor_subject_id, command_id, occurred_at
	) VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING revision`
	type result struct {
		Revision int64 `db:"revision"`
	}

	_, err := postgres.QueryOne[result](
		ctx,
		q.db,
		op,
		query,
		event.PointID,
		event.MerchantProfileID,
		event.Revision,
		event.From,
		event.To,
		event.Actor,
		event.CommandID,
		event.OccurredAt,
	)
	return err
}
