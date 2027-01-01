package merchantonboardingdraftrp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

var _ repo.MerchantOnboardingDraft = (*Repo)(nil)

// Repo implements the local Merchant onboarding draft store.
type Repo struct{}

// New constructs a stateless store.
func New() *Repo { return &Repo{} }

// Conn binds scoped reads to a connection.
func (*Repo) Conn(conn repo.Conn) repo.MerchantOnboardingDraftReader {
	return reader[*postgres.Conn]{db: postgres.MustConn(conn)}
}

// Tx binds write operations to an existing transaction.
func (*Repo) Tx(tx repo.Tx) repo.MerchantOnboardingDraftWriter {
	return writer{reader: reader[*postgres.Tx]{db: postgres.MustTx(tx)}}
}

type reader[Q postgres.Queryer] struct{ db Q }

type writer struct{ reader[*postgres.Tx] }

type draftRow struct {
	ID          model.MerchantOnboardingDraftID `db:"id"`
	Owner       model.ExternalMerchantID        `db:"external_merchant_id"`
	Revision    int64                           `db:"revision"`
	SealedAt    *time.Time                      `db:"sealed_at"`
	Submission  json.RawMessage                 `db:"submission_snapshot"`
	Observation json.RawMessage                 `db:"selected_channel_observation"`
	Actor       model.SubjectID                 `db:"updated_by"`
	CreatedAt   time.Time                       `db:"created_at"`
	UpdatedAt   time.Time                       `db:"updated_at"`
}

const columns = `id, external_merchant_id, revision, selected_channel_observation, submission_snapshot, sealed_at, updated_by, created_at, updated_at`

func (r draftRow) draft() (model.MerchantOnboardingDraft, error) {
	const op = "merchantonboardingdraftrp.draftRow.draft"
	var selection *model.SalesChannelSnapshot
	if len(r.Observation) > 0 {
		err := json.Unmarshal(r.Observation, &selection)
		if err != nil {
			return model.MerchantOnboardingDraft{}, fmt.Errorf("%s: decode protected channel observation: %w", op, err)
		}
	}

	var submission *model.MerchantOnboardingSubmissionSnapshot
	if len(r.Submission) > 0 {
		err := json.Unmarshal(r.Submission, &submission)
		if err != nil {
			return model.MerchantOnboardingDraft{}, fmt.Errorf("%s: decode protected submission snapshot: %w", op, err)
		}
	}

	var sealedAt *time.Time
	if r.SealedAt != nil {
		at := r.SealedAt.UTC()
		sealedAt = &at
	}

	return model.MerchantOnboardingDraft{
		ID: r.ID, ExternalMerchant: r.Owner, Revision: r.Revision, Selection: selection,
		Submission: submission, SealedAt: sealedAt,
		UpdatedBy: r.Actor, CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
	}, nil
}

func (q reader[Q]) GetByMerchant(ctx context.Context, owner model.ExternalMerchantID) (model.MerchantOnboardingDraft, error) {
	const query = `SELECT ` + columns + ` FROM merchant_onboarding_drafts WHERE external_merchant_id=$1
		ORDER BY (sealed_at IS NULL) DESC, updated_at DESC, id DESC LIMIT 1`
	r, err := postgres.QueryOne[draftRow](
		ctx,
		q.db,
		"read merchant onboarding draft",
		query,
		owner,
	)
	if err != nil {
		return model.MerchantOnboardingDraft{}, err
	}

	return r.draft()
}

func (q reader[Q]) GetByID(ctx context.Context, owner model.ExternalMerchantID, id model.MerchantOnboardingDraftID) (model.MerchantOnboardingDraft, error) {
	const op = "merchantonboardingdraftrp.GetByID"
	const query = `SELECT ` + columns + ` FROM merchant_onboarding_drafts WHERE external_merchant_id=$1 AND id=$2`

	r, err := postgres.QueryOne[draftRow](
		ctx,
		q.db,
		op,
		query,
		owner,
		id,
	)
	if err != nil {
		return model.MerchantOnboardingDraft{}, err
	}

	return r.draft()
}

func (q reader[Q]) GetSealedByChannel(
	ctx context.Context,
	owner model.ExternalMerchantID,
	channel model.ExternalSalesChannelID,
	destinationRevision string,
) (model.MerchantOnboardingDraft, error) {
	const op = "merchantonboardingdraftrp.GetSealedByChannel"
	const query = `SELECT ` + columns + ` FROM merchant_onboarding_drafts
		WHERE external_merchant_id=$1 AND selected_channel_id=$2 AND sealed_at IS NOT NULL
		AND submission_snapshot #>> '{Channel,DestinationRevision}' = $3
		LIMIT 2`

	rows, err := postgres.QueryAll[draftRow](
		ctx,
		q.db,
		op,
		query,
		owner,
		channel,
		destinationRevision,
	)
	if err != nil {
		return model.MerchantOnboardingDraft{}, err
	}

	if len(rows) == 0 {
		return model.MerchantOnboardingDraft{}, cerr.ResourceNotFound(model.ErrOnboardingDraftChanged)
	}

	if len(rows) != 1 {
		// The unscoped direct Point API cannot choose the review of a later
		// unrelated application. Explicit Application Advance remains available.
		return model.MerchantOnboardingDraft{}, cerr.Conflict(model.ErrOnboardingDraftChanged)
	}

	return rows[0].draft()
}

