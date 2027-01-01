package financingplanrp

import (
	"context"
	"encoding/json"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Verify Repo implements the core financing plan repository contract.
var _ repo.FinancingPlan = (*Repo)(nil)

// Repo is the PostgreSQL implementation of the financing plan repository.
// It is stateless and safe for concurrent reuse.
type Repo struct{}

// New returns a stateless PostgreSQL financing plan repository.
func New() *Repo {
	return &Repo{}
}

// Conn binds the repository to a non-transactional connection scope.
func (r *Repo) Conn(c repo.Conn) repo.FinancingPlanConnQueryer {
	return connQueryer{Conn: postgres.MustConn(c)}
}

// Tx binds the repository to a transaction scope.
func (r *Repo) Tx(tx repo.Tx) repo.FinancingPlanTxQueryer {
	return txQueryer{Tx: postgres.MustTx(tx)}
}

type connQueryer struct {
	*postgres.Conn
}

// Verify connQueryer implements the core financing plan connection queryer contract.
var _ repo.FinancingPlanConnQueryer = (*connQueryer)(nil)

// GetByID returns the plan identified by id.
func (q connQueryer) GetByID(
	ctx context.Context,
	id model.FinancingPlanID,
) (model.FinancingPlan, error) {
	return GetByID(ctx, q.Conn, id)
}

// GetByCode returns the plan with the given code.
func (q connQueryer) GetByCode(
	ctx context.Context,
	code string,
) (model.FinancingPlan, error) {
	return GetByCode(ctx, q.Conn, code)
}

// List returns plans ordered by code.
func (q connQueryer) List(
	ctx context.Context,
	filter repo.FinancingPlanListFilter,
) ([]model.FinancingPlan, error) {
	return List(ctx, q.Conn, filter)
}

// GetVersion returns one version of a plan.
func (q connQueryer) GetVersion(
	ctx context.Context,
	planID model.FinancingPlanID,
	versionID model.FinancingPlanVersionID,
) (model.FinancingPlanVersion, error) {
	return GetVersion(ctx, q.Conn, planID, versionID)
}

// GetVersionByNumber returns the plan version with the given number.
func (q connQueryer) GetVersionByNumber(
	ctx context.Context,
	planID model.FinancingPlanID,
	version int,
) (model.FinancingPlanVersion, error) {
	return GetVersionByNumber(ctx, q.Conn, planID, version)
}

// ListVersions returns every version of a plan.
func (q connQueryer) ListVersions(
	ctx context.Context,
	planID model.FinancingPlanID,
) ([]model.FinancingPlanVersion, error) {
	return ListVersions(ctx, q.Conn, planID)
}

type txQueryer struct {
	*postgres.Tx
}

// Verify txQueryer implements the core financing plan transaction queryer contract.
var _ repo.FinancingPlanTxQueryer = (*txQueryer)(nil)

// GetByID returns the plan identified by id.
func (q txQueryer) GetByID(
	ctx context.Context,
	id model.FinancingPlanID,
) (model.FinancingPlan, error) {
	return GetByID(ctx, q.Tx, id)
}

// GetByCode returns the plan with the given code.
func (q txQueryer) GetByCode(
	ctx context.Context,
	code string,
) (model.FinancingPlan, error) {
	return GetByCode(ctx, q.Tx, code)
}

// List returns plans ordered by code.
func (q txQueryer) List(
	ctx context.Context,
	filter repo.FinancingPlanListFilter,
) ([]model.FinancingPlan, error) {
	return List(ctx, q.Tx, filter)
}

// GetVersion returns one version of a plan.
func (q txQueryer) GetVersion(
	ctx context.Context,
	planID model.FinancingPlanID,
	versionID model.FinancingPlanVersionID,
) (model.FinancingPlanVersion, error) {
	return GetVersion(ctx, q.Tx, planID, versionID)
}

// GetVersionByNumber returns the plan version with the given number.
func (q txQueryer) GetVersionByNumber(
	ctx context.Context,
	planID model.FinancingPlanID,
	version int,
) (model.FinancingPlanVersion, error) {
	return GetVersionByNumber(ctx, q.Tx, planID, version)
}

// ListVersions returns every version of a plan.
func (q txQueryer) ListVersions(
	ctx context.Context,
	planID model.FinancingPlanID,
) ([]model.FinancingPlanVersion, error) {
	return ListVersions(ctx, q.Tx, planID)
}

// Create stores a new plan inside the current transaction.
func (q txQueryer) Create(
	ctx context.Context,
	code string,
	name string,
	creditKind model.CreditKind,
	status model.FinancingPlanStatus,
	catalog model.FinancingPlanCatalogRule,
	createdAt time.Time,
) (model.FinancingPlan, error) {
	return Create(
		ctx,
		q.Tx,
		code,
		name,
		creditKind,
		status,
		catalog,
		createdAt,
	)
}

// LockByID returns the plan and locks it for state changes.
func (q txQueryer) LockByID(
	ctx context.Context,
	id model.FinancingPlanID,
) (model.FinancingPlan, error) {
	return LockByID(ctx, q.Tx, id)
}

// UpdateLifecycle changes status and current version.
func (q txQueryer) UpdateLifecycle(
	ctx context.Context,
	id model.FinancingPlanID,
	status model.FinancingPlanStatus,
	currentVersion int,
	updatedAt time.Time,
) (model.FinancingPlan, error) {
	return UpdateLifecycle(ctx, q.Tx, id, status, currentVersion, updatedAt)
}

// CreateVersion stores the next draft version of a plan.
func (q txQueryer) CreateVersion(
	ctx context.Context,
	planID model.FinancingPlanID,
	installmentCount int,
	initialPaymentRequired bool,
	scheduleJSON json.RawMessage,
	createdBy model.SubjectID,
	createdAt time.Time,
) (model.FinancingPlanVersion, error) {
	return CreateVersion(
		ctx,
		q.Tx,
		planID,
		installmentCount,
		initialPaymentRequired,
		scheduleJSON,
		createdBy,
		createdAt,
	)
}

// LockVersion returns one version of a plan and locks it.
func (q txQueryer) LockVersion(
	ctx context.Context,
	planID model.FinancingPlanID,
	versionID model.FinancingPlanVersionID,
) (model.FinancingPlanVersion, error) {
	return LockVersion(ctx, q.Tx, planID, versionID)
}

// MarkVersionPublished records the one-time publication of a draft version.
func (q txQueryer) MarkVersionPublished(
	ctx context.Context,
	versionID model.FinancingPlanVersionID,
	publishedAt time.Time,
	publishedBy model.SubjectID,
) (model.FinancingPlanVersion, error) {
	return MarkVersionPublished(ctx, q.Tx, versionID, publishedAt, publishedBy)
}
