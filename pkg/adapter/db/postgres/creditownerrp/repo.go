package creditownerrp

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Verify Repo implements the core credit owner repository contract.
var _ repo.CreditOwner = (*Repo)(nil)

// Repo is the PostgreSQL implementation of the credit owner scope repository.
// It is stateless and safe for concurrent reuse.
type Repo struct{}

// New returns a stateless PostgreSQL credit owner repository.
func New() *Repo {
	return &Repo{}
}

// Conn binds the repository to a non-transactional connection scope.
func (r *Repo) Conn(c repo.Conn) repo.CreditOwnerConnQueryer {
	return connQueryer{Conn: postgres.MustConn(c)}
}

// Tx binds the repository to a transaction scope.
func (r *Repo) Tx(tx repo.Tx) repo.CreditOwnerTxQueryer {
	return txQueryer{Tx: postgres.MustTx(tx)}
}

type connQueryer struct {
	*postgres.Conn
}

// Verify connQueryer implements the core credit owner connection queryer contract.
var _ repo.CreditOwnerConnQueryer = (*connQueryer)(nil)

// GetCreditState returns the credit scope state of a credit owner.
func (q connQueryer) GetCreditState(
	ctx context.Context,
	id model.CreditOwnerID,
) (model.CreditOwnerCreditState, error) {
	return GetCreditState(ctx, q.Conn, id)
}

// GetCreditStateByCustomer returns the credit scope state for a customer's owner.
func (q connQueryer) GetCreditStateByCustomer(
	ctx context.Context,
	customerID model.CustomerID,
) (model.CreditOwnerCreditState, error) {
	return GetCreditStateByCustomer(ctx, q.Conn, customerID)
}

// CountOpenObligations counts open obligations of a credit owner.
func (q connQueryer) CountOpenObligations(
	ctx context.Context,
	id model.CreditOwnerID,
) (model.CreditOwnerObligations, error) {
	return CountOpenObligations(ctx, q.Conn, id)
}

type txQueryer struct {
	*postgres.Tx
}

// Verify txQueryer implements the core credit owner transaction queryer contract.
var _ repo.CreditOwnerTxQueryer = (*txQueryer)(nil)

// GetCreditState returns the credit scope state of a credit owner.
func (q txQueryer) GetCreditState(
	ctx context.Context,
	id model.CreditOwnerID,
) (model.CreditOwnerCreditState, error) {
	return GetCreditState(ctx, q.Tx, id)
}

// GetCreditStateByCustomer returns the credit scope state for a customer's owner.
func (q txQueryer) GetCreditStateByCustomer(
	ctx context.Context,
	customerID model.CustomerID,
) (model.CreditOwnerCreditState, error) {
	return GetCreditStateByCustomer(ctx, q.Tx, customerID)
}

// CountOpenObligations counts open obligations of a credit owner.
func (q txQueryer) CountOpenObligations(
	ctx context.Context,
	id model.CreditOwnerID,
) (model.CreditOwnerObligations, error) {
	return CountOpenObligations(ctx, q.Tx, id)
}

// LockCreditState locks the credit owner row and returns its credit state.
func (q txQueryer) LockCreditState(
	ctx context.Context,
	id model.CreditOwnerID,
) (model.CreditOwnerCreditState, error) {
	return LockCreditState(ctx, q.Tx, id)
}

// LockCreditStateByCustomer locks the credit owner of a customer profile.
func (q txQueryer) LockCreditStateByCustomer(
	ctx context.Context,
	customerID model.CustomerID,
) (model.CreditOwnerCreditState, error) {
	return LockCreditStateByCustomer(ctx, q.Tx, customerID)
}

// SetCreditScope persists the credit owner's scope and open membership fence.
func (q txQueryer) SetCreditScope(
	ctx context.Context,
	id model.CreditOwnerID,
	scope *model.CreditScope,
	openMembershipID *model.BusinessPartnerMembershipID,
) error {
	return SetCreditScope(ctx, q.Tx, id, scope, openMembershipID)
}

// ExpireCreditAccounts expires every active credit account of the owner.
func (q txQueryer) ExpireCreditAccounts(
	ctx context.Context,
	id model.CreditOwnerID,
	now time.Time,
) ([]model.CreditAccount, error) {
	return ExpireCreditAccounts(ctx, q.Tx, id, now)
}
