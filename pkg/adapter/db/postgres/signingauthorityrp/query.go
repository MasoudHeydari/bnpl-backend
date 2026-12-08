package signingauthorityrp

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// signingAuthorityColumns is the shared projection used by all queries.
const signingAuthorityColumns = `
	id,
	subject_id,
	party_type,
	party_id,
	title,
	authority_scope,
 scope,
 evidence_sha256,
 evidence_source,
 submitted_by,
 supersedes_id,
	valid_from,
	valid_to,
	evidence_reference,
	evidence_storage_key,
	status,
 validated_by,
 validated_at,
	reviewed_by,
	reviewed_at,
	last_decision_id,
	created_at,
	updated_at
`

// Create inserts a new pending_review authority and returns the persisted row.
func Create[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	params repo.CreateSigningAuthorityParams,
) (model.SigningAuthority, error) {
	const op = "signingauthorityrp.Create"

	if !params.PartyType.IsValid() {
		return model.SigningAuthority{}, fmt.Errorf("%s: %w", op, model.ErrInvalidAgreementPartyType)
	}

	err := postgres.RequiredTimes(map[string]time.Time{
		"valid_from": params.ValidFrom,
		"created_at": params.CreatedAt,
	})
	if err != nil {
		return model.SigningAuthority{}, err
	}

	const query = `
INSERT INTO signing_authorities (
	subject_id,
	party_type,
	party_id,
	title,
	authority_scope,
 scope,
 evidence_sha256,
 evidence_source,
 submitted_by,
 supersedes_id,
	valid_from,
	valid_to,
	evidence_reference,
	evidence_storage_key,
	status,
	created_at,
	updated_at
)
VALUES ($1, $2, $3, $4, $5, COALESCE($6::jsonb,'{}'), $7, $8, $9, $10, $11, $12, $13, $14, 'pending_review', $15, $15)
RETURNING` + signingAuthorityColumns

	authority, err := postgres.QueryOne[model.SigningAuthority](
		ctx,
		q,
		"create signing authority",
		query,
		params.SubjectID,
		params.PartyType,
		params.PartyID,
		params.Title,
		params.AuthorityScope,
		[]byte(params.Scope),
		params.EvidenceSHA256,
		params.EvidenceSource,
		params.SubmittedBy,
		params.SupersedesID,
		params.ValidFrom,
		params.ValidTo,
		params.EvidenceReference,
		params.EvidenceStorageKey,
		params.CreatedAt,
	)
	if err != nil {
		return model.SigningAuthority{}, fmt.Errorf("%s: %w", op, err)
	}

	return authority, nil
}

// GetByID returns a signing authority by id.
func GetByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.SigningAuthorityID,
) (model.SigningAuthority, error) {
	const query = `SELECT` + signingAuthorityColumns + `FROM signing_authorities WHERE id = $1`

	return postgres.QueryOne[model.SigningAuthority](ctx, q, "get signing authority by id", query, id)
}

// LockByID returns a signing authority by id and locks it for update.
func LockByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.SigningAuthorityID,
) (model.SigningAuthority, error) {
	const query = `SELECT` + signingAuthorityColumns + `FROM signing_authorities WHERE id = $1 FOR UPDATE`

	return postgres.QueryOne[model.SigningAuthority](ctx, q, "lock signing authority by id", query, id)
}

// ListByParty returns the authorities of one party newest first.
func ListByParty[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	partyType model.AgreementPartyType,
	partyID uuid.UUID,
	status model.SigningAuthorityStatus,
) ([]model.SigningAuthority, error) {
	const query = `
SELECT` + signingAuthorityColumns + `
FROM signing_authorities
WHERE party_type = $1
	AND party_id = $2
	AND ($3 = '' OR status = $3)
ORDER BY created_at DESC, id DESC`

	return postgres.QueryAll[model.SigningAuthority](
		ctx,
		q,
		"list signing authorities by party",
		query,
		partyType,
		partyID,
		string(status),
	)
}

// ListBySubject returns the authorities of one signer subject newest first.
func ListBySubject[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	subjectID model.SubjectID,
	status model.SigningAuthorityStatus,
) ([]model.SigningAuthority, error) {
	const query = `
SELECT` + signingAuthorityColumns + `
FROM signing_authorities
WHERE subject_id = $1
	AND ($2 = '' OR status = $2)
ORDER BY created_at DESC, id DESC`

	return postgres.QueryAll[model.SigningAuthority](
		ctx,
		q,
		"list signing authorities by subject",
		query,
		subjectID,
		string(status),
	)
}

// FindApprovedForSigner returns an approved authority that lets subject sign
// for the party at the instant.
func FindApprovedForSigner[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	subjectID model.SubjectID,
	partyType model.AgreementPartyType,
	partyID uuid.UUID,
	at time.Time,
) (model.SigningAuthority, error) {
	const query = `
SELECT` + signingAuthorityColumns + `
FROM signing_authorities
WHERE subject_id = $1
	AND party_type = $2
	AND party_id = $3
	AND status = 'approved'
	AND valid_from <= $4
	AND (valid_to IS NULL OR valid_to > $4)
ORDER BY created_at DESC, id DESC
LIMIT 1`

	return postgres.QueryOne[model.SigningAuthority](
		ctx,
		q,
		"find approved signing authority for signer",
		query,
		subjectID,
		partyType,
		partyID,
		at,
	)
}

// UpdateDetails changes the editable evidence details.
func UpdateDetails[Q postgres.Queryer](
	_ context.Context,
	_ Q,
	_ repo.UpdateSigningAuthorityDetailsParams,
) (model.SigningAuthority, error) {
	return model.SigningAuthority{}, cerr.Conflict(fmt.Errorf("immutable signing authority details require a new version"))
}

// UpdateReview records a review outcome.
func UpdateReview[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	params repo.UpdateSigningAuthorityReviewParams,
) (model.SigningAuthority, error) {
	const op = "signingauthorityrp.UpdateReview"

	if !params.Status.IsValid() {
		return model.SigningAuthority{}, fmt.Errorf("%s: %w", op, model.ErrInvalidSigningAuthorityStatus)
	}

	err := postgres.RequiredTimes(map[string]time.Time{
		"reviewed_at": params.ReviewedAt,
		"updated_at":  params.UpdatedAt,
	})
	if err != nil {
		return model.SigningAuthority{}, err
	}

	const query = `
UPDATE signing_authorities
SET
	status = $2,
	reviewed_by = CASE WHEN NOT $7 AND status = 'pending_review' THEN $3 ELSE reviewed_by END,
 reviewed_at = CASE WHEN NOT $7 AND status = 'pending_review' THEN $4 ELSE reviewed_at END,
 validated_by = CASE WHEN $7 THEN $3 ELSE validated_by END,
 validated_at = CASE WHEN $7 THEN $4 ELSE validated_at END,
	last_decision_id = COALESCE($5::uuid, last_decision_id),
	updated_at = $6
WHERE id = $1
RETURNING` + signingAuthorityColumns

	authority, err := postgres.QueryOne[model.SigningAuthority](
		ctx,
		q,
		"update signing authority review",
		query,
		params.ID,
		params.Status,
		params.ReviewedBy,
		params.ReviewedAt,
		postgres.Nullable(params.LastDecisionID),
		params.UpdatedAt,
		params.ValidateEvidence,
	)
	if err != nil {
		return model.SigningAuthority{}, fmt.Errorf("%s: %w", op, err)
	}

	return authority, nil
}
