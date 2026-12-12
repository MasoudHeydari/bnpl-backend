package merchantsettlementplanrp

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Verify Repo implements the core merchant settlement plan repository contract.
var _ repo.MerchantSettlementPlan = (*Repo)(nil)

// Repo is the PostgreSQL implementation of the merchant settlement plan repository.
// It is stateless and safe for concurrent reuse.
type Repo struct{}

// New returns a stateless PostgreSQL merchant settlement plan repository.
func New() *Repo {
	return &Repo{}
}

// Conn binds the repository to a non-transactional connection scope.
func (r *Repo) Conn(c repo.Conn) repo.MerchantSettlementPlanConnQueryer {
	return connQueryer{Conn: postgres.MustConn(c)}
}

// Tx binds the repository to a transaction scope.
func (r *Repo) Tx(tx repo.Tx) repo.MerchantSettlementPlanTxQueryer {
	return txQueryer{Tx: postgres.MustTx(tx)}
}

type connQueryer struct {
	*postgres.Conn
}

// Verify connQueryer implements the core merchant settlement plan connection queryer.
var _ repo.MerchantSettlementPlanConnQueryer = (*connQueryer)(nil)

type txQueryer struct {
	*postgres.Tx
}

// Verify txQueryer implements the core merchant settlement plan transaction queryer.
var _ repo.MerchantSettlementPlanTxQueryer = (*txQueryer)(nil)

func (q connQueryer) GetByID(
	ctx context.Context,
	id model.MerchantSettlementPlanID,
) (model.MerchantSettlementPlan, error) {
	return GetByID(ctx, q.Conn, id)
}

func (q connQueryer) GetByContractID(
	ctx context.Context,
	contractID model.ContractID,
) (model.MerchantSettlementPlan, error) {
	return GetByContractID(ctx, q.Conn, contractID)
}

func (q txQueryer) GetByID(
	ctx context.Context,
	id model.MerchantSettlementPlanID,
) (model.MerchantSettlementPlan, error) {
	return GetByID(ctx, q.Tx, id)
}

func (q txQueryer) GetByContractID(
	ctx context.Context,
	contractID model.ContractID,
) (model.MerchantSettlementPlan, error) {
	return GetByContractID(ctx, q.Tx, contractID)
}

func (q txQueryer) Create(
	ctx context.Context,
	params repo.CreateMerchantSettlementPlanParams,
) (model.MerchantSettlementPlan, error) {
	return Create(ctx, q.Tx, params)
}

func (q txQueryer) LockByID(
	ctx context.Context,
	id model.MerchantSettlementPlanID,
) (model.MerchantSettlementPlan, error) {
	return LockByID(ctx, q.Tx, id)
}

func (q txQueryer) LockByContractID(
	ctx context.Context,
	contractID model.ContractID,
) (model.MerchantSettlementPlan, error) {
	return LockByContractID(ctx, q.Tx, contractID)
}

func (q txQueryer) UpdateStatus(
	ctx context.Context,
	params repo.UpdateMerchantSettlementPlanStatusParams,
) (model.MerchantSettlementPlan, error) {
	return UpdateStatus(ctx, q.Tx, params)
}
