package customerprofilerp

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Verify Repo implements the core customer profile repository contract.
var _ repo.CustomerProfile = (*Repo)(nil)

// Repo is the PostgreSQL implementation of the customer profile repository.
// It is stateless and safe for concurrent reuse.
type Repo struct{}

// New returns a stateless PostgreSQL customer profile repository.
func New() *Repo {
	return &Repo{}
}

// Conn binds the repository to a non-transactional connection scope.
func (r *Repo) Conn(c repo.Conn) repo.CustomerProfileConnQueryer {
	return connQueryer{Conn: postgres.MustConn(c)}
}

// Tx binds the repository to a transaction scope.
func (r *Repo) Tx(tx repo.Tx) repo.CustomerProfileTxQueryer {
	return txQueryer{Tx: postgres.MustTx(tx)}
}

type connQueryer struct {
	*postgres.Conn
}

// Verify connQueryer implements the core customer profile connection queryer contract.
var _ repo.CustomerProfileConnQueryer = (*connQueryer)(nil)

// GetByID returns the customer profile identified by id.
func (q connQueryer) GetByID(ctx context.Context, id model.CustomerID) (model.CustomerProfile, error) {
	return GetByID(ctx, q.Conn, id)
}

// ExistsByExternalCustomerID reports whether a customer identity already has a BNPL profile.
func (q connQueryer) ExistsByExternalCustomerID(ctx context.Context, externalCustomerID model.ExternalCustomerID) (bool, error) {
	return ExistsByExternalCustomerID(ctx, q.Conn, externalCustomerID)
}

// MatchesNationalCode checks the immutable legal-person binding.
func (q connQueryer) MatchesNationalCode(ctx context.Context, customerID model.CustomerID, nationalCode string) (bool, error) {
	type match struct {
		Matches bool `db:"matches"`
	}

	row, err := postgres.QueryOne[match](ctx, q.Conn, "match customer national code", `SELECT EXISTS (
  SELECT 1 FROM customer_profiles p JOIN credit_owners o ON o.id = p.credit_owner_id
  WHERE p.id = $1 AND o.national_code = $2
 ) AS matches`, customerID, nationalCode)
	return row.Matches, err
}

// GetByExternalSubjectID returns the BNPL profile for an Identity Service subject.
func (q connQueryer) GetByExternalSubjectID(ctx context.Context, externalSubjectID model.ExternalSubjectID) (model.CustomerProfile, error) {
	return GetByExternalSubjectID(ctx, q.Conn, externalSubjectID)
}

// GetByExternalCustomerID returns the BNPL profile for a Customer Reference customer.
func (q connQueryer) GetByExternalCustomerID(ctx context.Context, externalCustomerID model.ExternalCustomerID) (model.CustomerProfile, error) {
	return GetByExternalCustomerID(ctx, q.Conn, externalCustomerID)
}

type txQueryer struct {
	*postgres.Tx
}

// Verify txQueryer implements the core customer profile transaction queryer contract.
var _ repo.CustomerProfileTxQueryer = (*txQueryer)(nil)

// Create stores a new customer profile inside the current transaction.
func (q txQueryer) Create(
	ctx context.Context,
	externalSubjectID model.ExternalSubjectID,
	externalCustomerID model.ExternalCustomerID,
	jurisdiction model.Jurisdiction,
	status model.CustomerStatus,
	createdAt time.Time,
	updatedAt time.Time,
	nationalCode string,
) (model.CustomerProfile, error) {
	return Create(
		ctx,
		q.Tx,
		externalSubjectID,
		externalCustomerID,
		jurisdiction,
		status,
		createdAt,
		updatedAt,
		nationalCode,
	)
}

// EnsureExists inserts a customer profile when missing and locks the row.
func (q txQueryer) EnsureExists(
	ctx context.Context,
	externalSubjectID model.ExternalSubjectID,
	externalCustomerID model.ExternalCustomerID,
	jurisdiction model.Jurisdiction,
	status model.CustomerStatus,
	createdAt time.Time,
	updatedAt time.Time,
	nationalCode string,
) (model.CustomerProfile, bool, error) {
	return EnsureExists(
		ctx,
		q.Tx,
		externalSubjectID,
		externalCustomerID,
		jurisdiction,
		status,
		createdAt,
		updatedAt,
		nationalCode,
	)
}

// LockByID returns the customer profile and locks it for state changes.
func (q txQueryer) LockByID(ctx context.Context, id model.CustomerID) (model.CustomerProfile, error) {
	return LockByID(ctx, q.Tx, id)
}

// LockByExternalSubjectID returns the customer profile for an Identity subject and locks it for state changes.
func (q txQueryer) LockByExternalSubjectID(ctx context.Context, externalSubjectID model.ExternalSubjectID) (model.CustomerProfile, error) {
	return LockByExternalSubjectID(ctx, q.Tx, externalSubjectID)
}

// LockByExternalCustomerID returns the customer profile for externalCustomerID and locks it for state changes.
func (q txQueryer) LockByExternalCustomerID(ctx context.Context, externalCustomerID model.ExternalCustomerID) (model.CustomerProfile, error) {
	return LockByExternalCustomerID(ctx, q.Tx, externalCustomerID)
}

// Update persists the full customer profile state and returns the updated row.
func (q txQueryer) Update(
	ctx context.Context,
	id model.CustomerID,
	externalSubjectID model.ExternalSubjectID,
	externalCustomerID model.ExternalCustomerID,
	jurisdiction model.Jurisdiction,
	status model.CustomerStatus,
	updatedAt time.Time,
) (model.CustomerProfile, error) {
	return Update(
		ctx,
		q.Tx,
		id,
		externalSubjectID,
		externalCustomerID,
		jurisdiction,
		status,
		updatedAt,
	)
}

// GetByExternalSubjectID reads a profile in the current transaction snapshot.
func (q txQueryer) GetByExternalSubjectID(ctx context.Context, id model.ExternalSubjectID) (model.CustomerProfile, error) {
	return GetByExternalSubjectID(ctx, q.Tx, id)
}

// GetByExternalCustomerID reads a profile in the current transaction snapshot.
func (q txQueryer) GetByExternalCustomerID(ctx context.Context, id model.ExternalCustomerID) (model.CustomerProfile, error) {
	return GetByExternalCustomerID(ctx, q.Tx, id)
}
