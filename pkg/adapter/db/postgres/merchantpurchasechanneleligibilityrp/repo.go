package merchantpurchasechanneleligibilityrp

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Verify Repo implements the core merchant purchase channel eligibility repository contract.
var _ repo.MerchantPurchaseChannelEligibility = (*Repo)(nil)

// Repo is the PostgreSQL implementation of the merchant purchase channel eligibility repository.
// It is stateless and safe for concurrent reuse.
type Repo struct{}

// New returns a stateless PostgreSQL merchant purchase channel eligibility repository.
func New() *Repo {
	return &Repo{}
}

// Conn binds the repository to a non-transactional connection scope.
func (r *Repo) Conn(c repo.Conn) repo.MerchantPurchaseChannelEligibilityConnQueryer {
	return connQueryer{Conn: postgres.MustConn(c)}
}

// Tx binds the repository to a transaction scope.
func (r *Repo) Tx(tx repo.Tx) repo.MerchantPurchaseChannelEligibilityTxQueryer {
	return txQueryer{Tx: postgres.MustTx(tx)}
}

type connQueryer struct {
	*postgres.Conn
}

// Verify connQueryer implements the core merchant purchase channel eligibility connection queryer contract.
var _ repo.MerchantPurchaseChannelEligibilityConnQueryer = (*connQueryer)(nil)

type txQueryer struct {
	*postgres.Tx
}

// Verify txQueryer implements the core merchant purchase channel eligibility transaction queryer contract.
var _ repo.MerchantPurchaseChannelEligibilityTxQueryer = (*txQueryer)(nil)

// GetByID returns the eligibility identified by id.
func (q connQueryer) GetByID(
	ctx context.Context,
	id model.MerchantPurchaseChannelEligibilityID,
) (model.MerchantPurchaseChannelEligibility, error) {
	return GetByID(ctx, q.Conn, id)
}

// GetByMerchantAndChannel returns the eligibility of one merchant for one channel.
func (q connQueryer) GetByMerchantAndChannel(
	ctx context.Context,
	merchantProfileID model.MerchantProfileID,
	channel model.PurchaseChannel,
) (model.MerchantPurchaseChannelEligibility, error) {
	return GetByMerchantAndChannel(ctx, q.Conn, merchantProfileID, channel)
}

// ListByMerchantProfileID returns a merchant's eligibilities.
func (q connQueryer) ListByMerchantProfileID(
	ctx context.Context,
	merchantProfileID model.MerchantProfileID,
	status model.EligibilityStatus,
) ([]model.MerchantPurchaseChannelEligibility, error) {
	return ListByMerchantProfileID(ctx, q.Conn, merchantProfileID, status)
}

// GetByID returns the eligibility identified by id.
func (q txQueryer) GetByID(
	ctx context.Context,
	id model.MerchantPurchaseChannelEligibilityID,
) (model.MerchantPurchaseChannelEligibility, error) {
	return GetByID(ctx, q.Tx, id)
}

// GetByMerchantAndChannel returns the eligibility of one merchant for one channel.
func (q txQueryer) GetByMerchantAndChannel(
	ctx context.Context,
	merchantProfileID model.MerchantProfileID,
	channel model.PurchaseChannel,
) (model.MerchantPurchaseChannelEligibility, error) {
	return GetByMerchantAndChannel(ctx, q.Tx, merchantProfileID, channel)
}

// ListByMerchantProfileID returns a merchant's eligibilities.
func (q txQueryer) ListByMerchantProfileID(
	ctx context.Context,
	merchantProfileID model.MerchantProfileID,
	status model.EligibilityStatus,
) ([]model.MerchantPurchaseChannelEligibility, error) {
	return ListByMerchantProfileID(ctx, q.Tx, merchantProfileID, status)
}

// Create stores a new eligibility inside the current transaction.
func (q txQueryer) Create(
	ctx context.Context,
	merchantProfileID model.MerchantProfileID,
	channel model.PurchaseChannel,
	status model.EligibilityStatus,
	requestedAt time.Time,
) (model.MerchantPurchaseChannelEligibility, error) {
	return Create(ctx, q.Tx, merchantProfileID, channel, status, requestedAt)
}

// LockByMerchantAndChannel returns the eligibility and locks it for state changes.
func (q txQueryer) LockByMerchantAndChannel(
	ctx context.Context,
	merchantProfileID model.MerchantProfileID,
	channel model.PurchaseChannel,
) (model.MerchantPurchaseChannelEligibility, error) {
	return LockByMerchantAndChannel(ctx, q.Tx, merchantProfileID, channel)
}

// UpdateStatus changes the status, decision link, and decision time.
func (q txQueryer) UpdateStatus(
	ctx context.Context,
	id model.MerchantPurchaseChannelEligibilityID,
	status model.EligibilityStatus,
	lastDecisionID *model.DecisionID,
	decidedAt *time.Time,
	updatedAt time.Time,
) (model.MerchantPurchaseChannelEligibility, error) {
	return UpdateStatus(ctx, q.Tx, id, status, lastDecisionID, decidedAt, updatedAt)
}
