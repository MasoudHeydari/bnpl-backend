package merchantfinancingeligibilityrp

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Verify Repo implements the core merchant financing eligibility repository contract.
var _ repo.MerchantFinancingEligibility = (*Repo)(nil)

// Repo is the PostgreSQL implementation of the merchant financing eligibility repository.
// It is stateless and safe for concurrent reuse.
type Repo struct{}

// New returns a stateless PostgreSQL merchant financing eligibility repository.
func New() *Repo {
	return &Repo{}
}

// Conn binds the repository to a non-transactional connection scope.
func (r *Repo) Conn(c repo.Conn) repo.MerchantFinancingEligibilityConnQueryer {
	return connQueryer{Conn: postgres.MustConn(c)}
}

// Tx binds the repository to a transaction scope.
func (r *Repo) Tx(tx repo.Tx) repo.MerchantFinancingEligibilityTxQueryer {
	return txQueryer{Tx: postgres.MustTx(tx)}
}

type connQueryer struct {
	*postgres.Conn
}

// Verify connQueryer implements the core merchant financing eligibility connection queryer contract.
var _ repo.MerchantFinancingEligibilityConnQueryer = (*connQueryer)(nil)

type txQueryer struct {
	*postgres.Tx
}

// Verify txQueryer implements the core merchant financing eligibility transaction queryer contract.
var _ repo.MerchantFinancingEligibilityTxQueryer = (*txQueryer)(nil)

// GetByID returns the eligibility identified by id.
func (q connQueryer) GetByID(
	ctx context.Context,
	id model.MerchantFinancingEligibilityID,
) (model.MerchantFinancingEligibility, error) {
	return GetByID(ctx, q.Conn, id)
}

// GetByMerchantAndPlanVersion returns the eligibility of one merchant for one exact published version.
func (q connQueryer) GetByMerchantAndPlanVersion(
	ctx context.Context,
	merchantProfileID model.MerchantProfileID,
	financingPlanID model.FinancingPlanID,
	versionID model.FinancingPlanVersionID,
) (model.MerchantFinancingEligibility, error) {
	return GetByMerchantAndPlanVersion(
		ctx,
		q.Conn,
		merchantProfileID,
		financingPlanID,
		versionID,
	)
}

// ListByMerchantProfileID returns a merchant's eligibilities.
func (q connQueryer) ListByMerchantProfileID(
	ctx context.Context,
	merchantProfileID model.MerchantProfileID,
	status model.EligibilityStatus,
) ([]model.MerchantFinancingEligibility, error) {
	return ListByMerchantProfileID(ctx, q.Conn, merchantProfileID, status)
}

// GetByID returns the eligibility identified by id.
func (q txQueryer) GetByID(
	ctx context.Context,
	id model.MerchantFinancingEligibilityID,
) (model.MerchantFinancingEligibility, error) {
	return GetByID(ctx, q.Tx, id)
}

// GetByMerchantAndPlanVersion returns the eligibility of one merchant for one exact published version.
func (q txQueryer) GetByMerchantAndPlanVersion(
	ctx context.Context,
	merchantProfileID model.MerchantProfileID,
	financingPlanID model.FinancingPlanID,
	versionID model.FinancingPlanVersionID,
) (model.MerchantFinancingEligibility, error) {
	return GetByMerchantAndPlanVersion(
		ctx,
		q.Tx,
		merchantProfileID,
		financingPlanID,
		versionID,
	)
}

// ListByMerchantProfileID returns a merchant's eligibilities.
func (q txQueryer) ListByMerchantProfileID(
	ctx context.Context,
	merchantProfileID model.MerchantProfileID,
	status model.EligibilityStatus,
) ([]model.MerchantFinancingEligibility, error) {
	return ListByMerchantProfileID(ctx, q.Tx, merchantProfileID, status)
}

// Create stores a new eligibility inside the current transaction.
func (q txQueryer) Create(
	ctx context.Context,
	merchantProfileID model.MerchantProfileID,
	financingPlanID model.FinancingPlanID,
	versionID model.FinancingPlanVersionID,
	status model.EligibilityStatus,
	requestedAt time.Time,
) (model.MerchantFinancingEligibility, error) {
	return Create(
		ctx,
		q.Tx,
		merchantProfileID,
		financingPlanID,
		versionID,
		status,
		requestedAt,
	)
}

// LockByMerchantAndPlanVersion returns the eligibility and locks it for state changes.
func (q txQueryer) LockByMerchantAndPlanVersion(
	ctx context.Context,
	merchantProfileID model.MerchantProfileID,
	financingPlanID model.FinancingPlanID,
	versionID model.FinancingPlanVersionID,
) (model.MerchantFinancingEligibility, error) {
	return LockByMerchantAndPlanVersion(
		ctx,
		q.Tx,
		merchantProfileID,
		financingPlanID,
		versionID,
	)
}

// UpdateStatus changes the status, decision link, and decision time.
func (q txQueryer) UpdateStatus(
	ctx context.Context,
	id model.MerchantFinancingEligibilityID,
	status model.EligibilityStatus,
	lastDecisionID *model.DecisionID,
	decidedAt *time.Time,
	updatedAt time.Time,
) (model.MerchantFinancingEligibility, error) {
	return UpdateStatus(ctx, q.Tx, id, status, lastDecisionID, decidedAt, updatedAt)
}
