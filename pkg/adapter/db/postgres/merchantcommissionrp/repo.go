package merchantcommissionrp

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Verify Repo implements the core merchant commission repository contract.
var _ repo.MerchantCommission = (*Repo)(nil)

// Repo is the PostgreSQL implementation of the merchant commission repository.
// It is stateless and safe for concurrent reuse.
type Repo struct{}

// New returns a stateless PostgreSQL merchant commission repository.
func New() *Repo {
	return &Repo{}
}

// Conn binds the repository to a non-transactional connection scope.
func (r *Repo) Conn(c repo.Conn) repo.MerchantCommissionConnQueryer {
	return connQueryer{Conn: postgres.MustConn(c)}
}

// Tx binds the repository to a transaction scope.
func (r *Repo) Tx(tx repo.Tx) repo.MerchantCommissionTxQueryer {
	return txQueryer{Tx: postgres.MustTx(tx)}
}

type connQueryer struct {
	*postgres.Conn
}

// Verify connQueryer implements the core merchant commission connection queryer.
var _ repo.MerchantCommissionConnQueryer = (*connQueryer)(nil)

type txQueryer struct {
	*postgres.Tx
}

// Verify txQueryer implements the core merchant commission transaction queryer.
var _ repo.MerchantCommissionTxQueryer = (*txQueryer)(nil)

func (q connQueryer) GetByID(
	ctx context.Context,
	id model.MerchantCommissionID,
) (model.MerchantCommission, error) {
	return GetByID(ctx, q.Conn, id)
}

func (q connQueryer) GetByContractID(
	ctx context.Context,
	contractID model.ContractID,
) (model.MerchantCommission, error) {
	return GetByContractID(ctx, q.Conn, contractID)
}

func (q connQueryer) GetQuoteByContractID(
	ctx context.Context,
	contractID model.ContractID,
) (model.MerchantCommissionQuote, error) {
	return GetQuoteByContractID(ctx, q.Conn, contractID)
}

func (q txQueryer) GetQuoteByContractID(
	ctx context.Context,
	contractID model.ContractID,
) (model.MerchantCommissionQuote, error) {
	return GetQuoteByContractID(ctx, q.Tx, contractID)
}

func (q txQueryer) PinQuote(
	ctx context.Context,
	quote model.MerchantCommissionQuote,
) (model.MerchantCommissionQuote, error) {
	return PinQuote(ctx, q.Tx, quote)
}

func (q txQueryer) GetByID(
	ctx context.Context,
	id model.MerchantCommissionID,
) (model.MerchantCommission, error) {
	return GetByID(ctx, q.Tx, id)
}

func (q txQueryer) GetByContractID(
	ctx context.Context,
	contractID model.ContractID,
) (model.MerchantCommission, error) {
	return GetByContractID(ctx, q.Tx, contractID)
}

func (q txQueryer) Create(
	ctx context.Context,
	params repo.CreateMerchantCommissionParams,
) (model.MerchantCommission, error) {
	return Create(ctx, q.Tx, params)
}

func (q txQueryer) LockByContractID(
	ctx context.Context,
	contractID model.ContractID,
) (model.MerchantCommission, error) {
	return LockByContractID(ctx, q.Tx, contractID)
}

func (q txQueryer) UpdateStatus(
	ctx context.Context,
	params repo.UpdateMerchantCommissionStatusParams,
) (model.MerchantCommission, error) {
	return UpdateStatus(ctx, q.Tx, params)
}
