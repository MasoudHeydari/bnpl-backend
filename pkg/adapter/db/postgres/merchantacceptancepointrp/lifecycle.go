package merchantacceptancepointrp

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func (q queryer[Q]) LifecycleCommand(
	ctx context.Context,
	profileID model.MerchantProfileID,
	pointID model.MerchantAcceptancePointID,
	revision int64,
) (uuid.UUID, error) {
	const op = "merchantacceptancepointrp.LifecycleCommand"
	const query = `SELECT command_id FROM merchant_acceptance_point_lifecycle
		WHERE merchant_profile_id=$1 AND acceptance_point_id=$2 AND revision=$3`
	type result struct {
		CommandID uuid.UUID `db:"command_id"`
	}

	row, err := postgres.QueryOne[result](
		ctx,
		q.db,
		op,
		query,
		profileID,
		pointID,
		revision,
	)
	if err != nil {
		return uuid.Nil, err
	}

	return row.CommandID, nil
}

func (q txQueryer) RecordTransition(ctx context.Context, event model.MerchantAcceptancePointTransition) error {
	const op = "merchantacceptancepointrp.RecordTransition"
	const query = `INSERT INTO merchant_acceptance_point_lifecycle (
		acceptance_point_id, merchant_profile_id, revision, from_status, to_status,
		actor_subject_id, command_id, occurred_at, activation_evidence,
		actor_type, actor_tenant_id, actor_context_id, decision_id, reason_code, public_reason, internal_note
	) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16) RETURNING revision`
	type result struct {
		Revision int64 `db:"revision"`
	}

	// Share the merchant row fence with point checkout preparation. Do not
	// grant UPDATE on the immutable point just to lock its lifecycle.
	merchantQ := merchantprofilerp.New().Tx(q.db)
	_, err := merchantQ.LockByID(ctx, event.MerchantProfileID)
	if err != nil {
		return fmt.Errorf("%s: lock merchant lifecycle: %w", op, err)
	}

	var activation json.RawMessage
	if event.Activation != nil {
		point, err := q.GetByID(ctx, event.MerchantProfileID, event.PointID)
		if err != nil {
			return fmt.Errorf("%s: read point activation scope: %w", op, err)
		}

		candidate, err := point.NewActivation(*event.Activation, event.Actor, event.CommandID, event.OccurredAt)
		if err != nil {
			return fmt.Errorf("%s: validate point activation: %w", op, err)
		}

		if event.Revision != candidate.Revision || event.From != candidate.From || event.To != candidate.To {
			return model.ErrInvalidAcceptancePointTransition
		}

		activation, err = json.Marshal(candidate.Activation)
		if err != nil {
			return fmt.Errorf("%s: encode point activation: %w", op, err)
		}
	}

	_, err = postgres.QueryOne[result](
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
		activation,
		event.ActorType,
		event.ActorTenant,
		event.ActorContext,
		event.DecisionID,
		event.ReasonCode,
		event.PublicReason,
		event.InternalNote,
	)
	return err
}

// ReadCurrentActivation returns the exact currently active evidence scoped
// to this Merchant and Point. After suspension or termination it returns
// not found, not the last historical active event.
func (*Repo) ReadCurrentActivation(
	ctx context.Context,
	tx repo.Tx,
	scope model.MerchantPointPaymentLinkScope,
) (model.PointActivationEvidence, error) {
	const op = "merchantacceptancepointrp.ReadCurrentActivation"
	const query = `SELECT latest.activation_evidence
		FROM merchant_acceptance_points p
		JOIN LATERAL (
			SELECT e.to_status, e.activation_evidence
			FROM merchant_acceptance_point_lifecycle e WHERE e.acceptance_point_id = p.id
			ORDER BY e.revision DESC LIMIT 1
		) latest ON latest.to_status = 'active'
		WHERE p.id = $1 AND p.merchant_profile_id = $2 AND p.external_merchant_id = $3
		AND NOT bnpl.merchant_point_channel_held(p.external_merchant_id,p.external_sales_channel_id)
		AND COALESCE((latest.activation_evidence->>'channel_suspension_generation')::bigint,0)
			= bnpl.merchant_point_channel_generation(p.external_merchant_id,p.external_sales_channel_id)`

	type activationRow struct {
		Evidence json.RawMessage `db:"activation_evidence"`
	}

	row, err := postgres.QueryOne[activationRow](
		ctx,
		postgres.MustTx(tx),
		op,
		query,
		scope.AcceptancePointID,
		scope.MerchantProfileID,
		scope.ExternalMerchantID,
	)
	if err != nil {
		return model.PointActivationEvidence{}, err
	}

	var evidence model.PointActivationEvidence
	err = json.Unmarshal(row.Evidence, &evidence)
	if err != nil {
		return model.PointActivationEvidence{}, fmt.Errorf("%s: decode point activation: %w", op, err)
	}

	return evidence, nil
}
