package repaymentbatchrp

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// RecordReversalObservations appends distinct FC facts under the caller's batch
// lock and checks stable per-reversal identity. New revisions or conflicting
// payloads never erase earlier observations; exact replays insert nothing.
func RecordReversalObservations[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id uuid.UUID,
	aggregateRevision int64,
	observations []repo.RepaymentBatchReversalObservation,
	at time.Time,
) (bool, error) {
	const op = "repaymentbatchrp.RecordReversalObservations"
	if id == uuid.Nil || aggregateRevision < 1 || len(observations) == 0 || at.IsZero() {
		return false, cerr.InvalidArgument(fmt.Errorf("%s: incomplete reversal observation", op))
	}

	raw, err := json.Marshal(observations)
	if err != nil {
		return false, fmt.Errorf("%s: encode reversal observations: %w", op, err)
	}

	const query = `WITH incoming AS (
		SELECT * FROM jsonb_to_recordset($3::jsonb) AS i(
			reversal_id text, identity_fingerprint text, evidence_fingerprint text, evidence jsonb
		)
	), written AS (
		INSERT INTO repayment_batch_reversal_observations(
			batch_id, aggregate_revision, reversal_id, identity_fingerprint,
			evidence_fingerprint, evidence, created_at
		)
		SELECT $1, $2, reversal_id, identity_fingerprint, evidence_fingerprint, evidence, $4
		FROM incoming
		ON CONFLICT (batch_id, aggregate_revision, evidence_fingerprint) DO NOTHING
		RETURNING 1
	)
	SELECT (EXISTS (
		SELECT 1 FROM incoming i JOIN repayment_batch_reversal_observations old
		ON old.batch_id=$1 AND old.reversal_id=i.reversal_id
		WHERE old.identity_fingerprint <> i.identity_fingerprint
	) OR EXISTS (
		SELECT 1 FROM incoming a JOIN incoming b ON a.reversal_id=b.reversal_id
		WHERE a.identity_fingerprint <> b.identity_fingerprint
	)) AS identity_conflict, (SELECT count(*) FROM written) AS inserted`
	row, err := postgres.QueryOne[struct {
		IdentityConflict bool  `db:"identity_conflict"`
		Inserted         int64 `db:"inserted"`
	}](
		ctx,
		q,
		"record collection reversal observations",
		query,
		id,
		aggregateRevision,
		string(raw),
		at.UTC(),
	)
	if err != nil {
		return false, err
	}

	return row.IdentityConflict, nil
}

// LatestReversalRevision reads the independent immutable evidence fence. The
// batch lock prevents a concurrent observer from changing the answer before a
// newly authoritative posting commits.
func LatestReversalRevision[Q postgres.Queryer](ctx context.Context, q Q, id uuid.UUID) (int64, error) {
	const query = `SELECT COALESCE(max(aggregate_revision),0) AS revision
		FROM repayment_batch_reversal_observations WHERE batch_id=$1`
	row, err := postgres.QueryOne[struct {
		Revision int64 `db:"revision"`
	}](ctx, q, "latest collection reversal observation", query, id)
	if err != nil {
		return 0, err
	}

	return row.Revision, nil
}
