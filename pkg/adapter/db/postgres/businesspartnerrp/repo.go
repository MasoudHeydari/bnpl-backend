package businesspartnerrp

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Verify Repo implements the core business partner repository contract.
var _ repo.BusinessPartner = (*Repo)(nil)

// Repo is the PostgreSQL implementation of the business partner repository.
// It is stateless and safe for concurrent reuse.
type Repo struct{}

// New returns a stateless PostgreSQL business partner repository.
func New() *Repo {
	return &Repo{}
}

// Conn binds the repository to a non-transactional connection scope.
func (r *Repo) Conn(c repo.Conn) repo.BusinessPartnerConnQueryer {
	return connQueryer{Conn: postgres.MustConn(c)}
}

// Tx binds the repository to a transaction scope.
func (r *Repo) Tx(tx repo.Tx) repo.BusinessPartnerTxQueryer {
	return txQueryer{Tx: postgres.MustTx(tx)}
}

type connQueryer struct {
	*postgres.Conn
}

// Verify connQueryer implements the core business partner connection queryer contract.
var _ repo.BusinessPartnerConnQueryer = (*connQueryer)(nil)

// GetByID returns the business partner identified by id.
func (q connQueryer) GetByID(
	ctx context.Context,
	id model.BusinessPartnerID,
) (model.BusinessPartner, error) {
	return GetByID(ctx, q.Conn, id)
}

// GetByExternalOrganizationID returns the business partner for an Identity organization.
func (q connQueryer) GetByExternalOrganizationID(
	ctx context.Context,
	externalOrganizationID model.ExternalOrganizationID,
) (model.BusinessPartner, error) {
	return GetByExternalOrganizationID(ctx, q.Conn, externalOrganizationID)
}

type txQueryer struct {
	*postgres.Tx
}

// Verify txQueryer implements the core business partner transaction queryer contract.
var _ repo.BusinessPartnerTxQueryer = (*txQueryer)(nil)

// GetByID returns the business partner identified by id.
func (q txQueryer) GetByID(
	ctx context.Context,
	id model.BusinessPartnerID,
) (model.BusinessPartner, error) {
	return GetByID(ctx, q.Tx, id)
}

// GetByExternalOrganizationID returns the business partner for an Identity organization.
func (q txQueryer) GetByExternalOrganizationID(
	ctx context.Context,
	externalOrganizationID model.ExternalOrganizationID,
) (model.BusinessPartner, error) {
	return GetByExternalOrganizationID(ctx, q.Tx, externalOrganizationID)
}

// Create stores a new business partner inside the current transaction.
func (q txQueryer) Create(
	ctx context.Context,
	externalOrganizationID model.ExternalOrganizationID,
	displayName string,
	status model.BusinessPartnerStatus,
	createdAt time.Time,
	updatedAt time.Time,
) (model.BusinessPartner, error) {
	return Create(
		ctx,
		q.Tx,
		externalOrganizationID,
		displayName,
		status,
		createdAt,
		updatedAt,
	)
}

// LockByID returns the business partner and locks it for state changes.
func (q txQueryer) LockByID(
	ctx context.Context,
	id model.BusinessPartnerID,
) (model.BusinessPartner, error) {
	return LockByID(ctx, q.Tx, id)
}

// LockByExternalOrganizationID returns the business partner for an Identity
// organization and locks it for state changes.
func (q txQueryer) LockByExternalOrganizationID(
	ctx context.Context,
	externalOrganizationID model.ExternalOrganizationID,
) (model.BusinessPartner, error) {
	return LockByExternalOrganizationID(ctx, q.Tx, externalOrganizationID)
}

// UpdateStatus changes the BNPL lifecycle status.
func (q txQueryer) UpdateStatus(
	ctx context.Context,
	id model.BusinessPartnerID,
	status model.BusinessPartnerStatus,
	updatedAt time.Time,
) (model.BusinessPartner, error) {
	return UpdateStatus(ctx, q.Tx, id, status, updatedAt)
}

// UpdateDisplayName refreshes the display-name projection.
func (q txQueryer) UpdateDisplayName(
	ctx context.Context,
	id model.BusinessPartnerID,
	displayName string,
	updatedAt time.Time,
) (model.BusinessPartner, error) {
	return UpdateDisplayName(ctx, q.Tx, id, displayName, updatedAt)
}
