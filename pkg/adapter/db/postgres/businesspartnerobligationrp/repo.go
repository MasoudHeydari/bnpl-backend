package businesspartnerobligationrp

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Verify Repo implements the core business partner obligation contract.
var _ repo.BusinessPartnerObligation = (*Repo)(nil)

// Repo is the PostgreSQL implementation of the business partner obligation
// repository. It is stateless, read-only, and safe for concurrent reuse.
type Repo struct{}

// New returns a stateless PostgreSQL business partner obligation repository.
func New() *Repo {
	return &Repo{}
}

// Conn binds the repository to a non-transactional connection scope.
func (r *Repo) Conn(c repo.Conn) repo.BusinessPartnerObligationConnQueryer {
	return connQueryer{Conn: postgres.MustConn(c)}
}

// Tx binds the repository to a transaction scope.
func (r *Repo) Tx(tx repo.Tx) repo.BusinessPartnerObligationTxQueryer {
	return txQueryer{Tx: postgres.MustTx(tx)}
}

type connQueryer struct {
	*postgres.Conn
}

// Verify connQueryer implements the core connection queryer.
var _ repo.BusinessPartnerObligationConnQueryer = (*connQueryer)(nil)

type txQueryer struct {
	*postgres.Tx
}

// Verify txQueryer implements the core transaction queryer.
var _ repo.BusinessPartnerObligationTxQueryer = (*txQueryer)(nil)

func (q connQueryer) GetContractLink(
	ctx context.Context,
	businessPartnerID model.BusinessPartnerID,
	contractID model.ContractID,
) (model.BusinessPartnerContractLink, error) {
	return GetContractLink(ctx, q.Conn, businessPartnerID, contractID)
}

func (q connQueryer) ListContractLinks(
	ctx context.Context,
	businessPartnerID model.BusinessPartnerID,
	page pagination.KeysetRequest,
) ([]model.BusinessPartnerContractLink, error) {
	return ListContractLinks(ctx, q.Conn, businessPartnerID, page)
}

func (q txQueryer) GetContractLink(
	ctx context.Context,
	businessPartnerID model.BusinessPartnerID,
	contractID model.ContractID,
) (model.BusinessPartnerContractLink, error) {
	return GetContractLink(ctx, q.Tx, businessPartnerID, contractID)
}

func (q txQueryer) ListContractLinks(
	ctx context.Context,
	businessPartnerID model.BusinessPartnerID,
	page pagination.KeysetRequest,
) ([]model.BusinessPartnerContractLink, error) {
	return ListContractLinks(ctx, q.Tx, businessPartnerID, page)
}
