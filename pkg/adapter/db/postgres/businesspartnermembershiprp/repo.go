package businesspartnermembershiprp

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Verify Repo implements the core business partner membership repository contract.
var _ repo.BusinessPartnerMembership = (*Repo)(nil)

// Repo is the PostgreSQL implementation of the business partner membership
// repository. It is stateless and safe for concurrent reuse.
type Repo struct{}

// New returns a stateless PostgreSQL business partner membership repository.
func New() *Repo {
	return &Repo{}
}

// Conn binds the repository to a non-transactional connection scope.
func (r *Repo) Conn(c repo.Conn) repo.BusinessPartnerMembershipConnQueryer {
	return connQueryer{Conn: postgres.MustConn(c)}
}

// Tx binds the repository to a transaction scope.
func (r *Repo) Tx(tx repo.Tx) repo.BusinessPartnerMembershipTxQueryer {
	return txQueryer{Tx: postgres.MustTx(tx)}
}

type connQueryer struct {
	*postgres.Conn
}

// Verify connQueryer implements the core membership connection queryer contract.
var _ repo.BusinessPartnerMembershipConnQueryer = (*connQueryer)(nil)

// GetByID returns a membership by id.
func (q connQueryer) GetByID(
	ctx context.Context,
	id model.BusinessPartnerMembershipID,
) (model.BusinessPartnerMembership, error) {
	return GetByID(ctx, q.Conn, id)
}

// ListByPartner returns memberships of a business partner.
func (q connQueryer) ListByPartner(
	ctx context.Context,
	businessPartnerID model.BusinessPartnerID,
	limit uint,
) ([]model.BusinessPartnerMembership, error) {
	return ListByPartner(ctx, q.Conn, businessPartnerID, limit)
}

type txQueryer struct {
	*postgres.Tx
}

// Verify txQueryer implements the core membership transaction queryer contract.
var _ repo.BusinessPartnerMembershipTxQueryer = (*txQueryer)(nil)

// GetByID returns a membership by id.
func (q txQueryer) GetByID(
	ctx context.Context,
	id model.BusinessPartnerMembershipID,
) (model.BusinessPartnerMembership, error) {
	return GetByID(ctx, q.Tx, id)
}

// LockByID returns a membership by id and locks it.
func (q txQueryer) LockByID(
	ctx context.Context,
	id model.BusinessPartnerMembershipID,
) (model.BusinessPartnerMembership, error) {
	return LockByID(ctx, q.Tx, id)
}

// ListByPartner returns memberships of a business partner.
func (q txQueryer) ListByPartner(
	ctx context.Context,
	businessPartnerID model.BusinessPartnerID,
	limit uint,
) ([]model.BusinessPartnerMembership, error) {
	return ListByPartner(ctx, q.Tx, businessPartnerID, limit)
}

// LockOpenByCreditOwner returns the credit owner's open membership and locks it.
func (q txQueryer) LockOpenByCreditOwner(
	ctx context.Context,
	creditOwnerID model.CreditOwnerID,
) (model.BusinessPartnerMembership, error) {
	return LockOpenByCreditOwner(ctx, q.Tx, creditOwnerID)
}

func (q txQueryer) InsertEligibility(ctx context.Context, decisionID model.DecisionID, partner model.BusinessPartnerID, owner model.CreditOwnerID) error {
	return InsertEligibility(
		ctx,
		q.Tx,
		decisionID,
		partner,
		owner,
	)
}

func (q txQueryer) GetEligibility(ctx context.Context, decisionID model.DecisionID) (model.BusinessPartnerMembershipEligibility, error) {
	return GetEligibility(ctx, q.Tx, decisionID)
}

// Insert stores a new membership.
func (q txQueryer) Insert(
	ctx context.Context,
	businessPartnerID model.BusinessPartnerID,
	creditOwnerID model.CreditOwnerID,
	status model.BusinessPartnerMembershipStatus,
	eligibilityDecisionID model.DecisionID,
	lastDecisionID *model.DecisionID,
	createdAt time.Time,
	updatedAt time.Time,
) (model.BusinessPartnerMembership, error) {
	return Insert(
		ctx,
		q.Tx,
		businessPartnerID,
		creditOwnerID,
		status,
		eligibilityDecisionID,
		lastDecisionID,
		createdAt,
		updatedAt,
	)
}

// UpdateStatus moves a membership to status.
func (q txQueryer) UpdateStatus(
	ctx context.Context,
	id model.BusinessPartnerMembershipID,
	status model.BusinessPartnerMembershipStatus,
	lastDecisionID *model.DecisionID,
	at time.Time,
) (model.BusinessPartnerMembership, error) {
	return UpdateStatus(ctx, q.Tx, id, status, lastDecisionID, at)
}
