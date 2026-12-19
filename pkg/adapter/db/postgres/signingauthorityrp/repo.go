package signingauthorityrp

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Verify Repo implements the core signing authority repository contract.
var _ repo.SigningAuthority = (*Repo)(nil)

// Repo is the PostgreSQL implementation of the signing authority repository.
// It is stateless and safe for concurrent reuse.
type Repo struct{}

// New returns a stateless PostgreSQL signing authority repository.
func New() *Repo {
	return &Repo{}
}

// Conn binds the repository to a non-transactional connection scope.
func (r *Repo) Conn(c repo.Conn) repo.SigningAuthorityConnQueryer {
	return connQueryer{Conn: postgres.MustConn(c)}
}

// Tx binds the repository to a transaction scope.
func (r *Repo) Tx(tx repo.Tx) repo.SigningAuthorityTxQueryer {
	return txQueryer{Tx: postgres.MustTx(tx)}
}

type connQueryer struct {
	*postgres.Conn
}

// Verify connQueryer implements the core signing authority connection queryer contract.
var _ repo.SigningAuthorityConnQueryer = (*connQueryer)(nil)

type txQueryer struct {
	*postgres.Tx
}

// Verify txQueryer implements the core signing authority transaction queryer contract.
var _ repo.SigningAuthorityTxQueryer = (*txQueryer)(nil)

// GetByID returns the signing authority identified by id.
func (q connQueryer) GetByID(
	ctx context.Context,
	id model.SigningAuthorityID,
) (model.SigningAuthority, error) {
	return GetByID(ctx, q.Conn, id)
}

// ListByParty returns the authorities of one party.
func (q connQueryer) ListByParty(
	ctx context.Context,
	partyType model.AgreementPartyType,
	partyID uuid.UUID,
	status model.SigningAuthorityStatus,
) ([]model.SigningAuthority, error) {
	return ListByParty(ctx, q.Conn, partyType, partyID, status)
}

// ListBySubject returns the authorities of one signer subject.
func (q connQueryer) ListBySubject(
	ctx context.Context,
	subjectID model.SubjectID,
	status model.SigningAuthorityStatus,
) ([]model.SigningAuthority, error) {
	return ListBySubject(ctx, q.Conn, subjectID, status)
}

// FindApprovedForSigner returns an approved authority valid at the instant.
func (q connQueryer) FindApprovedForSigner(
	ctx context.Context,
	subjectID model.SubjectID,
	partyType model.AgreementPartyType,
	partyID uuid.UUID,
	at time.Time,
) (model.SigningAuthority, error) {
	return FindApprovedForSigner(ctx, q.Conn, subjectID, partyType, partyID, at)
}

// GetByID returns the signing authority identified by id.
func (q txQueryer) GetByID(
	ctx context.Context,
	id model.SigningAuthorityID,
) (model.SigningAuthority, error) {
	return GetByID(ctx, q.Tx, id)
}

// ListByParty returns the authorities of one party.
func (q txQueryer) ListByParty(
	ctx context.Context,
	partyType model.AgreementPartyType,
	partyID uuid.UUID,
	status model.SigningAuthorityStatus,
) ([]model.SigningAuthority, error) {
	return ListByParty(ctx, q.Tx, partyType, partyID, status)
}

// ListBySubject returns the authorities of one signer subject.
func (q txQueryer) ListBySubject(
	ctx context.Context,
	subjectID model.SubjectID,
	status model.SigningAuthorityStatus,
) ([]model.SigningAuthority, error) {
	return ListBySubject(ctx, q.Tx, subjectID, status)
}

// FindApprovedForSigner returns an approved authority valid at the instant.
func (q txQueryer) FindApprovedForSigner(
	ctx context.Context,
	subjectID model.SubjectID,
	partyType model.AgreementPartyType,
	partyID uuid.UUID,
	at time.Time,
) (model.SigningAuthority, error) {
	return FindApprovedForSigner(ctx, q.Tx, subjectID, partyType, partyID, at)
}

// Create stores a new pending_review authority.
func (q txQueryer) Create(
	ctx context.Context,
	params repo.CreateSigningAuthorityParams,
) (model.SigningAuthority, error) {
	return Create(ctx, q.Tx, params)
}

// LockByID returns the authority and locks it for state changes.
func (q txQueryer) LockByID(
	ctx context.Context,
	id model.SigningAuthorityID,
) (model.SigningAuthority, error) {
	return LockByID(ctx, q.Tx, id)
}

// UpdateDetails changes the editable evidence details.
func (q txQueryer) UpdateDetails(
	ctx context.Context,
	params repo.UpdateSigningAuthorityDetailsParams,
) (model.SigningAuthority, error) {
	return UpdateDetails(ctx, q.Tx, params)
}

// UpdateReview records a review outcome.
func (q txQueryer) UpdateReview(
	ctx context.Context,
	params repo.UpdateSigningAuthorityReviewParams,
) (model.SigningAuthority, error) {
	return UpdateReview(ctx, q.Tx, params)
}