func (q writer) Insert(ctx context.Context, draft model.MerchantOnboardingDraft) (model.MerchantOnboardingDraft, error) {
	const query = `INSERT INTO merchant_onboarding_drafts (id, external_merchant_id, updated_by, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$4) ON CONFLICT (external_merchant_id) WHERE sealed_at IS NULL DO NOTHING RETURNING ` + columns
	if draft.Revision != 1 || draft.Selection != nil {
		return model.MerchantOnboardingDraft{}, model.ErrInvalidOnboardingDraft
	}

	r, err := postgres.QueryOne[draftRow](
		ctx,
		q.db,
		"insert merchant onboarding draft",
		query,
		draft.ID,
		draft.ExternalMerchant,
		draft.UpdatedBy,
		draft.CreatedAt,
	)
	if err != nil {
		return model.MerchantOnboardingDraft{}, err
	}

	return r.draft()
}

func (q writer) SelectChannel(ctx context.Context, selection repo.MerchantOnboardingDraftSelection) (model.MerchantOnboardingDraft, error) {
	const op = "merchantonboardingdraftrp.SelectChannel"
	const query = `UPDATE merchant_onboarding_drafts SET revision=revision+1, selected_channel_id=$4,
		selected_channel_observation=$5, updated_by=$6, updated_at=$7
		WHERE id=$1 AND external_merchant_id=$2 AND revision=$3 AND updated_at <= $7 AND sealed_at IS NULL
		RETURNING ` + columns

	if selection.DraftID.IsZero() || selection.ExpectedRevision < 1 || selection.Actor.IsZero() || selection.At.IsZero() {
		return model.MerchantOnboardingDraft{}, model.ErrInvalidOnboardingDraft
	}

	err := selection.Observation.ValidateBinding(selection.Owner, selection.ChannelID)
	if err != nil {
		return model.MerchantOnboardingDraft{}, err
	}

	encoded, err := json.Marshal(selection.Observation)
	if err != nil {
		return model.MerchantOnboardingDraft{}, fmt.Errorf("%s: encode channel observation: %w", op, err)
	}

	r, err := postgres.QueryOne[draftRow](
		ctx,
		q.db,
		op,
		query,
		selection.DraftID,
		selection.Owner,
		selection.ExpectedRevision,
		selection.ChannelID,
		encoded,
		selection.Actor,
		selection.At,
	)
	if err != nil {
		if held := draftChannelSuspensionError(err); held != nil {
			return model.MerchantOnboardingDraft{}, held
		}
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return model.MerchantOnboardingDraft{}, cerr.Conflict(model.ErrInvalidOnboardingDraft)
		}

		return model.MerchantOnboardingDraft{}, err
	}

	return r.draft()
}

func (q writer) Seal(
	ctx context.Context,
	snapshot model.MerchantOnboardingSubmissionSnapshot,
	actor model.SubjectID,
	at time.Time,
) (model.MerchantOnboardingDraft, error) {
	const op = "merchantonboardingdraftrp.Seal"
	const query = `UPDATE merchant_onboarding_drafts SET submission_snapshot=$4, sealed_at=$5,
		updated_at=$5, updated_by=$6
		WHERE id=$1 AND external_merchant_id=$2 AND revision=$3 AND updated_at <= $5
		AND sealed_at IS NULL AND selected_channel_id IS NOT NULL RETURNING ` + columns

	if snapshot.DraftID.IsZero() || snapshot.Merchant.IsZero() || snapshot.Revision < 1 || actor.IsZero() || at.IsZero() {
		return model.MerchantOnboardingDraft{}, model.ErrInvalidOnboardingDraft
	}

	payload, err := json.Marshal(snapshot)
	if err != nil {
		return model.MerchantOnboardingDraft{}, fmt.Errorf("%s: encode final snapshot: %w", op, err)
	}

	r, err := postgres.QueryOne[draftRow](
		ctx,
		q.db,
		op,
		query,
		snapshot.DraftID,
		snapshot.Merchant,
		snapshot.Revision,
		payload,
		at,
		actor,
	)
	if err != nil {
		if held := draftChannelSuspensionError(err); held != nil {
			return model.MerchantOnboardingDraft{}, held
		}
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return model.MerchantOnboardingDraft{}, cerr.Conflict(model.ErrOnboardingDraftChanged)
		}

		return model.MerchantOnboardingDraft{}, err
	}

	return r.draft()
}

// draftChannelSuspensionError preserves a specific, authoritative database
// hold rejection without treating unrelated validation or retryable failures
// as administrative restrictions.
func draftChannelSuspensionError(err error) error {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != pgerrcode.CheckViolation || pgErr.ConstraintName != "guard_merchant_onboarding_draft" {
		return nil
	}
	const key = "error.point_channel_administratively_suspended"
	return cerr.NewPublic(cerr.CodeConflict, key, errors.Join(model.ErrAdministrativePointSuspension, err), cerr.Details{
		Violations: []cerr.Violation{{Code: "POINT_CHANNEL_ADMINISTRATIVELY_SUSPENDED", MessageKey: key}},
	})
}
